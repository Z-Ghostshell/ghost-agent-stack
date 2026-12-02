package passwordbook

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

func TestRevealFieldOnlyDecryptsRequestedSlot(t *testing.T) {
	_, svc, _, ctx, _, path := newBrokerFixture(t)
	entry, err := svc.Client.ReadEntry(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	// Deliberately corrupt the OTHER secret. Field-scoped reveal must neither
	// decrypt it nor fail because it would fail whole-entry reveal.
	entry.TOTP = &SealedField{CT: "invalid ciphertext", Nonce: "invalid nonce"}
	if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
		t.Fatal(err)
	}
	field, err := svc.RevealField(ctx, path, FieldSecret)
	if err != nil || field.Value != brokerSecretCanary || field.Field != FieldSecret || field.Path != path {
		t.Fatalf("single-field reveal failed: %v", err)
	}
	body, err := json.Marshal(field)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 3 || bytes.Contains(body, []byte(brokerTOTPSeed)) {
		t.Fatal("field response exposed whole entry or other secret")
	}
	if _, err := svc.RevealField(ctx, path, "nonexistent"); !errors.Is(err, ErrFieldNotFound) {
		t.Fatalf("unknown field=%v", err)
	}
	if _, err := svc.RevealField(context.Background(), path, FieldSecret); !errors.Is(err, ErrLocked) {
		t.Fatal("unscoped caller used another human's unlock")
	}
}

func TestRevealFieldRetainsPathFieldAndDEKAAD(t *testing.T) {
	dek := testDEK(t)
	defer vaultcrypto.Zero(dek)
	path := "entries/aad-field"
	entry, err := BuildEntry(EntryInput{Name: "synthetic", Account: "a@example.invalid", Secret: brokerSecretCanary, TOTP: brokerTOTPSeed}, dek, "aad-dek", path, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if value, err := entry.RevealField(dek, path, FieldSecret); err != nil || value != brokerSecretCanary {
		t.Fatalf("unmodified field failed: %v", err)
	}
	for _, altered := range []string{"path", "field", "key id"} {
		copy := *entry
		readPath := path
		switch altered {
		case "path":
			readPath += "-other"
		case "field":
			copy.Secret = entry.TOTP
		case "key id":
			copy.DEKID = "other-dek"
		}
		if value, err := copy.RevealField(dek, readPath, FieldSecret); err == nil || value != "" {
			t.Fatalf("single-field reveal accepted altered %s", altered)
		}
	}
}

func TestRevealFieldSupportsCustomAndDedicatedSecretSlots(t *testing.T) {
	_, svc, _, ctx, k, _ := newBrokerFixture(t)
	snapshot, ok := svc.Sessions.Get(k)
	if !ok {
		t.Fatal("missing fixture session")
	}
	defer snapshot.Release()
	dek, _ := snapshot.Active()
	for _, tc := range []struct {
		name  string
		input EntryInput
		field string
		value string
	}{
		{"custom", EntryInput{Kind: KindSecureNote, Name: "custom", Fields: []FieldInput{{Key: "custom-secret", Value: "synthetic-custom", Secret: true}, {Key: "public", Value: "public-metadata"}}}, "custom-secret", "synthetic-custom"},
		{"identity", EntryInput{Kind: KindIdentity, Name: "synthetic identity", PersonalID: "synthetic-personal-id"}, FieldPersonalID, "synthetic-personal-id"},
		{"api-key", EntryInput{Kind: KindAPIKey, Name: "synthetic api", Platform: "synthetic-platform", APIKey: "synthetic-api-key"}, FieldAPIKey, "synthetic-api-key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := "entries/" + tc.name
			entry, err := BuildEntry(tc.input, dek, snapshot.ActiveDEKID, path, time.Now(), "", nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
				t.Fatal(err)
			}
			field, err := svc.RevealField(ctx, path, tc.field)
			if err != nil || field.Value != tc.value {
				t.Fatalf("custom/dedicated slot failed: %v", err)
			}
			if _, err := svc.RevealField(ctx, path, "public"); !errors.Is(err, ErrFieldNotFound) {
				t.Fatal("plaintext metadata treated as a secret reveal slot")
			}
		})
	}
}

func TestRevealVersionedFieldDetectsSameTimestampEditsAndGeneration(t *testing.T) {
	_, svc, _, ctx, k, path := newBrokerFixture(t)
	entry, err := svc.Client.ReadEntry(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	version := EntryVersion(entry)
	generation := svc.Sessions.Generation(k)
	if value, err := svc.revealVersionedField(ctx, path, FieldSecret, version, generation); err != nil || value != brokerSecretCanary {
		t.Fatalf("matching entry/version failed: %v", err)
	}
	entry.Name += " changed"
	if EntryVersion(entry) == version {
		t.Fatal("version ignored same-timestamp metadata edit")
	}
	if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
		t.Fatal(err)
	}
	if value, err := svc.revealVersionedField(ctx, path, FieldSecret, version, generation); !errors.Is(err, ErrEntryChanged) || value != "" {
		t.Fatal("stale version revealed value")
	}
	svc.Sessions.Unlock(k, map[string]DEK{"fixture-dek": testDEK(t)}, "fixture-dek")
	if value, err := svc.revealVersionedField(ctx, path, FieldSecret, "", generation); !errors.Is(err, ErrLocked) || value != "" {
		t.Fatal("stale generation revealed value")
	}
}

