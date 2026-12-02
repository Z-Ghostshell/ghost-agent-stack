package passwordbook

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

func referenceFixture() Reference {
	return Reference{Version: 1, AgentID: "agent-1", Book: strings.Repeat("a", 64), EntryVersion: strings.Repeat("b", 64), Field: FieldSecret, Path: "entries/test"}
}

func mustReferenceURI(t *testing.T, ref Reference) string {
	t.Helper()
	uri, err := ref.URI()
	if err != nil {
		t.Fatal(err)
	}
	return uri
}

func TestReferenceCanonicalRoundTrip(t *testing.T) {
	for _, tc := range []struct{ agent, field, path string }{
		{"agent-1", "secret", "entries/test"},
		{"代理/! '()*+?#%", "密码/! '()*+?#%", "entries/项目/! '()*+?#%"},
		{"AZaz09-._~", "AZaz09-._~", "entries/.hidden/has..dots"},
		{strings.Repeat("界", 42) + "ab", strings.Repeat("界", 42) + "ab", strings.Repeat("界", 682) + "ab"},
	} {
		ref := referenceFixture()
		ref.AgentID, ref.Field, ref.Path = tc.agent, tc.field, tc.path
		uri := mustReferenceURI(t, ref)
		parsed, err := ParseReference(uri)
		if err != nil || parsed != ref {
			t.Fatalf("roundtrip failed: %v", err)
		}
		if strings.ContainsAny(uri, " !'()*+?#") || len(strings.Split(strings.TrimPrefix(uri, referencePrefix), "/")) != 5 {
			t.Fatal("URI emitted reserved literals or raw path separators")
		}
		body, err := json.Marshal(ref)
		if err != nil {
			t.Fatal(err)
		}
		var decoded Reference
		if json.Unmarshal(body, &decoded) != nil || decoded != ref {
			t.Fatal("JSON reference roundtrip failed")
		}
	}
	ref := referenceFixture()
	ref.AgentID, ref.Field, ref.Path = "代理", "a/b!", "entries/文"
	want := referencePrefix + "%E4%BB%A3%E7%90%86/" + ref.Book + "/" + ref.EntryVersion + "/a%2Fb%21/entries%2F%E6%96%87"
	if got := mustReferenceURI(t, ref); got != want {
		t.Fatalf("encoding contract: %s", got)
	}
}

func TestReferenceRejectsMalformedAndNoncanonical(t *testing.T) {
	base := mustReferenceURI(t, referenceFixture())
	cases := []string{
		"", strings.Repeat("a", MaxReferenceURIBytes+1), " " + base, base + " ",
		strings.Replace(base, "ghost:", "GHOST:", 1), strings.Replace(base, "password/", "PASSWORD/", 1),
		strings.Replace(base, "/v1/", "/v2/", 1), strings.Replace(base, "password/", "user@password/", 1),
		strings.Replace(base, "password/", "password:80/", 1), base + "?q=a", base + "#a", base + "/",
		strings.Replace(base, "%2F", "/", 1), strings.Replace(base, "%2F", "%2f", 1),
		strings.Replace(base, "agent-1", "%61gent-1", 1), strings.Replace(base, "secret", "secre%74", 1),
		strings.Replace(base, "agent-1", "代理", 1), strings.Replace(base, "agent-1", "%FF", 1),
		strings.Replace(base, "agent-1", "%C0%AF", 1), strings.Replace(base, "secret", "%ED%A0%80", 1),
		strings.Replace(base, "secret", "%", 1), strings.Replace(base, "secret", "%GG", 1),
		strings.Replace(base, "agent-1", "", 1), strings.Replace(base, "secret", "", 1),
		strings.Replace(base, "secret", "totp", 1), strings.Replace(base, "secret", "a+b", 1),
		strings.Replace(base, strings.Repeat("a", 64), strings.Repeat("A", 64), 1),
		strings.Replace(base, strings.Repeat("b", 64), strings.Repeat("b", 63), 1),
	}
	for _, value := range []string{"\x00", "\x1f", "\x7f", "\u0085", "\u009f", "\\", strings.Repeat("界", 43)} {
		cases = append(cases, strings.Replace(base, "agent-1", referenceComponent(value), 1), strings.Replace(base, "secret", referenceComponent(value), 1))
	}
	for _, path := range []string{"", "/entries/a", "entries/", "entries//a", "entries/./a", "entries/../a", "entries/a\\b", "entries/a\u0085", strings.Repeat("a", 2049)} {
		cases = append(cases, strings.Replace(base, "entries%2Ftest", referenceComponent(path), 1))
	}
	for i, uri := range cases {
		if ref, err := ParseReference(uri); !errors.Is(err, ErrInvalidReference) || ref != (Reference{}) {
			t.Fatalf("invalid case %d accepted", i)
		}
	}
	for _, change := range []func(*Reference){
		func(r *Reference) { r.Version = 2 }, func(r *Reference) { r.AgentID = "\xff" },
		func(r *Reference) { r.Book = "bad" }, func(r *Reference) { r.EntryVersion = "bad" },
		func(r *Reference) { r.Field = FieldTOTP }, func(r *Reference) { r.Path = "../a" },
	} {
		ref := referenceFixture()
		change(&ref)
		if uri, err := ref.URI(); !errors.Is(err, ErrInvalidReference) || uri != "" {
			t.Fatal("serializer accepted invalid reference")
		}
	}
}

