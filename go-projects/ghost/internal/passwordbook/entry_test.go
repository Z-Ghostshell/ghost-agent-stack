package passwordbook

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

const (
	testSecret = "hunter2-the-real-one"
	testPath   = "entries/gmail-abcd1234"
)

func testDEK(t *testing.T) DEK {
	t.Helper()
	k, err := vaultcrypto.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return DEK(k)
}

func TestBuildEntry_sealsOnlySecretFields(t *testing.T) {
	dek := testDEK(t)
	in := EntryInput{
		Name: "Gmail", Account: "me@gmail.com", URL: "https://mail.google.com",
		Notes: "personal", Tags: []string{"email"},
		Secret: testSecret, TOTP: "JBSWY3DPEHPK3PXP",
	}
	e, err := BuildEntry(in, dek, "dek-1", testPath, time.Now(), "", nil)
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
	}

	// Metadata stays plaintext so the book remains listable and searchable.
	if e.Name != "Gmail" || e.Account != "me@gmail.com" {
		t.Fatalf("metadata was altered: %+v", e)
	}

	// Secrets must not survive anywhere in the serialized document.
	blob, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{testSecret, "JBSWY3DPEHPK3PXP"} {
		if strings.Contains(string(blob), forbidden) {
			t.Errorf("serialized entry leaked %q: %s", forbidden, blob)
		}
	}

	secret, totp, err := e.Reveal(dek, testPath)
	if err != nil {
		t.Fatalf("Reveal: %v", err)
	}
	if secret != testSecret || totp != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("Reveal = %q / %q", secret, totp)
	}
}

func TestBuildEntry_optionalFields(t *testing.T) {
	dek := testDEK(t)
	// Only account and password are required; everything else is optional.
	e, err := BuildEntry(EntryInput{Account: "bare@example.com", Secret: testSecret}, dek, "dek-1", testPath, time.Now(), "", nil)
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
	}
	if e.TOTP != nil {
		t.Error("absent TOTP should stay nil, not seal an empty string")
	}
	if e.Summarize(testPath).HasTOTP {
		t.Error("HasTOTP should be false")
	}
	secret, totp, err := e.Reveal(dek, testPath)
	if err != nil {
		t.Fatal(err)
	}
	if secret != testSecret || totp != "" {
		t.Fatalf("Reveal = %q / %q", secret, totp)
	}
}

func TestEntryInput_Validate(t *testing.T) {
	if err := (&EntryInput{Secret: testSecret}).Validate(); !errors.Is(err, ErrAccountRequired) {
		t.Errorf("missing account: err = %v", err)
	}
	if err := (&EntryInput{Account: "  "}).Validate(); !errors.Is(err, ErrAccountRequired) {
		t.Errorf("blank account: err = %v", err)
	}
	if err := (&EntryInput{Account: "a@b.c"}).Validate(); !errors.Is(err, ErrSecretRequired) {
		t.Errorf("missing secret: err = %v", err)
	}
	if err := (&EntryInput{Account: "a@b.c", Secret: "x"}).Validate(); err != nil {
		t.Errorf("valid input rejected: %v", err)
	}
}

