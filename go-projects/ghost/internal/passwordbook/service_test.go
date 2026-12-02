package passwordbook

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

// fakeVault is an in-memory stand-in for gvsvd's document API: enough of the
// contract to exercise the real Client and Service against, including the
// per-document write failures a rotation has to survive.
type fakeVault struct {
	mu   sync.Mutex
	docs map[string]fakeDoc
	// failWrites causes a write to a matching path to fail, simulating the vault
	// going away mid-rotation.
	failWrites func(path string) bool
	writes     int
}

type fakeDoc struct {
	body     []byte
	mime     string
	metadata map[string]any
}

func newFakeVault(t *testing.T) (*Client, *fakeVault) {
	t.Helper()
	fv := &fakeVault{docs: map[string]fakeDoc{}}
	srv := httptest.NewServer(fv)
	t.Cleanup(srv.Close)
	return NewClient(srv.URL+"/v1", "tenant-1", "key", ""), fv
}

func (f *fakeVault) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := r.URL.Path

	switch {
	case strings.HasSuffix(p, "/collections") && r.Method == http.MethodGet:
		writeJSON(w, map[string]any{"collections": []map[string]any{{"ID": "coll-1", "Name": vaultcrypto.CollectionName}}})

	case strings.HasSuffix(p, "/bulk"):
		prefix := r.URL.Query().Get("prefix")
		var docs []map[string]any
		for path, d := range f.docs {
			if !strings.HasPrefix(path, prefix) {
				continue
			}
			entry := map[string]any{"path": path, "is_encrypted": d.mime == vaultcrypto.MIMEKeyring}
			if d.mime == vaultcrypto.MIMEKeyring {
				entry["body_omitted"] = "encrypted"
			} else {
				entry["body"] = string(d.body)
			}
			docs = append(docs, entry)
		}
		writeJSON(w, map[string]any{"documents": docs})

	case strings.Contains(p, "/paths/"):
		path := p[strings.Index(p, "/paths/")+len("/paths/"):]
		switch r.Method {
		case http.MethodPost:
			if f.failWrites != nil && f.failWrites(path) {
				http.Error(w, "simulated vault failure", http.StatusInternalServerError)
				return
			}
			// GhostVault rejects any content_format outside its fixed set.
			if cf := r.URL.Query().Get("content_format"); cf != "" && cf != vaultcrypto.ContentFormat {
				http.Error(w, "invalid content_format", http.StatusBadRequest)
				return
			}
			body := make([]byte, r.ContentLength)
			_, _ = r.Body.Read(body)
			var md map[string]any
			if raw := r.URL.Query().Get("metadata"); raw != "" {
				_ = json.Unmarshal([]byte(raw), &md)
			}
			f.docs[path] = fakeDoc{body: body, mime: r.URL.Query().Get("mime"), metadata: md}
			f.writes++
			writeJSON(w, map[string]any{"created": true})
		case http.MethodGet:
			d, ok := f.docs[path]
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			if r.URL.Query().Get("content") == "raw" {
				_, _ = w.Write(d.body)
				return
			}
			writeJSON(w, map[string]any{"version": map[string]any{"Metadata": d.metadata}})
		case http.MethodDelete:
			delete(f.docs, path)
			w.WriteHeader(http.StatusNoContent)
		}

	default:
		http.Error(w, "unexpected "+r.Method+" "+p, http.StatusNotFound)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeVault) doc(path string) (fakeDoc, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.docs[path]
	return d, ok
}

func newTestService(t *testing.T) (*Service, *fakeVault) {
	t.Helper()
	c, fv := newFakeVault(t)
	return NewService(c, New(15*time.Minute), "agent-1"), fv
}

func TestValidateNewPassphrase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		secret string
		want   error
	}{
		{"empty", "", vaultcrypto.ErrPasswordRequired},
		{"old eight character minimum", "abcdef1!", ErrPassphraseTooShort},
		{"eleven ASCII codepoints", "abcdefghi1!", ErrPassphraseTooShort},
		{"twelve ASCII codepoints", "abcdefghij1!", nil},
		{"eleven multibyte codepoints", strings.Repeat("界", 9) + "1!", ErrPassphraseTooShort},
		{"twelve multibyte codepoints", strings.Repeat("界", 10) + "1!", nil},
		{"astral characters are single codepoints", strings.Repeat("\U0001F512", 10) + "1", ErrPassphraseTooShort},
		{"Unicode digit and symbol", strings.Repeat("界", 10) + "١€", nil},
		{"digit still required", "abcdefghijk!", vaultcrypto.ErrPasswordNeedsDigit},
		{"symbol still required", "abcdefghijk1", vaultcrypto.ErrPasswordNeedsPunct},
		{"whitespace is not punctuation", "abcdefghij1 ", vaultcrypto.ErrPasswordNeedsPunct},
		{"combining codepoints counted separately", strings.Repeat("é", 5) + "1!", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateNewPassphrase(tc.secret); !errors.Is(err, tc.want) {
				t.Fatalf("validation = %v, want %v", err, tc.want)
			}
		})
	}

	// The book-specific minimum must not strengthen unrelated encryption users.
	if err := vaultcrypto.ValidateKeyringPassphrase("abcdef1!"); err != nil {
		t.Fatalf("shared keyring policy changed: %v", err)
	}
	if err := vaultcrypto.NoteProfile.Validate("abcdef"); err != nil {
		t.Fatalf("shared note policy changed: %v", err)
	}
}