func TestReferenceBookFingerprint(t *testing.T) {
	one := Key{TenantID: "a|b", CollectionID: "c", AgentID: "one"}
	two := Key{TenantID: "a", CollectionID: "b|c", AgentID: "one"}
	if bookFingerprint(one) == bookFingerprint(two) {
		t.Fatal("book tuple collision")
	}
	two = one
	two.AgentID, two.PrincipalID, two.SessionID = "other", "human", "session"
	if bookFingerprint(one) != bookFingerprint(two) {
		t.Fatal("fingerprint is not physical-book scoped")
	}
	if !lowercaseSHA256(bookFingerprint(one)) || strings.Contains(bookFingerprint(one), one.TenantID) {
		t.Fatal("fingerprint exposed tenant or invalid digest")
	}
}

func TestReferenceGetLockedAndHumanOnlyReveal(t *testing.T) {
	_, svc, _, ctx, k, path := newBrokerFixture(t)
	snapshot, _ := svc.Sessions.Get(k)
	defer snapshot.Release()
	svc.Sessions.Lock(k)
	result, err := svc.GetWithReferences(context.Background(), path)
	if err != nil || len(result.References) != 1 {
		t.Fatalf("locked reference issuance: %v", err)
	}
	item := result.References[0]
	ref, err := ParseReference(item.Reference)
	if err != nil || ref.AgentID != svc.AgentID || ref.Book != bookFingerprint(k) || ref.Path != path || ref.Field != FieldSecret {
		t.Fatalf("invalid issued reference: %v", err)
	}
	if !strings.Contains(item.Markdown, "]("+item.Reference+")") {
		t.Fatal("missing copy-ready Markdown")
	}
	body, _ := json.Marshal(result)
	var flat map[string]any
	_ = json.Unmarshal(body, &flat)
	if flat["path"] != path || flat["kind"] != KindPassword || flat["summary"] != nil || flat["references"] == nil {
		t.Fatal("get no longer returns flat metadata plus references")
	}
	for _, forbidden := range []string{brokerSecretCanary, brokerTOTPSeed, k.TenantID, "\"ct\"", "\"nonce\"", "\"dek_id\""} {
		if bytes.Contains(body, []byte(forbidden)) {
			t.Fatalf("metadata exposed forbidden material %q", forbidden)
		}
	}
	if value, err := svc.RevealReference(ctx, item.Reference); !errors.Is(err, ErrLocked) || value != nil {
		t.Fatal("reference unlocked the book")
	}
	// Even an internal/unscoped unlock cannot turn the URI into bearer authority.
	internal := k
	internal.PrincipalID, internal.SessionID = "", ""
	svc.Sessions.Unlock(internal, map[string]DEK{snapshot.ActiveDEKID: append(DEK(nil), snapshot.DEKs[snapshot.ActiveDEKID]...)}, snapshot.ActiveDEKID)
	if value, err := svc.RevealReference(context.Background(), item.Reference); !errors.Is(err, ErrApprovalRequired) || value != nil {
		t.Fatal("unscoped caller revealed by possessing URI")
	}
	svc.Sessions.Unlock(k, map[string]DEK{snapshot.ActiveDEKID: append(DEK(nil), snapshot.DEKs[snapshot.ActiveDEKID]...)}, snapshot.ActiveDEKID)
	for _, identity := range []Identity{{PrincipalID: "other", SessionID: "ui-session"}, {PrincipalID: "human", SessionID: "other"}} {
		if value, err := svc.RevealReference(WithIdentity(context.Background(), identity), item.Reference); !errors.Is(err, ErrLocked) || value != nil {
			t.Fatal("reference reused another human session's unlock")
		}
	}
	revealed, err := svc.RevealReference(ctx, item.Reference)
	if err != nil || revealed.Value != brokerSecretCanary || revealed.Reference != item.Reference || revealed.Path != path || revealed.Field != FieldSecret {
		t.Fatalf("human reveal failed: %v", err)
	}
	body, _ = json.Marshal(revealed)
	flat = nil
	_ = json.Unmarshal(body, &flat)
	if len(flat) != 4 || bytes.Contains(body, []byte(brokerTOTPSeed)) {
		t.Fatal("reference reveal returned unrelated metadata or secret")
	}
}