func TestRevealFieldDiscardsLateResponseAfterLock(t *testing.T) {
	svc, paused := newPausedService(t)
	ctx := WithIdentity(context.Background(), Identity{PrincipalID: "human", SessionID: "ui"})
	k, err := svc.key(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dek := testDEK(t)
	defer vaultcrypto.Zero(dek)
	path := "entries/late-field"
	entry, err := BuildEntry(EntryInput{Name: "test", Account: "a@example.invalid", Secret: brokerSecretCanary}, dek, "dek", path, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
		t.Fatal(err)
	}
	svc.Sessions.Unlock(k, map[string]DEK{"dek": append(DEK(nil), dek...)}, "dek")
	entered, resume := paused.pause(t, http.MethodGet, path, true)
	done := make(chan error, 1)
	go func() {
		field, err := svc.RevealField(ctx, path, FieldSecret)
		if field != nil {
			done <- errors.New("late field returned plaintext")
			return
		}
		done <- err
	}()
	waitForRequest(t, entered)
	lockDuringRequest(t, svc, ctx)
	resume()
	if err := awaitServiceError(t, done); !errors.Is(err, ErrLocked) {
		t.Fatalf("late field=%v", err)
	}
}

func TestGenerateTOTPRFC6238Vectors(t *testing.T) {
	seeds := map[string]string{
		"SHA1":   "12345678901234567890",
		"SHA256": "12345678901234567890123456789012",
		"SHA512": "1234567890123456789012345678901234567890123456789012345678901234",
	}
	for _, vector := range []struct {
		at     int64
		sha1   string
		sha256 string
		sha512 string
	}{
		{59, "94287082", "46119246", "90693936"},
		{1111111109, "07081804", "68084774", "25091201"},
		{1111111111, "14050471", "67062674", "99943326"},
		{1234567890, "89005924", "91819424", "93441116"},
		{2000000000, "69279037", "90698825", "38618901"},
		{20000000000, "65353130", "77737706", "47863826"},
	} {
		for algorithm, want := range map[string]string{"SHA1": vector.sha1, "SHA256": vector.sha256, "SHA512": vector.sha512} {
			seed := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte(seeds[algorithm]))
			uri := "otpauth://totp/synthetic?secret=" + seed + "&algorithm=" + algorithm + "&digits=8"
			code, err := GenerateTOTP(uri, time.Unix(vector.at, 0))
			if err != nil || code.Code != want {
				t.Fatalf("RFC vector %s at %d: got=%v err=%v", algorithm, vector.at, code, err)
			}
			if !code.ExpiresAt.Equal(time.Unix((vector.at/30+1)*30, 0)) {
				t.Fatal("TOTP expiry did not bind the exact next period boundary")
			}
		}
	}
}

func TestGenerateTOTPLegacySeedsAndInvalidConfiguration(t *testing.T) {
	for _, seed := range []string{brokerTOTPSeed, strings.ToLower(brokerTOTPSeed), "  " + brokerTOTPSeed[:8] + " " + brokerTOTPSeed[8:] + "  ", brokerTOTPSeed + "======"} {
		code, err := GenerateTOTP(seed, time.Unix(59, 0))
		if err != nil || code.Code != "287082" {
			t.Fatalf("legacy base32 seed failed: %v", err)
		}
	}
	base := "otpauth://totp/synthetic?secret=" + brokerTOTPSeed
	for _, seed := range []string{
		"", "not_base32!", strings.Repeat("A", 4097), "otpauth://hotp/synthetic?secret=" + brokerTOTPSeed,
		"otpauth://user@totp/synthetic?secret=" + brokerTOTPSeed, "otpauth://totp/synthetic",
		base + "&period=0", base + "&period=14", base + "&period=121", base + "&period=not-a-number",
		base + "&digits=5", base + "&digits=7", base + "&digits=9", base + "&algorithm=MD5",
		"otpauth://totp/synthetic?secret=" + url.QueryEscape(strings.Repeat("A", 2000)),
	} {
		code, err := GenerateTOTP(seed, time.Unix(59, 0))
		if !errors.Is(err, ErrInvalidTOTP) || code != nil {
			t.Fatalf("invalid TOTP accepted: err=%v", err)
		}
		if strings.Contains(err.Error(), brokerTOTPSeed) {
			t.Fatal("invalid configuration error echoed TOTP seed")
		}
	}
	if _, err := GenerateTOTP(brokerTOTPSeed, time.Unix(-1, 0)); !errors.Is(err, ErrInvalidTOTP) {
		t.Fatal("negative counter accepted")
	}
}

func TestServiceTOTPReturnsCodeNotSeed(t *testing.T) {
	_, svc, _, ctx, _, path := newBrokerFixture(t)
	svc.now = func() time.Time { return time.Unix(59, 0) }
	code, err := svc.TOTP(ctx, path)
	if err != nil || code.Code != "287082" {
		t.Fatalf("service TOTP failed: %v", err)
	}
	body, err := json.Marshal(code)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte(brokerTOTPSeed)) || bytes.Contains(body, []byte(brokerSecretCanary)) {
		t.Fatal("TOTP response exposed source seed/password")
	}
}

func TestGeneratePasswordBoundsAlphabetAndUniqueness(t *testing.T) {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!@#$%&*+-=?"
	seen := map[string]bool{}
	for _, length := range []int{0, 16, 24, 64, 128} {
		for i := 0; i < 8; i++ {
			password, err := GeneratePassword(length)
			want := length
			if want == 0 {
				want = 24
			}
			if err != nil || len(password) != want {
				t.Fatalf("length %d: generated len=%d err=%v", length, len(password), err)
			}
			for _, c := range password {
				if !strings.ContainsRune(alphabet, c) {
					t.Fatal("generator emitted character outside configured alphabet")
				}
			}
			if seen[password] {
				t.Fatal("random password reused")
			}
			seen[password] = true
		}
	}
	for _, length := range []int{-1, 1, 15, 129, 1 << 30} {
		if password, err := GeneratePassword(length); err == nil || password != "" {
			t.Fatalf("invalid length %d accepted", length)
		}
	}
}