// A sealed field must not be relocatable. Without AAD binding, anyone able to
// write the collection could move a known password onto a different account, or
// slide a TOTP seed into the password slot, and it would decrypt cleanly.
func TestEntry_Reveal_rejectsRelocatedCiphertext(t *testing.T) {
	dek := testDEK(t)
	e, err := BuildEntry(EntryInput{Account: "me@gmail.com", Secret: testSecret}, dek, "dek-1", testPath, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := e.Reveal(dek, "entries/github-99999999"); err == nil {
		t.Error("ciphertext decrypted at a different path")
	}

	moved := *e
	moved.DEKID = "dek-2"
	if _, _, err := moved.Reveal(dek, testPath); err == nil {
		t.Error("ciphertext decrypted under a different dek id")
	}

	swapped := *e
	swapped.TOTP = e.Secret
	swapped.Secret = nil
	if _, _, err := swapped.Reveal(dek, testPath); err == nil {
		t.Error("secret ciphertext decrypted in the totp slot")
	}

	if _, _, err := e.Reveal(testDEK(t), testPath); err == nil {
		t.Error("ciphertext decrypted under the wrong key")
	}
}

// Resealing under a new key must preserve both the secrets and the metadata:
// this is the per-entry step of a data-key rotation.
func TestEntry_Reseal(t *testing.T) {
	oldDEK, newDEK := testDEK(t), testDEK(t)
	in := EntryInput{
		Name: "Gmail", Account: "me@gmail.com", URL: "https://mail.google.com",
		Notes: "personal", Tags: []string{"email"}, Secret: testSecret, TOTP: "SEED",
	}
	orig, err := BuildEntry(in, oldDEK, "dek-1", testPath, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}

	resealed, err := orig.Reseal(oldDEK, newDEK, "dek-2", testPath, time.Now())
	if err != nil {
		t.Fatalf("Reseal: %v", err)
	}
	if resealed.DEKID != "dek-2" {
		t.Fatalf("DEKID = %q, want dek-2", resealed.DEKID)
	}
	if resealed.CreatedAt != orig.CreatedAt {
		t.Error("Reseal must preserve created_at")
	}
	if resealed.Name != orig.Name || resealed.Account != orig.Account ||
		resealed.URL != orig.URL || resealed.Notes != orig.Notes {
		t.Error("Reseal altered plaintext metadata")
	}

	secret, totp, err := resealed.Reveal(newDEK, testPath)
	if err != nil {
		t.Fatalf("Reveal after reseal: %v", err)
	}
	if secret != testSecret || totp != "SEED" {
		t.Fatalf("after reseal = %q / %q", secret, totp)
	}
	// The old key must no longer open it.
	if _, _, err := resealed.Reveal(oldDEK, testPath); err == nil {
		t.Error("old key still opens the resealed entry")
	}
}

func TestParseEntry(t *testing.T) {
	dek := testDEK(t)
	e, err := BuildEntry(EntryInput{Account: "me@gmail.com", Secret: testSecret}, dek, "dek-1", testPath, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseEntry(blob)
	if err != nil {
		t.Fatalf("ParseEntry: %v", err)
	}
	secret, _, err := parsed.Reveal(dek, testPath)
	if err != nil || secret != testSecret {
		t.Fatalf("round trip through storage failed: %q %v", secret, err)
	}

	for name, bad := range map[string]string{
		"garbage":     "not json",
		"no version":  `{"account":"a","dek_id":"dek-1"}`,
		"no dek id":   `{"v":1,"account":"a"}`,
		"bad version": `{"v":99,"account":"a","dek_id":"dek-1"}`,
	} {
		if _, err := ParseEntry([]byte(bad)); !errors.Is(err, ErrCorruptEntry) {
			t.Errorf("%s: err = %v, want ErrCorruptEntry", name, err)
		}
	}
}

func TestSummarize_carriesNoSecret(t *testing.T) {
	dek := testDEK(t)
	e, err := BuildEntry(EntryInput{
		Name: "Gmail", Account: "me@gmail.com", Secret: testSecret, TOTP: "SEED",
	}, dek, "dek-1", testPath, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := json.Marshal(e.Summarize(testPath))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{testSecret, "SEED", e.Secret.CT, "dek-1"} {
		if strings.Contains(string(blob), forbidden) {
			t.Errorf("summary leaked %q: %s", forbidden, blob)
		}
	}
	if !strings.Contains(string(blob), "me@gmail.com") {
		t.Error("summary should carry the account so a locked book is still listable")
	}
}

func TestEntryPath(t *testing.T) {
	p := EntryPath("Gmail (personal)", "me@gmail.com")
	if !strings.HasPrefix(p, vaultcrypto.EntryPrefix) {
		t.Fatalf("path %q lacks the entry prefix", p)
	}
	// No extension: GhostVault resolves format from the extension before the MIME
	// type, so a dotted leaf would be misclassified.
	if leaf := p[strings.LastIndex(p, "/")+1:]; strings.Contains(leaf, ".") {
		t.Errorf("entry leaf %q must not contain a dot", leaf)
	}
	// Two entries for the same service are legitimate and must not collide.
	first := EntryPath("Gmail", "me@gmail.com")
	second := EntryPath("Gmail", "me@gmail.com")
	if first == second {
		t.Error("paths collide; a second Gmail entry would overwrite the first")
	}
	// Falls back to the account, then to a constant, when the name is unusable.
	if p := EntryPath("", "me@gmail.com"); !strings.Contains(p, "me-gmail-com") {
		t.Errorf("expected account-derived slug, got %q", p)
	}
	if p := EntryPath("!!!", "***"); !strings.HasPrefix(p, vaultcrypto.EntryPrefix+"entry-") {
		t.Errorf("expected fallback slug, got %q", p)
	}
	if p := EntryPath(strings.Repeat("a", 200), ""); len(p) > len(vaultcrypto.EntryPrefix)+48+9 {
		t.Errorf("slug not truncated: %q", p)
	}
}

func TestValidateEntryPath(t *testing.T) {
	if err := ValidateEntryPath(testPath); err != nil {
		t.Errorf("valid path rejected: %v", err)
	}
	// The keyring must be unreachable through the entry API, or a caller could
	// overwrite the data keys and destroy the book.
	for _, bad := range []string{
		vaultcrypto.KeyringPath,
		vaultcrypto.RecoveryPath,
		"entries/../" + vaultcrypto.KeyringPath,
		"notes/elsewhere",
		vaultcrypto.EntryPrefix,
		vaultcrypto.EntryPrefix + "sub/",
		"",
	} {
		if err := ValidateEntryPath(bad); err == nil {
			t.Errorf("ValidateEntryPath(%q) = nil, want error", bad)
		}
	}
}

func TestBuildEntry_card(t *testing.T) {
	dek := testDEK(t)
	in := EntryInput{
		Kind: KindCard, Name: "Travel", Cardholder: "Jane Doe", Brand: "visa",
		ExpMonth: "08", ExpYear: "2028", Number: "4111 1111 1111 4242", CVV: "123",
	}
	e, err := BuildEntry(in, dek, "dek-1", "entries/travel-abcd1234", time.Now(), "", nil)
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
	}
	if e.Kind != KindCard || e.Last4 != "4242" || e.Cardholder != "Jane Doe" {
		t.Fatalf("card metadata: %+v", e)
	}
	blob, _ := json.Marshal(e)
	for _, forbidden := range []string{"4111", "4242", "123"} {
		// last4 is intentionally plaintext; PAN and CVV must not appear as plaintext digits in sealed form.
		if forbidden == "4242" {
			continue
		}
		if strings.Contains(string(blob), forbidden) {
			t.Errorf("serialized card leaked %q: %s", forbidden, blob)
		}
	}
	if !strings.Contains(string(blob), `"last4":"4242"`) {
		t.Error("last4 should be plaintext for locked display")
	}
	plain, err := e.RevealAll(dek, "entries/travel-abcd1234")
	if err != nil {
		t.Fatal(err)
	}
	if plain[FieldNumber] != "4111 1111 1111 4242" || plain[FieldCVV] != "123" {
		t.Fatalf("RevealAll = %#v", plain)
	}
	sum := e.Summarize("entries/travel-abcd1234")
	if sum.Last4 != "4242" || !sum.HasCVV {
		t.Fatalf("summary = %+v", sum)
	}
}

func TestBuildEntry_sshKey(t *testing.T) {
	dek := testDEK(t)
	priv := "-----BEGIN OPENSSH PRIVATE KEY-----\nb64stuff\n-----END OPENSSH PRIVATE KEY-----"
	in := EntryInput{
		Kind: KindSSHKey, Name: "GitHub", KeyType: "ed25519",
		Fingerprint: "SHA256:abcdef", PublicKey: "ssh-ed25519 AAAA github",
		PrivateKey: priv, Passphrase: "keypass",
	}
	path := "entries/github-abcd1234"
	e, err := BuildEntry(in, dek, "dek-1", path, time.Now(), "", nil)
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
	}
	blob, _ := json.Marshal(e)
	if strings.Contains(string(blob), "b64stuff") || strings.Contains(string(blob), "keypass") {
		t.Errorf("serialized ssh entry leaked secret: %s", blob)
	}
	if !strings.Contains(string(blob), "ssh-ed25519 AAAA github") {
		t.Error("public key should stay plaintext")
	}
	plain, err := e.RevealAll(dek, path)
	if err != nil {
		t.Fatal(err)
	}
	if plain[FieldPrivateKey] != priv || plain[FieldPassphrase] != "keypass" {
		t.Fatalf("RevealAll = %#v", plain)
	}
	if e.KeyFormat != KeyFormatOpenSSH {
		t.Fatalf("key format = %q, want openssh", e.KeyFormat)
	}
}

func TestBuildEntry_pemKeyPair(t *testing.T) {
	dek := testDEK(t)
	priv := "-----BEGIN RSA PRIVATE KEY-----\nMIIB\n-----END RSA PRIVATE KEY-----"
	cert := "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----"
	in := EntryInput{
		Kind: KindSSHKey, Name: "api.example.com",
		PrivateFilename: "server.key", PublicFilename: "server.crt",
		PrivateKey: priv, PublicKey: cert,
	}
	path := "entries/api-example-abcd1234"
	e, err := BuildEntry(in, dek, "dek-1", path, time.Now(), "", nil)
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
	}
	if e.KeyFormat != KeyFormatPEM || e.KeyType != "rsa" {
		t.Fatalf("format=%q type=%q", e.KeyFormat, e.KeyType)
	}
	if e.PrivateFilename != "server.key" || e.PublicFilename != "server.crt" || e.PublicKey != cert {
		t.Fatalf("pair metadata = %+v", e)
	}
	blob, _ := json.Marshal(e)
	if strings.Contains(string(blob), "MIIB") && strings.Contains(string(blob), "PRIVATE") {
		t.Fatalf("serialized PEM leaked the private key: %s", blob)
	}
	plain, err := e.RevealAll(dek, path)
	if err != nil {
		t.Fatal(err)
	}
	if plain[FieldPrivateKey] != priv {
		t.Fatalf("private key = %q", plain[FieldPrivateKey])
	}

	updated, err := BuildEntry(EntryInput{Kind: KindSSHKey, Name: "renamed", PublicKey: cert}, dek, "dek-1", path, time.Now(), e.CreatedAt, e)
	if err != nil {
		t.Fatal(err)
	}
	if updated.KeyFormat != KeyFormatPEM || updated.PrivateFilename != "server.key" || updated.PublicFilename != "server.crt" {
		t.Fatalf("update dropped key metadata: %+v", updated)
	}
	again, err := updated.RevealAll(dek, path)
	if err != nil || again[FieldPrivateKey] != priv {
		t.Fatalf("update lost the private key: %v %#v", err, again)
	}

	resealed, err := e.Reseal(dek, testDEK(t), "dek-2", path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if resealed.KeyFormat != KeyFormatPEM || resealed.PrivateFilename != "server.key" {
		t.Fatalf("reseal dropped key metadata: %+v", resealed)
	}
}

func TestValidate_keyFile(t *testing.T) {
	if err := (&EntryInput{Kind: KindSSHKey, PrivateKey: "k", KeyFormat: "dsa"}).Validate(); !errors.Is(err, ErrUnknownKeyFormat) {
		t.Fatalf("unknown format: %v", err)
	}
	raw := bytes.Repeat([]byte{1}, maxKeyMaterialBytes+1)
	tooBig := EntryInput{
		Kind: KindSSHKey, PrivateFilename: "bundle.p12", PrivateEncoding: KeyEncodingBase64,
		PrivateKey: base64.StdEncoding.EncodeToString(raw),
	}
	if err := tooBig.Validate(); !errors.Is(err, ErrKeyMaterialTooLarge) {
		t.Fatalf("oversize pkcs12: %v", err)
	}
	if err := (&EntryInput{Kind: KindSSHKey, PrivateKey: "@@@", PrivateEncoding: KeyEncodingBase64}).Validate(); !errors.Is(err, ErrInvalidKeyMaterial) {
		t.Fatalf("bad base64: %v", err)
	}
}

func TestBuildEntry_secureNote(t *testing.T) {
	dek := testDEK(t)
	in := EntryInput{
		Kind: KindSecureNote, Name: "Wifi",
		Fields: []FieldInput{
			{Key: "SSID", Value: "HomeNet", Secret: false},
			{Key: "Password", Value: "hunter2-wifi", Secret: true},
			{Key: "VLAN", Value: "10", Secret: false},
		},
	}
	path := "entries/wifi-abcd1234"
	e, err := BuildEntry(in, dek, "dek-1", path, time.Now(), "", nil)
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
	}
	blob, _ := json.Marshal(e)
	if strings.Contains(string(blob), "hunter2-wifi") {
		t.Errorf("secure note leaked secret value: %s", blob)
	}
	if !strings.Contains(string(blob), "HomeNet") {
		t.Error("non-secret field should be plaintext")
	}
	plain, err := e.RevealAll(dek, path)
	if err != nil {
		t.Fatal(err)
	}
	if plain["Password"] != "hunter2-wifi" {
		t.Fatalf("RevealAll = %#v", plain)
	}
	sum := e.Summarize(path)
	if len(sum.Fields) != 3 {
		t.Fatalf("fields = %+v", sum.Fields)
	}
	for _, f := range sum.Fields {
		if f.Secret && f.Value != "" {
			t.Errorf("summary carried secret value for %q", f.Key)
		}
	}
}