func TestReferenceIssuanceOmitsEmptyUnsetAndTOTP(t *testing.T) {
	_, svc, _, ctx, k, path := newBrokerFixture(t)
	sess, _ := svc.Sessions.Get(k)
	defer sess.Release()
	dek, _ := sess.Active()
	entry, err := BuildEntry(EntryInput{Kind: KindIdentity, Name: "identity", PersonalID: "personal-canary", Fields: []FieldInput{
		{Key: "custom", Secret: true, Value: "custom-canary"}, {Key: "public", Value: "metadata"},
	}}, dek, sess.ActiveDEKID, path, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	ct, nonce, err := vaultcrypto.SealField(dek, nil, fieldAAD(entry.DEKID, path, "empty"))
	if err != nil {
		t.Fatal(err)
	}
	entry.Secrets["empty"] = &SealedField{Cipher: vaultcrypto.CipherAESGCM, CT: base64.RawURLEncoding.EncodeToString(ct), Nonce: base64.RawURLEncoding.EncodeToString(nonce)}
	entry.Secrets["unset"] = nil
	entry.Secrets["malformed"] = &SealedField{Cipher: vaultcrypto.CipherAESGCM, CT: "bad!"}
	entry.Secrets["totp"], _ = sealField(dek, brokerTOTPSeed, entry.DEKID, path, "totp")
	entry.Secrets[strings.Repeat("界", 43)], _ = sealField(dek, "long-key-canary", entry.DEKID, path, strings.Repeat("界", 43))
	if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
		t.Fatal(err)
	}
	svc.Sessions.Lock(k)
	result, err := svc.GetWithReferences(context.Background(), path)
	if err != nil || len(result.References) != 2 || result.References[0].Field != "custom" || result.References[1].Field != FieldPersonalID {
		t.Fatalf("empty/unset fields issued references: %v", err)
	}
	body, _ := json.Marshal(result)
	for _, canary := range []string{"personal-canary", "custom-canary", brokerTOTPSeed, "long-key-canary"} {
		if bytes.Contains(body, []byte(canary)) {
			t.Fatal("issuance exposed plaintext")
		}
	}
}

func TestReferenceOnlyDecryptsSelectedSlotAndRejectsEmpty(t *testing.T) {
	_, svc, _, ctx, k, path := newBrokerFixture(t)
	entry, err := svc.Client.ReadEntry(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	entry.TOTP.CT = "invalid-unrelated-ciphertext"
	if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
		t.Fatal(err)
	}
	issued, err := svc.GetWithReferences(ctx, path)
	if err != nil || len(issued.References) != 1 {
		t.Fatalf("issue with corrupt unrelated slot: %v", err)
	}
	if result, err := svc.RevealReference(ctx, issued.References[0].Reference); err != nil || result.Value != brokerSecretCanary {
		t.Fatalf("reference decrypted unrelated slot: %v", err)
	}
	sess, _ := svc.Sessions.Get(k)
	defer sess.Release()
	dek, _ := sess.Active()
	ct, nonce, err := vaultcrypto.SealField(dek, nil, fieldAAD(entry.DEKID, path, FieldSecret))
	if err != nil {
		t.Fatal(err)
	}
	entry.Secret = &SealedField{Cipher: vaultcrypto.CipherAESGCM, CT: base64.RawURLEncoding.EncodeToString(ct), Nonce: base64.RawURLEncoding.EncodeToString(nonce)}
	if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
		t.Fatal(err)
	}
	issued, err = svc.GetWithReferences(ctx, path)
	if err != nil || issued.References == nil || len(issued.References) != 0 {
		t.Fatal("empty-only entry should return a nonnil empty reference array")
	}
	// A caller can construct a canonical locator, but cannot make an empty slot
	// count as a usable password wrap or bypass independent session checks.
	ref := Reference{Version: 1, AgentID: svc.AgentID, Book: bookFingerprint(k), EntryVersion: EntryVersion(entry), Field: FieldSecret, Path: path}
	if result, err := svc.RevealReference(ctx, mustReferenceURI(t, ref)); !errors.Is(err, ErrFieldNotFound) || result != nil {
		t.Fatal("empty value exposed by fabricated reference")
	}
}