func TestService_NewMasterPassphrasePolicy(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := context.Background()
	for _, operation := range []struct {
		name string
		run  func(string) (*InitResult, error)
	}{
		{"init", func(secret string) (*InitResult, error) { return svc.Init(ctx, secret) }},
		{"change", func(secret string) (*InitResult, error) {
			return svc.RotatePassphrase(ctx, "old-secret", secret)
		}},
		{"reset", func(secret string) (*InitResult, error) {
			return svc.ResetPassphrase(ctx, "recovery-code", secret)
		}},
	} {
		t.Run(operation.name, func(t *testing.T) {
			for _, tc := range []struct {
				secret string
				want   error
			}{
				{"", vaultcrypto.ErrPasswordRequired},
				{"abcdef1!", ErrPassphraseTooShort},
				{"abcdefghi1!", ErrPassphraseTooShort},
				{strings.Repeat("界", 9) + "1!", ErrPassphraseTooShort},
				{"abcdefghijk!", vaultcrypto.ErrPasswordNeedsDigit},
				{"abcdefghijk1", vaultcrypto.ErrPasswordNeedsPunct},
			} {
				result, err := operation.run(tc.secret)
				if result != nil || !errors.Is(err, tc.want) {
					t.Fatalf("operation returned result=%v, error=%v; want nil, %v", result, err, tc.want)
				}
			}
		})
	}
	fv.mu.Lock()
	writes := fv.writes
	fv.mu.Unlock()
	if writes != 0 {
		t.Fatalf("invalid new passphrases caused %d storage writes", writes)
	}

	// Exercise the accepted boundary through each real public operation, including
	// encrypted storage and subsequent unlock, not just the validation helper.
	initial := strings.Repeat("界", 10) + "1!"
	if _, err := svc.Init(ctx, initial); err != nil {
		t.Fatalf("init at twelve codepoints: %v", err)
	}
	const changed = "abcdefghij1!"
	rotated, err := svc.RotatePassphrase(ctx, initial, changed)
	if err != nil {
		t.Fatalf("change at twelve codepoints: %v", err)
	}
	reset := strings.Repeat("界", 10) + "٢€"
	if _, err := svc.ResetPassphrase(ctx, rotated.RecoveryPhrase, reset); err != nil {
		t.Fatalf("reset at twelve codepoints: %v", err)
	}
	if _, err := svc.Lock(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Unlock(ctx, reset, ""); err != nil {
		t.Fatalf("unlock newly reset Unicode passphrase: %v", err)
	}
}

func TestService_LegacyShortMasterPassphraseCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name      string
		secret    string
		canRewrap bool
	}{
		{"old minimum with composition", "abcdef1!", true},
		{"old letters only", "abcdefgh", true},
		{"historical one character unlock", "x", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newTestService(t)
			ctx := context.Background()
			kr, err := NewKeyring(svc.now())
			if err != nil {
				t.Fatal(err)
			}
			defer kr.Zero()
			dek, err := kr.Active()
			if err != nil {
				t.Fatal(err)
			}
			body := keyringBody{
				V: keyringVersion, ActiveDEKID: kr.ActiveDEKID, Verifier: vaultcrypto.KeyringVerifier,
				DEKs: []dekRecord{{ID: kr.ActiveDEKID, Key: base64.RawURLEncoding.EncodeToString(dek)}},
			}
			plain, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			defer vaultcrypto.Zero(plain)
			// Simulate an existing keyring without calling today's init validator.
			profile := vaultcrypto.KeyringProfile
			profile.MinSecretLen = 1
			sealed, err := vaultcrypto.Seal(plain, tc.secret, profile)
			if err != nil {
				t.Fatal(err)
			}
			if err := svc.Client.WriteEncrypted(ctx, vaultcrypto.KeyringPath, sealed.Ciphertext, sealed.Envelope, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Unlock(ctx, tc.secret, ""); err != nil {
				t.Fatalf("legacy unlock was strengthened: %v", err)
			}
			sum, err := svc.Put(ctx, "", EntryInput{Account: "legacy@example.com", Secret: "stored-secret"})
			if err != nil {
				t.Fatal(err)
			}
			if tc.canRewrap {
				// Rotation is not choosing a new master. Preserve its existing eight-
				// byte rewrap floor without adding the twelve-codepoint policy.
				rotated, err := svc.RotateDEK(ctx, tc.secret)
				if err != nil || !rotated.Complete {
					t.Fatalf("data-key rotation with legacy master: result=%v, error=%v", rotated, err)
				}
			}
			// Even a one-character old secret can authorize choosing a new master.
			const next = "abcdefghij1!"
			if _, err := svc.RotatePassphrase(ctx, tc.secret, next); err != nil {
				t.Fatalf("change from legacy master: %v", err)
			}
			if _, err := svc.Lock(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Unlock(ctx, next, ""); err != nil {
				t.Fatalf("unlock after legacy-master change: %v", err)
			}
			revealed, err := svc.RevealField(ctx, sum.Path, FieldSecret)
			if err != nil || revealed.Value != "stored-secret" {
				t.Fatalf("stored entry no longer readable: result=%v, error=%v", revealed, err)
			}
			if _, err := svc.Lock(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestService_InitUnlockRevealLifecycle(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := context.Background()

	st, err := svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Initialized || st.Unlocked {
		t.Fatalf("fresh book: %+v", st)
	}

	init, err := svc.Init(ctx, testPassphrase)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	if init.RecoveryPhrase == "" {
		t.Fatal("Init returned no recovery phrase")
	}
	if err := ValidateRecoveryPhrase(init.RecoveryPhrase); err != nil {
		t.Fatalf("Init returned an invalid recovery phrase: %v", err)
	}
	// Both wraps must exist, and both must be stored as encrypted keyrings so the
	// vault excludes them from indexing and search.
	for _, p := range []string{vaultcrypto.KeyringPath, vaultcrypto.RecoveryPath} {
		d, ok := fv.doc(p)
		if !ok {
			t.Fatalf("%s was not written", p)
		}
		if d.mime != vaultcrypto.MIMEKeyring {
			t.Errorf("%s mime = %q", p, d.mime)
		}
		if strings.Contains(string(d.body), testPassphrase) {
			t.Errorf("%s contains the passphrase in cleartext", p)
		}
	}

	// Init leaves the book open so entries can be added immediately.
	sum, err := svc.Put(ctx, "", EntryInput{Name: "Gmail", Account: "me@gmail.com", Secret: testSecret})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	// The stored entry must not be encrypted as a whole — that is what keeps the
	// account searchable — but must not contain the password either.
	d, _ := fv.doc(sum.Path)
	if d.mime != vaultcrypto.MIMEEntry {
		t.Errorf("entry mime = %q, want %q", d.mime, vaultcrypto.MIMEEntry)
	}
	if !strings.Contains(string(d.body), "me@gmail.com") {
		t.Error("entry should store the account in cleartext for search")
	}
	if strings.Contains(string(d.body), testSecret) {
		t.Error("entry stored the password in cleartext")
	}

	rev, err := svc.Reveal(ctx, sum.Path)
	if err != nil {
		t.Fatalf("Reveal: %v", err)
	}
	if rev.Password != testSecret {
		t.Fatalf("revealed %q", rev.Password)
	}

	if _, err := svc.Lock(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Reveal(ctx, sum.Path); !errors.Is(err, ErrLocked) {
		t.Fatalf("Reveal while locked: err = %v, want ErrLocked", err)
	}

	// Listing keeps working while locked: the point of storing metadata in the
	// clear is that "which accounts do I have" needs no key.
	list, err := svc.List(ctx)
	if err != nil {
		t.Fatalf("List while locked: %v", err)
	}
	if len(list) != 1 || list[0].Account != "me@gmail.com" {
		t.Fatalf("List while locked = %+v", list)
	}

	if _, err := svc.Unlock(ctx, testPassphrase, ""); err != nil {
		t.Fatalf("Unlock: %v", err)
	}
	if rev, err = svc.Reveal(ctx, sum.Path); err != nil || rev.Password != testSecret {
		t.Fatalf("Reveal after unlock: %q %v", rev.Password, err)
	}
}

func TestService_Init_rejectsSecondInit(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	// Re-initializing would mint a new data key and orphan every existing entry.
	if _, err := svc.Init(ctx, "another-long-passphrase1"); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("err = %v, want ErrAlreadyExists", err)
	}
}

func TestService_Unlock_errors(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	if _, err := svc.Unlock(ctx, testPassphrase, ""); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("uninitialized: err = %v, want ErrNotInitialized", err)
	}
	init, err := svc.Init(ctx, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Unlock(ctx, "wrong-but-long-enough", ""); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("wrong passphrase: err = %v", err)
	}
	if _, err := svc.Unlock(ctx, "", ""); !errors.Is(err, vaultcrypto.ErrPasswordRequired) {
		t.Fatalf("no secret: err = %v", err)
	}
	// The recovery phrase is the fallback when the passphrase is lost.
	if _, err := svc.Unlock(ctx, "", init.RecoveryPhrase); err != nil {
		t.Fatalf("unlock via recovery phrase: %v", err)
	}
	// And it is forgiving about how the user retypes or pastes it.
	messy := "  " + strings.ToUpper(strings.ReplaceAll(init.RecoveryPhrase, " ", "\n")) + "  "
	if _, err := svc.Unlock(ctx, "", messy); err != nil {
		t.Fatalf("unlock via messily-retyped phrase: %v", err)
	}
}

func TestService_writeGuardsRequireUnlock(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(ctx, "", EntryInput{Account: "me@gmail.com", Secret: testSecret})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Lock(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Put(ctx, "", EntryInput{Account: "x@y.z", Secret: "s"}); !errors.Is(err, ErrLocked) {
		t.Errorf("Put while locked: err = %v, want ErrLocked", err)
	}
	// Deleting requires unlock too: an agent that cannot read a credential should
	// not be able to destroy it.
	if err := svc.Delete(ctx, sum.Path); !errors.Is(err, ErrLocked) {
		t.Errorf("Delete while locked: err = %v, want ErrLocked", err)
	}
}

func TestService_APIKeyPutFindRevealAndUpdate(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(ctx, "", EntryInput{
		Kind: KindAPIKey, Name: "Prod", Platform: " OpenAI ",
		AccountIdentifier: "billing@example.com", WorkspaceIdentifier: "workspace-7",
		APIKey: "sk-service-secret",
	})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	stored, _ := fv.doc(sum.Path)
	if strings.Contains(string(stored.body), "sk-service-secret") {
		t.Fatalf("stored document leaked API key: %s", stored.body)
	}
	for _, query := range []string{"openai", "BILLING@EXAMPLE.COM", "workspace-7"} {
		found, err := svc.Find(ctx, query)
		if err != nil || len(found) != 1 || found[0].Path != sum.Path {
			t.Fatalf("Find(%q) = %+v, %v", query, found, err)
		}
	}
	rev, err := svc.Reveal(ctx, sum.Path)
	if err != nil {
		t.Fatalf("Reveal: %v", err)
	}
	if rev.APIKey != "sk-service-secret" || rev.Secrets[FieldAPIKey] != "sk-service-secret" {
		t.Fatalf("typed/secrets reveal = %+v", rev)
	}
	if _, err := svc.Put(ctx, sum.Path, EntryInput{
		Kind: KindAPIKey, Name: "Prod renamed", Platform: "OpenAI",
		AccountIdentifier: "billing-2@example.com", WorkspaceIdentifier: "workspace-8",
	}); err != nil {
		t.Fatalf("metadata update: %v", err)
	}
	rev, err = svc.Reveal(ctx, sum.Path)
	if err != nil || rev.APIKey != "sk-service-secret" || rev.Secrets[FieldAPIKey] != "sk-service-secret" {
		t.Fatalf("blank-key update reveal = %+v, %v", rev, err)
	}
}

func TestService_IdentityPutFindRevealAndUpdate(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(ctx, "", EntryInput{
		Kind: KindIdentity, Name: "Jane Doe", Notes: "government IDs",
		PersonalID: "P-1234567", SocialSecurityNumber: "123-45-6789",
	})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	stored, _ := fv.doc(sum.Path)
	for _, forbidden := range []string{"P-1234567", "123-45-6789"} {
		if strings.Contains(string(stored.body), forbidden) {
			t.Fatalf("stored document leaked identity value %q: %s", forbidden, stored.body)
		}
	}
	found, err := svc.Find(ctx, "jane doe")
	if err != nil || len(found) != 1 || found[0].Path != sum.Path {
		t.Fatalf("Find = %+v, %v", found, err)
	}
	for _, secretQuery := range []string{"P-1234567", "123-45-6789"} {
		found, err = svc.Find(ctx, secretQuery)
		if err != nil || len(found) != 0 {
			t.Fatalf("Find(%q) exposed identity secret: %+v, %v", secretQuery, found, err)
		}
	}
	rev, err := svc.Reveal(ctx, sum.Path)
	if err != nil {
		t.Fatalf("Reveal: %v", err)
	}
	if rev.Secrets[FieldPersonalID] != "P-1234567" || rev.Secrets[FieldSocialSecurityNumber] != "123-45-6789" {
		t.Fatalf("secrets reveal = %+v", rev)
	}
	if _, err := svc.Put(ctx, sum.Path, EntryInput{Kind: KindIdentity, Name: "Jane Q. Doe", Notes: "updated"}); err != nil {
		t.Fatalf("metadata update: %v", err)
	}
	rev, err = svc.Reveal(ctx, sum.Path)
	if err != nil || rev.Secrets[FieldPersonalID] != "P-1234567" || rev.Secrets[FieldSocialSecurityNumber] != "123-45-6789" {
		t.Fatalf("blank identifier update reveal = %+v, %v", rev, err)
	}
}

func TestService_Put_blankKindInheritsExistingKind(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(ctx, "", EntryInput{
		Kind: KindIdentity, Name: "Jane Doe", PersonalID: "P-1234567",
		Fields: []FieldInput{
			{Key: "Passport", Value: "X12345678", Secret: true},
			{Key: "Issuing country", Value: "US"},
		},
		FieldsSet: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Put(ctx, sum.Path, EntryInput{Name: "Jane Q. Doe"}); err != nil {
		t.Fatalf("blank-kind update: %v", err)
	}
	rev, err := svc.Reveal(ctx, sum.Path)
	if err != nil || rev.Kind != KindIdentity || rev.Secrets[FieldPersonalID] != "P-1234567" ||
		rev.Secrets["Passport"] != "X12345678" || len(rev.Fields) != 2 || rev.Fields[1].Value != "US" {
		t.Fatalf("updated identity = %+v, %v", rev, err)
	}
}

func TestService_Put_rejectsKindChange(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(ctx, "", EntryInput{Account: "me@gmail.com", Secret: testSecret})
	if err != nil {
		t.Fatal(err)
	}

	_, err = svc.Put(ctx, sum.Path, EntryInput{Kind: KindIdentity, Name: "Jane Doe"})
	if !errors.Is(err, ErrKindImmutable) {
		t.Fatalf("kind change: err = %v, want ErrKindImmutable", err)
	}
	rev, err := svc.Reveal(ctx, sum.Path)
	if err != nil || rev.Kind != KindPassword || rev.Password != testSecret {
		t.Fatalf("original entry after rejected kind change = %+v, %v", rev, err)
	}
}

func TestService_Put_updatePreservesCreatedAt(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	first, err := svc.Put(ctx, "", EntryInput{Name: "Gmail", Account: "me@gmail.com", Secret: "old"})
	if err != nil {
		t.Fatal(err)
	}
	original, err := svc.Client.ReadEntry(ctx, first.Path)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Put(ctx, first.Path, EntryInput{Name: "Gmail", Account: "me@gmail.com", Secret: "new"}); err != nil {
		t.Fatal(err)
	}
	updated, err := svc.Client.ReadEntry(ctx, first.Path)
	if err != nil {
		t.Fatal(err)
	}
	if updated.CreatedAt != original.CreatedAt {
		t.Error("update lost created_at")
	}
	rev, err := svc.Reveal(ctx, first.Path)
	if err != nil {
		t.Fatal(err)
	}
	if rev.Password != "new" {
		t.Fatalf("password = %q, want new", rev.Password)
	}
}

// Rotating the passphrase must not rewrite entries: that is the entire reason
// the data key is wrapped rather than derived per entry.
func TestService_RotatePassphrase_doesNotTouchEntries(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := context.Background()
	init, err := svc.Init(ctx, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, acct := range []string{"a@x.com", "b@x.com", "c@x.com"} {
		sum, err := svc.Put(ctx, "", EntryInput{Account: acct, Secret: "secret-" + acct})
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, sum.Path)
	}

	before := map[string]string{}
	for _, p := range paths {
		d, _ := fv.doc(p)
		before[p] = string(d.body)
	}

	const next = "a-brand-new-long-passphrase1"
	rot, err := svc.RotatePassphrase(ctx, testPassphrase, next)
	if err != nil {
		t.Fatalf("RotatePassphrase: %v", err)
	}
	if rot.RecoveryPhrase == "" {
		t.Error("rotation should issue a fresh recovery phrase; the old one still wraps the same keys")
	}
	// The old phrase must stop working, or a user who rotated *because* they
	// believed it was exposed has changed nothing.
	if _, err := svc.Unlock(ctx, "", init.RecoveryPhrase); err == nil {
		t.Error("the pre-rotation recovery phrase still unlocks the book")
	}
	if _, err := svc.Unlock(ctx, "", rot.RecoveryPhrase); err != nil {
		t.Errorf("the new recovery phrase does not unlock: %v", err)
	}

	for _, p := range paths {
		d, _ := fv.doc(p)
		if string(d.body) != before[p] {
			t.Errorf("entry %s was rewritten by a passphrase rotation", p)
		}
	}

	if _, err := svc.Unlock(ctx, next, ""); err != nil {
		t.Fatalf("unlock with new passphrase: %v", err)
	}
	if _, err := svc.Unlock(ctx, testPassphrase, ""); !errors.Is(err, ErrWrongPassphrase) {
		t.Error("old passphrase still works after rotation")
	}
	for i, p := range paths {
		rev, err := svc.Reveal(ctx, p)
		if err != nil {
			t.Fatalf("reveal %s after rotation: %v", p, err)
		}
		if want := "secret-" + []string{"a@x.com", "b@x.com", "c@x.com"}[i]; rev.Password != want {
			t.Fatalf("reveal %s = %q, want %q", p, rev.Password, want)
		}
	}
}

func TestService_RotateDEK_reEncryptsEveryEntry(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{}
	for _, acct := range []string{"a@x.com", "b@x.com", "c@x.com"} {
		sum, err := svc.Put(ctx, "", EntryInput{Account: acct, Secret: "secret-" + acct})
		if err != nil {
			t.Fatal(err)
		}
		secrets[sum.Path] = "secret-" + acct
	}
	firstDEK := mustEntry(t, svc, ctx, firstKey(secrets)).DEKID

	res, err := svc.RotateDEK(ctx, testPassphrase)
	if err != nil {
		t.Fatalf("RotateDEK: %v", err)
	}
	if res.Rotated != 3 || !res.Complete || len(res.Failed) != 0 {
		t.Fatalf("RotateDEK = %+v", res)
	}
	if res.NewDEKID == firstDEK {
		t.Fatal("rotation reused the same data key id")
	}

	for path, want := range secrets {
		e := mustEntry(t, svc, ctx, path)
		if e.DEKID != res.NewDEKID {
			t.Errorf("%s still references %q", path, e.DEKID)
		}
		rev, err := svc.Reveal(ctx, path)
		if err != nil {
			t.Fatalf("reveal %s: %v", path, err)
		}
		if rev.Password != want {
			t.Errorf("%s password = %q, want %q", path, rev.Password, want)
		}
	}

	// Once complete, the old key is pruned; reopening must yield only the new one.
	kr, err := svc.openKeyring(ctx, vaultcrypto.KeyringPath, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	defer kr.Zero()
	if len(kr.DEKs) != 1 {
		t.Fatalf("keyring holds %d keys after a complete rotation, want 1", len(kr.DEKs))
	}
	_ = fv
}

// A data-key rotation cannot be atomic — there is no cross-document transaction —
// so an interruption must leave the book fully readable and the rotation must be
// resumable by simply running it again.
func TestService_RotateDEK_interruptedStaysReadableAndResumes(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{}
	for _, acct := range []string{"a@x.com", "b@x.com", "c@x.com", "d@x.com"} {
		sum, err := svc.Put(ctx, "", EntryInput{Account: acct, Secret: "secret-" + acct})
		if err != nil {
			t.Fatal(err)
		}
		secrets[sum.Path] = "secret-" + acct
	}

	// Fail every entry write after the first, mid-rotation.
	migrated := 0
	fv.mu.Lock()
	fv.failWrites = func(path string) bool {
		if !strings.HasPrefix(path, vaultcrypto.EntryPrefix) {
			return false
		}
		migrated++
		return migrated > 1
	}
	fv.mu.Unlock()

	res, err := svc.RotateDEK(ctx, testPassphrase)
	if err != nil {
		t.Fatalf("RotateDEK returned a hard error: %v", err)
	}
	if res.Complete {
		t.Fatal("rotation reported complete despite write failures")
	}
	if len(res.Failed) != 3 || res.Rotated != 1 {
		t.Fatalf("partial rotation = %+v", res)
	}

	// The keyring must still hold both keys, so the un-migrated entries remain
	// readable. This is the property that makes a crash survivable.
	kr, err := svc.openKeyring(ctx, vaultcrypto.KeyringPath, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	if len(kr.DEKs) != 2 {
		t.Fatalf("keyring holds %d keys after a partial rotation, want 2", len(kr.DEKs))
	}
	kr.Zero()

	// Every entry still opens, whichever key it names.
	if _, err := svc.Unlock(ctx, testPassphrase, ""); err != nil {
		t.Fatal(err)
	}
	for path, want := range secrets {
		rev, err := svc.Reveal(ctx, path)
		if err != nil {
			t.Fatalf("entry %s unreadable after interrupted rotation: %v", path, err)
		}
		if rev.Password != want {
			t.Errorf("%s = %q, want %q", path, rev.Password, want)
		}
	}

	// Re-running finishes the job.
	fv.mu.Lock()
	fv.failWrites = nil
	fv.mu.Unlock()

	res, err = svc.RotateDEK(ctx, testPassphrase)
	if err != nil {
		t.Fatalf("resumed RotateDEK: %v", err)
	}
	if !res.Complete || len(res.Failed) != 0 {
		t.Fatalf("resumed rotation = %+v", res)
	}
	for path, want := range secrets {
		rev, err := svc.Reveal(ctx, path)
		if err != nil {
			t.Fatalf("reveal %s after resume: %v", path, err)
		}
		if rev.Password != want {
			t.Errorf("%s = %q, want %q", path, rev.Password, want)
		}
		if e := mustEntry(t, svc, ctx, path); e.DEKID != res.NewDEKID {
			t.Errorf("%s still on %q after a complete rotation", path, e.DEKID)
		}
	}
}

func TestService_Find(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	for _, in := range []EntryInput{
		{Name: "Gmail", Account: "me@gmail.com", URL: "https://mail.google.com", Secret: "s1"},
		{Name: "GitHub", Account: "zf@example.com", URL: "https://github.com", Secret: "s2"},
	} {
		if _, err := svc.Put(ctx, "", in); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct{ query, want string }{
		{"gmail", "Gmail"},       // by name
		{"GITHUB", "GitHub"},     // case-insensitive
		{"zf@example", "GitHub"}, // by account
		{"google.com", "Gmail"},  // by url
	} {
		got, err := svc.Find(ctx, tc.query)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Name != tc.want {
			t.Errorf("Find(%q) = %+v, want one %s", tc.query, got, tc.want)
		}
	}
	if all, err := svc.Find(ctx, ""); err != nil || len(all) != 2 {
		t.Errorf("Find(\"\") = %+v, %v", all, err)
	}
	if none, err := svc.Find(ctx, "nonexistent"); err != nil || len(none) != 0 {
		t.Errorf("Find(nonexistent) = %+v, %v", none, err)
	}
}

func TestService_Delete(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(ctx, "", EntryInput{Account: "me@gmail.com", Secret: testSecret})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, sum.Path); err != nil {
		t.Fatal(err)
	}
	if list, err := svc.List(ctx); err != nil || len(list) != 0 {
		t.Fatalf("List after delete = %+v, %v", list, err)
	}
	// The keyring is not reachable through the entry API.
	if err := svc.Delete(ctx, vaultcrypto.KeyringPath); err == nil {
		t.Error("Delete accepted the keyring path")
	}
}

// The keyring lives in the same collection as the entries and must never be
// mistaken for one.
func TestService_List_ignoresKeyring(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	list, err := svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("a book with only a keyring listed %d entries", len(list))
	}
}

func mustEntry(t *testing.T, svc *Service, ctx context.Context, path string) *Entry {
	t.Helper()
	e, err := svc.Client.ReadEntry(ctx, path)
	if err != nil {
		t.Fatalf("ReadEntry(%s): %v", path, err)
	}
	return e
}

func firstKey(m map[string]string) string {
	for k := range m {
		return k
	}
	return ""
}

// The recovery phrase must survive a data-key rotation.
//
// Regression test for a real bug: RotateDEK used to rewrite only the passphrase
// wrap and then prune the old data key, leaving the recovery wrap describing a
// key no entry used. The book still *opened* by recovery phrase and then failed
// every read with ErrUnknownDEK — the user's fallback silently gone, with the
// rotation reporting success.
func TestService_RotateDEK_recoveryPhraseStillWorks(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	init, err := svc.Init(ctx, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(ctx, "", EntryInput{Account: "a@x.com", Secret: "secret-a"})
	if err != nil {
		t.Fatal(err)
	}

	rot, err := svc.RotateDEK(ctx, testPassphrase)
	if err != nil {
		t.Fatalf("RotateDEK: %v", err)
	}
	if !rot.Complete {
		t.Fatalf("rotation incomplete: %+v", rot)
	}
	// A completed rotation discards the key the old phrase wraps, so it must hand
	// back a replacement — otherwise the user is left with no working fallback.
	if rot.RecoveryPhrase == "" {
		t.Fatal("completed rotation issued no new recovery phrase")
	}
	if err := ValidateRecoveryPhrase(rot.RecoveryPhrase); err != nil {
		t.Fatalf("rotation issued an invalid phrase: %v", err)
	}
	if rot.RecoveryPhrase == init.RecoveryPhrase {
		t.Fatal("rotation reissued the same phrase")
	}

	// The new phrase must open the book AND read entries — opening alone is what
	// made the original bug invisible.
	if _, err := svc.Unlock(ctx, "", rot.RecoveryPhrase); err != nil {
		t.Fatalf("unlock with the post-rotation phrase: %v", err)
	}
	rev, err := svc.Reveal(ctx, sum.Path)
	if err != nil {
		t.Fatalf("reveal after recovery unlock: %v", err)
	}
	if rev.Password != "secret-a" {
		t.Fatalf("revealed %q, want secret-a", rev.Password)
	}
}

// An interrupted rotation must leave the book readable by BOTH secrets: the
// keyring still holds the old and new data keys, so the un-migrated entries are
// still reachable.
func TestService_RotateDEK_interruptedKeepsRecoveryUsable(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := context.Background()

	init, err := svc.Init(ctx, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{}
	for _, acct := range []string{"a@x.com", "b@x.com", "c@x.com"} {
		sum, err := svc.Put(ctx, "", EntryInput{Account: acct, Secret: "secret-" + acct})
		if err != nil {
			t.Fatal(err)
		}
		secrets[sum.Path] = "secret-" + acct
	}

	// Fail every entry write, so the rotation cannot complete or prune.
	fv.mu.Lock()
	fv.failWrites = func(path string) bool { return strings.HasPrefix(path, vaultcrypto.EntryPrefix) }
	fv.mu.Unlock()

	rot, err := svc.RotateDEK(ctx, testPassphrase)
	if err != nil {
		t.Fatalf("RotateDEK: %v", err)
	}
	if rot.Complete {
		t.Fatal("rotation reported complete despite failing every entry write")
	}
	// Nothing was pruned, so the original phrase still describes live keys and no
	// replacement should have been issued.
	if rot.RecoveryPhrase != "" {
		t.Error("an incomplete rotation should not issue a new phrase")
	}

	fv.mu.Lock()
	fv.failWrites = nil
	fv.mu.Unlock()

	if _, err := svc.Unlock(ctx, "", init.RecoveryPhrase); err != nil {
		t.Fatalf("original phrase stopped working after a failed rotation: %v", err)
	}
	for path, want := range secrets {
		rev, err := svc.Reveal(ctx, path)
		if err != nil {
			t.Fatalf("entry %s unreadable via recovery after interrupted rotation: %v", path, err)
		}
		if rev.Password != want {
			t.Errorf("%s = %q, want %q", path, rev.Password, want)
		}
	}
}

func TestService_ResetPassphrase(t *testing.T) {
	svc, fv := newTestService(t)
	ctx := context.Background()

	init, err := svc.Init(ctx, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(ctx, "", EntryInput{Account: "a@x.com", Secret: "secret-a"})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := fv.doc(sum.Path)

	const next = "a-brand-new-long-passphrase1"
	res, err := svc.ResetPassphrase(ctx, init.RecoveryPhrase, next)
	if err != nil {
		t.Fatalf("ResetPassphrase: %v", err)
	}

	// The whole point: the user is back to a passphrase they chose, without
	// having needed the old one.
	if _, err := svc.Unlock(ctx, next, ""); err != nil {
		t.Fatalf("new passphrase does not unlock: %v", err)
	}
	if _, err := svc.Unlock(ctx, testPassphrase, ""); !errors.Is(err, ErrWrongPassphrase) {
		t.Error("the old passphrase still unlocks after a reset")
	}
	// A fresh phrase is issued and the old one retired, so a reset prompted by a
	// suspected exposure actually changes something.
	if res.RecoveryPhrase == "" || res.RecoveryPhrase == init.RecoveryPhrase {
		t.Error("reset should issue a new, different recovery phrase")
	}
	if _, err := svc.Unlock(ctx, "", init.RecoveryPhrase); err == nil {
		t.Error("the pre-reset phrase still unlocks")
	}

	// Entries are untouched — this rewrites a key wrap, not the data.
	after, _ := fv.doc(sum.Path)
	if string(after.body) != string(before.body) {
		t.Error("reset rewrote an entry")
	}
	rev, err := svc.Reveal(ctx, sum.Path)
	if err != nil || rev.Password != "secret-a" {
		t.Fatalf("entry unreadable after reset: %q %v", rev.Password, err)
	}
}

func TestService_ResetPassphrase_errors(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	init, err := svc.Init(ctx, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}

	// A mistyped word is caught by the checksum, before the expensive unwrap, and
	// reported distinctly from "wrong phrase" so the user knows to check spelling.
	words := strings.Fields(init.RecoveryPhrase)
	typo := append([]string{}, words...)
	typo[0] = "notarealword"
	if _, err := svc.ResetPassphrase(ctx, strings.Join(typo, " "), "a-brand-new-long-passphrase1"); !errors.Is(err, ErrInvalidRecoveryPhrase) {
		t.Errorf("typo: err = %v, want ErrInvalidRecoveryPhrase", err)
	}

	// A valid but wrong phrase gets the ordinary wrong-secret error.
	other, err := NewRecoveryPhrase()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResetPassphrase(ctx, other, "a-brand-new-long-passphrase1"); !errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("wrong phrase: err = %v, want ErrWrongPassphrase", err)
	}

	if _, err := svc.ResetPassphrase(ctx, init.RecoveryPhrase, "short"); !errors.Is(err, ErrPassphraseTooShort) {
		t.Errorf("short new passphrase: err = %v, want ErrPassphraseTooShort", err)
	}
	if _, err := svc.ResetPassphrase(ctx, "", "a-brand-new-long-passphrase1"); !errors.Is(err, vaultcrypto.ErrPasswordRequired) {
		t.Errorf("empty phrase: err = %v, want ErrPasswordRequired", err)
	}

	// None of the failures may have changed anything.
	if _, err := svc.Unlock(ctx, testPassphrase, ""); err != nil {
		t.Errorf("a failed reset damaged the keyring: %v", err)
	}
}

// New books advertise the phrase format so the UI can offer an upgrade to books
// still holding the original code.
func TestService_Status_reportsRecoveryFormat(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	st, err := svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.RecoveryFormat != RecoveryFormatBIP39 {
		t.Fatalf("RecoveryFormat = %q, want %q", st.RecoveryFormat, RecoveryFormatBIP39)
	}
	// Absent marker means a book written before the phrase existed.
	if got := recoveryFormatFromMetadata(map[string]any{}); got != RecoveryFormatCode {
		t.Errorf("missing marker = %q, want %q", got, RecoveryFormatCode)
	}
}

// Books issued a dash-grouped code before BIP-39 must keep opening: they are
// only migrated when their passphrase next changes.
func TestService_Unlock_acceptsLegacyRecoveryCode(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}

	// Rewrite the recovery wrap the way the old code path did.
	kr, err := svc.openKeyring(ctx, vaultcrypto.KeyringPath, testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	defer kr.Zero()
	const legacy = "K7M2-QP9X-4RTV-8WYZ-3HJK-5NPS"
	sealed, err := kr.Seal(legacyNormalizeRecoveryCode(legacy))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Client.WriteEncrypted(ctx, vaultcrypto.RecoveryPath, sealed.Ciphertext, sealed.Envelope, nil); err != nil {
		t.Fatal(err)
	}

	for name, typed := range map[string]string{
		"as issued": legacy,
		"lowercase": strings.ToLower(legacy),
		"no dashes": strings.ReplaceAll(legacy, "-", ""),
		"padded":    "  " + legacy + "  ",
	} {
		if _, err := svc.Unlock(ctx, "", typed); err != nil {
			t.Errorf("%s: legacy code failed to unlock: %v", name, err)
		}
	}
}