func TestBuildEntry_updateKeepsSecrets(t *testing.T) {
	dek := testDEK(t)
	path := "entries/card-abcd1234"
	orig, err := BuildEntry(EntryInput{
		Kind: KindCard, Name: "Amex", Number: "3782 822463 10005", CVV: "1234",
	}, dek, "dek-1", path, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := BuildEntry(EntryInput{
		Kind: KindCard, Name: "Amex Gold", Brand: "amex",
		// Number and CVV omitted — must keep prior sealed values.
	}, dek, "dek-1", path, time.Now(), orig.CreatedAt, orig)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "Amex Gold" || updated.Brand != "amex" || updated.Last4 != "0005" {
		t.Fatalf("updated metadata: %+v", updated)
	}
	plain, err := updated.RevealAll(dek, path)
	if err != nil {
		t.Fatal(err)
	}
	if plain[FieldNumber] != "3782 822463 10005" || plain[FieldCVV] != "1234" {
		t.Fatalf("secrets not preserved: %#v", plain)
	}
}

func TestEntryInput_ValidateKinds(t *testing.T) {
	if err := (&EntryInput{Kind: KindCard}).Validate(); !errors.Is(err, ErrCardNumberRequired) {
		t.Errorf("card: %v", err)
	}
	if err := (&EntryInput{Kind: KindSSHKey}).Validate(); !errors.Is(err, ErrPrivateKeyRequired) {
		t.Errorf("ssh: %v", err)
	}
	if err := (&EntryInput{Kind: KindSecureNote, Name: "x"}).Validate(); !errors.Is(err, ErrSecureNoteEmpty) {
		t.Errorf("note empty: %v", err)
	}
	if err := (&EntryInput{Kind: "vault"}).Validate(); !errors.Is(err, ErrUnknownKind) {
		t.Errorf("unknown: %v", err)
	}
	if err := (&EntryInput{Kind: KindCard, Number: "4111"}).ValidateUpdate(); err != nil {
		t.Errorf("card update without number should be ok: %v", err)
	}
}

func TestEntry_Reseal_card(t *testing.T) {
	oldDEK, newDEK := testDEK(t), testDEK(t)
	path := "entries/card-abcd1234"
	orig, err := BuildEntry(EntryInput{
		Kind: KindCard, Name: "Visa", Number: "4111111111111111", CVV: "999",
	}, oldDEK, "dek-1", path, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resealed, err := orig.Reseal(oldDEK, newDEK, "dek-2", path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	plain, err := resealed.RevealAll(newDEK, path)
	if err != nil {
		t.Fatal(err)
	}
	if plain[FieldNumber] != "4111111111111111" || plain[FieldCVV] != "999" {
		t.Fatalf("after reseal = %#v", plain)
	}
}

// TestBuildEntry_cardCustomFields covers the main point of custom fields on a
// non-note kind: a user-named secret ("PIN-6-digit") must seal alongside the
// card's built-in slots without disturbing them, and must not leak plaintext.
func TestBuildEntry_cardCustomFields(t *testing.T) {
	dek := testDEK(t)
	path := "entries/chase-abcd1234"
	in := EntryInput{
		Kind: KindCard, Name: "Chase", Number: "4111111111114242", CVV: "123",
		Fields: []FieldInput{
			{Key: "PIN-6-digit", Value: "654321", Secret: true},
			{Key: "PIN-5-digit", Value: "54321", Secret: true},
			{Key: "Branch", Value: "Downtown"},
		},
	}
	e, err := BuildEntry(in, dek, "dek-1", path, time.Now(), "", nil)
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
	}

	blob, _ := json.Marshal(e)
	for _, forbidden := range []string{"654321", "54321"} {
		if strings.Contains(string(blob), forbidden) {
			t.Errorf("serialized card leaked custom secret %q: %s", forbidden, blob)
		}
	}
	if !strings.Contains(string(blob), "Downtown") {
		t.Error("non-secret custom value should stay plaintext")
	}

	plain, err := e.RevealAll(dek, path)
	if err != nil {
		t.Fatal(err)
	}
	// Built-in slots must survive alongside the custom ones.
	if plain[FieldNumber] != "4111111111114242" || plain[FieldCVV] != "123" {
		t.Fatalf("built-in slots clobbered: %#v", plain)
	}
	if plain["PIN-6-digit"] != "654321" || plain["PIN-5-digit"] != "54321" {
		t.Fatalf("custom secrets = %#v", plain)
	}

	// Summarize must echo Fields for a card, or the UI cannot render the rows
	// while the book is locked.
	sum := e.Summarize(path)
	if len(sum.Fields) != 3 {
		t.Fatalf("summary fields = %+v", sum.Fields)
	}
	for _, f := range sum.Fields {
		if f.Secret && f.Value != "" {
			t.Errorf("summary leaked secret value for %q", f.Key)
		}
	}
}

func TestEntryInput_rejectsReservedFieldKeys(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   EntryInput
		bad  bool
	}{
		{"card cvv", EntryInput{Kind: KindCard, Number: "4111", Fields: []FieldInput{{Key: "cvv", Value: "x", Secret: true}}}, true},
		{"card CVV uppercase", EntryInput{Kind: KindCard, Number: "4111", Fields: []FieldInput{{Key: "CVV", Value: "x", Secret: true}}}, true},
		{"card number", EntryInput{Kind: KindCard, Number: "4111", Fields: []FieldInput{{Key: "number", Value: "x", Secret: true}}}, true},
		{"password totp", EntryInput{Kind: KindPassword, Account: "a", Secret: "s", Fields: []FieldInput{{Key: "totp", Value: "x", Secret: true}}}, true},
		{"ssh private_key", EntryInput{Kind: KindSSHKey, PrivateKey: "k", Fields: []FieldInput{{Key: "private_key", Value: "x", Secret: true}}}, true},
		// "cvv" is only reserved on the kind that owns the slot.
		{"note may use cvv", EntryInput{Kind: KindSecureNote, Name: "n", Fields: []FieldInput{{Key: "cvv", Value: "x", Secret: true}}}, false},
		{"card pin-6-digit ok", EntryInput{Kind: KindCard, Number: "4111", Fields: []FieldInput{{Key: "PIN-6-digit", Value: "x", Secret: true}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.in.Validate()
			if tc.bad {
				if !errors.Is(err, ErrReservedFieldKey) {
					t.Fatalf("want ErrReservedFieldKey, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestEntryInput_validatesFieldKeysOnEveryKind(t *testing.T) {
	empty := EntryInput{Kind: KindCard, Number: "4111", Fields: []FieldInput{{Key: "  ", Value: "x"}}}
	if err := empty.Validate(); !errors.Is(err, ErrEmptyFieldKey) {
		t.Errorf("empty key on card: %v", err)
	}
	dup := EntryInput{Kind: KindCard, Number: "4111", Fields: []FieldInput{{Key: "a", Value: "1"}, {Key: "a", Value: "2"}}}
	if err := dup.Validate(); !errors.Is(err, ErrDuplicateFieldKey) {
		t.Errorf("duplicate key on card: %v", err)
	}
	caseDuplicate := EntryInput{Kind: KindIdentity, Name: "Jane", Fields: []FieldInput{{Key: "Passport", Value: "1"}, {Key: "passport", Value: "2"}}}
	if err := caseDuplicate.Validate(); !errors.Is(err, ErrDuplicateFieldKey) {
		t.Errorf("case-insensitive duplicate key on identity: %v", err)
	}
	// A card with no custom fields stays valid — only secure notes require them.
	if err := (&EntryInput{Kind: KindCard, Number: "4111"}).Validate(); err != nil {
		t.Errorf("card without fields should be valid: %v", err)
	}
}

func TestEntryInput_fieldKeyLengthCountsUnicodeCodePoints(t *testing.T) {
	validKeys := []string{
		strings.Repeat("a", MaxCustomFieldKeyLength),
		"  " + strings.Repeat("🔑", MaxCustomFieldKeyLength) + "  ",
	}
	for _, key := range validKeys {
		in := EntryInput{Kind: KindCard, Number: "4111", Fields: []FieldInput{{Key: key, Value: "x"}}}
		if err := in.Validate(); err != nil {
			t.Errorf("valid key with %d runes rejected: %v", len([]rune(strings.TrimSpace(key))), err)
		}
	}

	tooLongKeys := []string{
		strings.Repeat("a", MaxCustomFieldKeyLength+1),
		strings.Repeat("🔑", MaxCustomFieldKeyLength+1),
	}
	for _, key := range tooLongKeys {
		for _, validate := range []struct {
			name string
			fn   func(*EntryInput) error
		}{
			{"create", (*EntryInput).Validate},
			{"update", (*EntryInput).ValidateUpdate},
		} {
			t.Run(validate.name, func(t *testing.T) {
				in := EntryInput{Kind: KindCard, Number: "4111", Fields: []FieldInput{{Key: key, Value: "x"}}}
				if err := validate.fn(&in); !errors.Is(err, ErrFieldKeyTooLong) {
					t.Fatalf("key with %d runes: got %v, want ErrFieldKeyTooLong", len([]rune(key)), err)
				}
			})
		}
	}
}

// TestEntry_Reseal_customFields is the regression that matters most: rotation
// rebuilds the input from the stored entry, and scoping that rebuild to secure
// notes would silently destroy a card's custom secrets.
func TestEntry_Reseal_customFields(t *testing.T) {
	oldDEK, newDEK := testDEK(t), testDEK(t)
	path := "entries/chase-abcd1234"
	orig, err := BuildEntry(EntryInput{
		Kind: KindCard, Name: "Chase", Number: "4111111111111111", CVV: "999",
		Fields: []FieldInput{
			{Key: "PIN-6-digit", Value: "654321", Secret: true},
			{Key: "Branch", Value: "Downtown"},
		},
	}, oldDEK, "dek-1", path, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resealed, err := orig.Reseal(oldDEK, newDEK, "dek-2", path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	plain, err := resealed.RevealAll(newDEK, path)
	if err != nil {
		t.Fatal(err)
	}
	if plain[FieldNumber] != "4111111111111111" || plain[FieldCVV] != "999" {
		t.Fatalf("built-in slots after reseal = %#v", plain)
	}
	if plain["PIN-6-digit"] != "654321" {
		t.Fatalf("custom secret lost on reseal: %#v", plain)
	}
	if len(resealed.Fields) != 2 {
		t.Fatalf("fields after reseal = %+v", resealed.Fields)
	}
}

// TestBuildEntry_updateKeepsCustomSecrets covers the blank-keeps-value path for
// custom fields on a non-note kind: a metadata-only edit must not wipe them.
func TestBuildEntry_apiKeyLifecycle(t *testing.T) {
	oldDEK, newDEK := testDEK(t), testDEK(t)
	path := "entries/openai-abcd1234"
	orig, err := BuildEntry(EntryInput{
		Kind: KindAPIKey, Name: "Production", Platform: "  OpenAI  ",
		AccountIdentifier: "  billing@example.com  ", WorkspaceIdentifier: "  workspace-7  ",
		APIKey: "sk-secret-value",
	}, oldDEK, "dek-1", path, time.Now(), "", nil)
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
	}
	if orig.Platform != "OpenAI" || orig.AccountIdentifier != "billing@example.com" || orig.WorkspaceIdentifier != "workspace-7" {
		t.Fatalf("metadata was not trimmed: %+v", orig)
	}
	blob, _ := json.Marshal(orig)
	if strings.Contains(string(blob), "sk-secret-value") {
		t.Fatalf("serialized API key entry leaked plaintext: %s", blob)
	}
	plain, err := orig.RevealAll(oldDEK, path)
	if err != nil || plain[FieldAPIKey] != "sk-secret-value" {
		t.Fatalf("RevealAll = %#v, %v", plain, err)
	}

	updated, err := BuildEntry(EntryInput{
		Kind: KindAPIKey, Name: "Production renamed", Platform: "OpenAI",
		AccountIdentifier: "new-account", WorkspaceIdentifier: "workspace-8",
		// APIKey intentionally blank: metadata-only updates preserve it.
	}, oldDEK, "dek-1", path, time.Now(), orig.CreatedAt, orig)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	plain, err = updated.RevealAll(oldDEK, path)
	if err != nil || plain[FieldAPIKey] != "sk-secret-value" {
		t.Fatalf("blank update lost API key: %#v, %v", plain, err)
	}

	resealed, err := updated.Reseal(oldDEK, newDEK, "dek-2", path, time.Now())
	if err != nil {
		t.Fatalf("Reseal: %v", err)
	}
	plain, err = resealed.RevealAll(newDEK, path)
	if err != nil || plain[FieldAPIKey] != "sk-secret-value" {
		t.Fatalf("reseal lost API key: %#v, %v", plain, err)
	}
	sum := resealed.Summarize(path)
	if sum.Platform != "OpenAI" || sum.AccountIdentifier != "new-account" || sum.WorkspaceIdentifier != "workspace-8" {
		t.Fatalf("summary lost metadata: %+v", sum)
	}
	summaryJSON, _ := json.Marshal(sum)
	if strings.Contains(string(summaryJSON), "sk-secret-value") || strings.Contains(string(summaryJSON), "dek-2") {
		t.Fatalf("summary leaked secret material: %s", summaryJSON)
	}
}

func TestBuildEntry_identityLifecycle(t *testing.T) {
	oldDEK, newDEK := testDEK(t), testDEK(t)
	path := "entries/jane-doe-abcd1234"
	orig, err := BuildEntry(EntryInput{
		Kind: KindIdentity, Name: "  Jane Doe  ", Notes: "primary identity",
		PersonalID: "P-1234567", SocialSecurityNumber: "123-45-6789",
		Fields: []FieldInput{{Key: "Passport", Value: "X12345678", Secret: true}, {Key: "Issuing country", Value: "US"}},
	}, oldDEK, "dek-1", path, time.Now(), "", nil)
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
	}
	if orig.Name != "Jane Doe" {
		t.Fatalf("name was not trimmed: %q", orig.Name)
	}
	blob, _ := json.Marshal(orig)
	for _, forbidden := range []string{"P-1234567", "123-45-6789", "X12345678"} {
		if strings.Contains(string(blob), forbidden) {
			t.Fatalf("serialized identity entry leaked %q: %s", forbidden, blob)
		}
	}
	plain, err := orig.RevealAll(oldDEK, path)
	if err != nil {
		t.Fatalf("RevealAll: %v", err)
	}
	if plain[FieldPersonalID] != "P-1234567" || plain[FieldSocialSecurityNumber] != "123-45-6789" || plain["Passport"] != "X12345678" {
		t.Fatalf("RevealAll = %#v", plain)
	}

	updated, err := BuildEntry(EntryInput{
		Kind: KindIdentity, Name: "Jane Q. Doe", Notes: "updated",
		Fields: []FieldInput{{Key: "Passport", Secret: true}, {Key: "Issuing country", Value: "US"}},
		// Dedicated identifiers intentionally blank: metadata-only updates preserve them.
	}, oldDEK, "dek-1", path, time.Now(), orig.CreatedAt, orig)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	plain, err = updated.RevealAll(oldDEK, path)
	if err != nil || plain[FieldPersonalID] != "P-1234567" || plain[FieldSocialSecurityNumber] != "123-45-6789" || plain["Passport"] != "X12345678" {
		t.Fatalf("blank update lost identity secrets: %#v, %v", plain, err)
	}

	resealed, err := updated.Reseal(oldDEK, newDEK, "dek-2", path, time.Now())
	if err != nil {
		t.Fatalf("Reseal: %v", err)
	}
	plain, err = resealed.RevealAll(newDEK, path)
	if err != nil || plain[FieldPersonalID] != "P-1234567" || plain[FieldSocialSecurityNumber] != "123-45-6789" || plain["Passport"] != "X12345678" {
		t.Fatalf("reseal lost identity secrets: %#v, %v", plain, err)
	}
	sum := resealed.Summarize(path)
	if len(sum.Fields) != 2 || sum.Fields[0].Value != "" || sum.Fields[1].Value != "US" {
		t.Fatalf("identity summary fields = %+v", sum.Fields)
	}
	summaryJSON, _ := json.Marshal(sum)
	for _, forbidden := range []string{"P-1234567", "123-45-6789", "X12345678", "dek-2"} {
		if strings.Contains(string(summaryJSON), forbidden) {
			t.Fatalf("identity summary leaked %q: %s", forbidden, summaryJSON)
		}
	}
	// Field identifiers are intentionally public metadata for explicit scoped
	// reveal; their values must never be included in the summary.
	if got := strings.Join(sum.SecretFields, ","); got != "Passport,"+FieldPersonalID+","+FieldSocialSecurityNumber {
		t.Fatalf("identity secret field identifiers = %q", got)
	}
}

func TestEntryInput_validateIdentity(t *testing.T) {
	for name, tc := range map[string]struct {
		in   EntryInput
		want error
	}{
		"missing name": {EntryInput{Kind: KindIdentity, PersonalID: "id"}, ErrIdentityName},
		"blank name":   {EntryInput{Kind: KindIdentity, Name: "  "}, ErrIdentityName},
		"name only":    {EntryInput{Kind: KindIdentity, Name: "Jane Doe"}, nil},
		"both ids":     {EntryInput{Kind: KindIdentity, Name: "Jane Doe", PersonalID: "id", SocialSecurityNumber: "ssn"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.in.Validate()
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("Validate() = %v, want %v", err, tc.want)
			}
		})
	}
	for _, key := range []string{"PERSONAL_ID", "social_security_number"} {
		in := EntryInput{Kind: KindIdentity, Name: "Jane Doe", Fields: []FieldInput{{Key: key, Value: "other", Secret: true}}}
		if err := in.Validate(); !errors.Is(err, ErrReservedFieldKey) {
			t.Fatalf("reserved identity field %q accepted: %v", key, err)
		}
	}
}

func TestEntryPathFor_identity(t *testing.T) {
	path := EntryPathFor(EntryInput{Kind: KindIdentity, Name: "Jane Doe"})
	if !strings.HasPrefix(path, vaultcrypto.EntryPrefix+"jane-doe-") {
		t.Fatalf("path = %q, want name-derived random path", path)
	}
}

func TestEntryInput_validateAPIKey(t *testing.T) {
	for name, tc := range map[string]struct {
		in   EntryInput
		want error
	}{
		"missing platform": {EntryInput{Kind: KindAPIKey, APIKey: "key"}, ErrPlatformRequired},
		"blank platform":   {EntryInput{Kind: KindAPIKey, Platform: "  ", APIKey: "key"}, ErrPlatformRequired},
		"missing key":      {EntryInput{Kind: KindAPIKey, Platform: "GitHub"}, ErrAPIKeyRequired},
		"valid":            {EntryInput{Kind: KindAPIKey, Platform: "GitHub", APIKey: "key"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.in.Validate()
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("Validate() = %v, want %v", err, tc.want)
			}
		})
	}
	if err := (&EntryInput{Kind: KindAPIKey, Platform: "GitHub"}).ValidateUpdate(); err != nil {
		t.Fatalf("blank key update rejected: %v", err)
	}
	if err := (&EntryInput{Kind: KindAPIKey, Platform: "GitHub", APIKey: "key", Fields: []FieldInput{{Key: "API_KEY", Value: "other", Secret: true}}}).Validate(); !errors.Is(err, ErrReservedFieldKey) {
		t.Fatalf("reserved api_key custom field accepted: %v", err)
	}
}

func TestEntryPathFor_apiKey(t *testing.T) {
	path := EntryPathFor(EntryInput{Kind: KindAPIKey, Platform: "GitHub"})
	if !strings.HasPrefix(path, vaultcrypto.EntryPrefix+"github-") {
		t.Fatalf("path = %q, want platform-derived random path", path)
	}
	if path == EntryPathFor(EntryInput{Kind: KindAPIKey, Platform: "GitHub"}) {
		t.Fatal("API key paths must have randomized suffixes")
	}
	fallback := EntryPathFor(EntryInput{Kind: KindAPIKey})
	if !strings.HasPrefix(fallback, vaultcrypto.EntryPrefix+"api-key-") {
		t.Fatalf("fallback path = %q", fallback)
	}
}

func TestBuildEntry_updateKeepsCustomSecrets(t *testing.T) {
	dek := testDEK(t)
	path := "entries/chase-abcd1234"
	orig, err := BuildEntry(EntryInput{
		Kind: KindCard, Name: "Chase", Number: "4111111111111111",
		Fields: []FieldInput{{Key: "PIN-6-digit", Value: "654321", Secret: true}},
	}, dek, "dek-1", path, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := BuildEntry(EntryInput{
		Kind: KindCard, Name: "Chase Renamed",
		Fields: []FieldInput{{Key: "PIN-6-digit", Secret: true}},
	}, dek, "dek-1", path, time.Now(), orig.CreatedAt, orig)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	plain, err := updated.RevealAll(dek, path)
	if err != nil {
		t.Fatal(err)
	}
	if plain["PIN-6-digit"] != "654321" {
		t.Fatalf("blank value should keep the prior secret: %#v", plain)
	}
	if plain[FieldNumber] != "4111111111111111" {
		t.Fatalf("card number lost on metadata edit: %#v", plain)
	}
}