func TestReferenceLabelsEscapeMarkdown(t *testing.T) {
	label := referenceLabel(Summary{Name: "x](https://evil.invalid)\n<img> &amp; `bold`\u202e"}, "secret")
	if strings.ContainsAny(label, "\n\r\u202e") {
		t.Fatal("control or direction formatting in display label")
	}
	escaped := escapeMarkdownLabel(label)
	for _, literal := range []string{`\]`, `\(`, `\<`, `\&`, "\\`"} {
		if !strings.Contains(escaped, literal) {
			t.Fatalf("Markdown label missing escape %q", literal)
		}
	}
	if len([]rune(referenceLabel(Summary{Name: strings.Repeat("界", 1000)}, "secret"))) > 160 {
		t.Fatal("unbounded display label")
	}
}

func TestReferenceRejectsChangedRecreatedAndWrongBindings(t *testing.T) {
	_, svc, _, ctx, k, path := newBrokerFixture(t)
	result, err := svc.GetWithReferences(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	uri := result.References[0].Reference
	original, _ := ParseReference(uri)
	for _, change := range []func(*Reference){
		func(r *Reference) { r.AgentID = "other" },
		func(r *Reference) { r.Book = bookFingerprint(Key{TenantID: k.TenantID, CollectionID: "other"}) },
		func(r *Reference) { r.Book = bookFingerprint(Key{TenantID: "other", CollectionID: k.CollectionID}) },
	} {
		ref := original
		change(&ref)
		if value, err := svc.RevealReference(ctx, mustReferenceURI(t, ref)); !errors.Is(err, ErrReferenceMismatch) || value != nil {
			t.Fatal("wrong reference binding accepted")
		}
	}
	entry, _ := svc.Client.ReadEntry(ctx, path)
	entry.Name += " metadata edit at same timestamp"
	if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
		t.Fatal(err)
	}
	if value, err := svc.RevealReference(ctx, uri); !errors.Is(err, ErrEntryChanged) || value != nil {
		t.Fatal("same-timestamp edit retargeted reference")
	}
	if err := svc.Delete(ctx, path); err != nil {
		t.Fatal(err)
	}
	if value, err := svc.RevealReference(ctx, uri); !errors.Is(err, ErrEntryNotFound) || value != nil {
		t.Fatal("deleted entry revealed")
	}
	if _, err := svc.Put(ctx, path, EntryInput{Name: "synthetic", Account: "synthetic@example.invalid", Secret: brokerSecretCanary, TOTP: brokerTOTPSeed}); err != nil {
		t.Fatal(err)
	}
	if value, err := svc.RevealReference(ctx, uri); !errors.Is(err, ErrEntryChanged) || value != nil {
		t.Fatal("recreated entry retargeted reference")
	}
	updated, err := svc.GetWithReferences(ctx, path)
	if err != nil || len(updated.References) != 1 {
		t.Fatalf("new reference after recreation: %v", err)
	}
	if value, err := svc.RevealReference(ctx, updated.References[0].Reference); err != nil || value.Value != brokerSecretCanary {
		t.Fatalf("fresh reference could not reveal recreation: %v", err)
	}
	// New API calls re-resolve a fresh Client binding; old URI must not resolve
	// against a recreated collection, even when its ciphertext was copied intact.
	for _, binding := range []struct{ tenant, collection, agent string }{
		{k.TenantID, "new-collection", svc.AgentID}, {"new-tenant", k.CollectionID, svc.AgentID}, {k.TenantID, k.CollectionID, "new-agent"},
	} {
		client := NewClient(svc.Client.Endpoint, binding.tenant, svc.Client.APIKey, svc.Client.Collection)
		client.collID = binding.collection
		rebound := NewService(client, svc.Sessions, binding.agent)
		if value, err := rebound.RevealReference(ctx, uri); !errors.Is(err, ErrReferenceMismatch) || value != nil {
			t.Fatal("rebound service accepted previous reference")
		}
	}
}

func TestReferenceSingleSnapshotIssuanceAndPinnedRead(t *testing.T) {
	_, svc, fv, ctx, k, path := newBrokerFixture(t)
	entry, _ := svc.Client.ReadEntry(ctx, path)
	originalVersion := EntryVersion(entry)
	var reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/paths/") {
			reads.Add(1)
			if !strings.Contains(r.URL.Path, "/collections/"+k.CollectionID+"/") {
				t.Error("read re-resolved book after reference/session validation")
			}
			// A concurrent resolver updates the cache after request dispatch. The
			// reference still has to describe the physical book actually read.
			svc.Client.collMu.Lock()
			svc.Client.collID = "other-collection"
			svc.Client.collMu.Unlock()
		}
		fv.ServeHTTP(w, r)
	}))
	defer server.Close()
	svc.Client.Endpoint = server.URL
	result, err := svc.GetWithReferences(context.Background(), path)
	if err != nil || reads.Load() != 1 {
		t.Fatalf("issuance did not use single snapshot: %v", err)
	}
	ref, _ := ParseReference(result.References[0].Reference)
	if ref.EntryVersion != originalVersion || ref.Book != bookFingerprint(k) || result.Name != entry.Name {
		t.Fatal("summary/version/book did not describe same snapshot")
	}
	svc.Client.collMu.Lock()
	svc.Client.collID = k.CollectionID
	svc.Client.collMu.Unlock()
	value, err := svc.RevealReference(ctx, result.References[0].Reference)
	if err != nil || value.Value != brokerSecretCanary || reads.Load() != 2 {
		t.Fatalf("pinned reference reveal failed: %v", err)
	}
}

func TestReferenceConcurrentLockEditAndCancellation(t *testing.T) {
	for _, action := range []string{"lock", "replace-unlock", "edit", "cancel"} {
		t.Run(action, func(t *testing.T) {
			svc, paused := newPausedService(t)
			ctx, cancel := context.WithCancel(WithIdentity(context.Background(), Identity{PrincipalID: "human", SessionID: "ui"}))
			defer cancel()
			k, err := svc.key(ctx)
			if err != nil {
				t.Fatal(err)
			}
			dek := testDEK(t)
			defer vaultcrypto.Zero(dek)
			path := "entries/late-reference"
			entry, err := BuildEntry(EntryInput{Name: "test", Account: "a@example.invalid", Secret: brokerSecretCanary}, dek, "dek", path, time.Now(), "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
				t.Fatal(err)
			}
			svc.Sessions.Unlock(k, map[string]DEK{"dek": append(DEK(nil), dek...)}, "dek")
			result, err := svc.GetWithReferences(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			entered, resume := paused.pause(t, http.MethodGet, path, true)
			done := make(chan error, 1)
			go func() {
				value, err := svc.RevealReference(ctx, result.References[0].Reference)
				if value != nil {
					done <- errors.New("late reference returned plaintext")
					return
				}
				done <- err
			}()
			waitForRequest(t, entered)
			want := ErrLocked
			switch action {
			case "lock":
				lockDuringRequest(t, svc, ctx)
			case "replace-unlock":
				svc.Sessions.Unlock(k, map[string]DEK{"dek": append(DEK(nil), dek...)}, "dek")
			case "edit":
				entry.Name += " edited remotely"
				if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
					t.Fatal(err)
				}
				want = ErrEntryChanged
			case "cancel":
				cancel()
				want = context.Canceled
			}
			resume()
			if err := awaitServiceError(t, done); !errors.Is(err, want) && (action != "cancel" || !errors.Is(err, ErrLocked)) {
				t.Fatalf("late reference error = %v, want %v", err, want)
			}
		})
	}
}
