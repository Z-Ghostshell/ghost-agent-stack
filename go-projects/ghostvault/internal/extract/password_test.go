package extract

import (
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/format"
)

const secretCiphertext = "c2VjcmV0LWNpcGhlcnRleHQtZG8tbm90LWluZGV4"

func TestPasswordExtractor_Supports(t *testing.T) {
	tests := []struct {
		mime string
		want bool
	}{
		{format.MIMEPasswordEntry, true},
		{format.MIMEPasswordKeyring, true},
		{format.MIMEPasswordBundle, true},
		{"application/json", false},
		{"text/plain", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := (passwordExtractor{}).Supports(tt.mime); got != tt.want {
			t.Errorf("Supports(%q) = %v, want %v", tt.mime, got, tt.want)
		}
	}
}

// The whole point of the extractor: the indexable text carries the non-secret
// fields and nothing else. If this regresses, encrypted passwords land in
// chunks, tsvectors, and embeddings.
func TestPasswordExtractor_IndexesOnlyNonSecretFields(t *testing.T) {
	body := `{
		"v": 1, "kind": "password",
		"name": "Gmail", "account": "me@gmail.com",
		"url": "https://mail.google.com", "notes": "work account",
		"tags": ["email", "personal"],
		"dek_id": "dek-01J",
		"secret": {"cipher": "aes-256-gcm", "nonce": "bm9uY2U", "ct": "` + secretCiphertext + `"},
		"totp": {"cipher": "aes-256-gcm", "nonce": "bm9uY2U", "ct": "` + secretCiphertext + `"}
	}`
	res, err := (passwordExtractor{}).Extract([]byte(body), format.MIMEPasswordEntry)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	for _, want := range []string{"Gmail", "me@gmail.com", "https://mail.google.com", "work account", "email", "personal"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("text missing non-secret field %q; got %q", want, res.Text)
		}
	}
	for _, forbidden := range []string{secretCiphertext, "aes-256-gcm", "bm9uY2U", "dek-01J", "secret", "totp"} {
		if strings.Contains(res.Text, forbidden) {
			t.Errorf("text leaked %q; got %q", forbidden, res.Text)
		}
	}
}

func TestPasswordExtractor_IndexesCardAndSecureNote(t *testing.T) {
	card := `{
		"v":1,"kind":"card","name":"Travel","cardholder":"Jane Doe","brand":"visa",
		"last4":"4242","exp_month":"08","exp_year":"2028",
		"secrets":{"number":{"cipher":"aes-256-gcm","nonce":"n","ct":"` + secretCiphertext + `"}}
	}`
	res, err := (passwordExtractor{}).Extract([]byte(card), format.MIMEPasswordEntry)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Travel", "Jane Doe", "visa", "4242"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("card text missing %q; got %q", want, res.Text)
		}
	}
	if strings.Contains(res.Text, secretCiphertext) {
		t.Error("card ciphertext was indexed")
	}

	note := `{
		"v":1,"kind":"secure_note","name":"Wifi",
		"fields":[
			{"key":"SSID","value":"HomeNet"},
			{"key":"Password","secret":true}
		],
		"secrets":{"Password":{"cipher":"aes-256-gcm","nonce":"n","ct":"` + secretCiphertext + `"}}
	}`
	res, err = (passwordExtractor{}).Extract([]byte(note), format.MIMEPasswordEntry)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Wifi", "SSID", "HomeNet", "Password"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("note text missing %q; got %q", want, res.Text)
		}
	}
	if strings.Contains(res.Text, secretCiphertext) {
		t.Error("note ciphertext was indexed")
	}
}

// A field added to the entry schema later must not be indexed just because the
// extractor did not know to exclude it. This is why the extractor unmarshals
// into an allow-list struct rather than filtering a map.
func TestPasswordExtractor_APIKeyUsesPositiveAllowList(t *testing.T) {
	body := `{
		"v":1,"kind":"api_key","name":"Production OpenAI",
		"platform":"OpenAI","account_identifier":"billing@example.com","workspace_identifier":"workspace-7",
		"api_key":"plaintext-field-must-not-index",
		"dek_id":"dek-api-key",
		"secrets":{"api_key":{"cipher":"aes-256-gcm","nonce":"api-key-nonce","ct":"` + secretCiphertext + `"}},
		"future_secret":"unknown-must-not-index"
	}`
	res, err := (passwordExtractor{}).Extract([]byte(body), format.MIMEPasswordEntry)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	for _, want := range []string{"Production OpenAI", "OpenAI", "billing@example.com", "workspace-7"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("API key text missing %q; got %q", want, res.Text)
		}
	}
	for _, forbidden := range []string{"plaintext-field-must-not-index", secretCiphertext, "api-key-nonce", "aes-256-gcm", "dek-api-key", "unknown-must-not-index"} {
		if strings.Contains(res.Text, forbidden) {
			t.Errorf("API key text leaked %q; got %q", forbidden, res.Text)
		}
	}
}

func TestPasswordExtractor_IdentityUsesPositiveAllowList(t *testing.T) {
	body := `{
		"v":1,"kind":"identity","name":"Jane Doe","notes":"primary identity","tags":["personal"],
		"personal_id":"plaintext-personal-id-must-not-index",
		"social_security_number":"plaintext-ssn-must-not-index",
		"dek_id":"dek-identity",
		"secrets":{
			"personal_id":{"cipher":"aes-256-gcm","nonce":"personal-id-nonce","ct":"` + secretCiphertext + `"},
			"social_security_number":{"cipher":"aes-256-gcm","nonce":"ssn-nonce","ct":"` + secretCiphertext + `"}
		},
		"future_secret":"unknown-must-not-index"
	}`
	res, err := (passwordExtractor{}).Extract([]byte(body), format.MIMEPasswordEntry)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	for _, want := range []string{"Jane Doe", "primary identity", "personal"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("identity text missing %q; got %q", want, res.Text)
		}
	}
	for _, forbidden := range []string{
		"plaintext-personal-id-must-not-index", "plaintext-ssn-must-not-index",
		secretCiphertext, "personal-id-nonce", "ssn-nonce", "aes-256-gcm",
		"dek-identity", "unknown-must-not-index",
	} {
		if strings.Contains(res.Text, forbidden) {
			t.Errorf("identity text leaked %q; got %q", forbidden, res.Text)
		}
	}
}

func TestPasswordExtractor_UnknownFieldsDropped(t *testing.T) {
	body := `{"name": "Gmail", "recovery_codes": "` + secretCiphertext + `"}`
	res, err := (passwordExtractor{}).Extract([]byte(body), format.MIMEPasswordEntry)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if strings.Contains(res.Text, secretCiphertext) {
		t.Errorf("unknown field was indexed; got %q", res.Text)
	}
	if res.Text != "Gmail" {
		t.Errorf("text = %q, want %q", res.Text, "Gmail")
	}
}

func TestPasswordExtractor_MalformedYieldsEmptyText(t *testing.T) {
	// Malformed input must not fall back to indexing raw bytes, and must not
	// error — a valid-but-unindexable document should not be marked failed.
	for _, body := range []string{"not json at all", `{"name":`, "", secretCiphertext} {
		res, err := (passwordExtractor{}).Extract([]byte(body), format.MIMEPasswordEntry)
		if err != nil {
			t.Errorf("Extract(%q): unexpected error %v", body, err)
		}
		if res.Text != "" {
			t.Errorf("Extract(%q) text = %q, want empty", body, res.Text)
		}
	}
}

func TestPasswordExtractor_KeyringNeverSurfaced(t *testing.T) {
	res, err := (passwordExtractor{}).Extract([]byte(`{"deks":[{"key":"`+secretCiphertext+`"}]}`), format.MIMEPasswordKeyring)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if res.Text != "" {
		t.Errorf("keyring text = %q, want empty", res.Text)
	}
}

// handlePutDocument gates every write on Registry.Supports(mime); without this
// the password MIMEs 415 at ingest.
func TestRegistry_SupportsPasswordMIMEs(t *testing.T) {
	r := NewRegistry(Config{})
	for _, mime := range []string{format.MIMEPasswordEntry, format.MIMEPasswordKeyring} {
		if !r.Supports(mime) {
			t.Errorf("Registry.Supports(%q) = false, want true", mime)
		}
	}
}

func TestRegistry_ExtractPasswordEntry(t *testing.T) {
	r := NewRegistry(Config{})
	res, err := r.Extract([]byte(`{"name":"Gmail","secret":{"ct":"`+secretCiphertext+`"}}`), format.MIMEPasswordEntry)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if res.Text != "Gmail" {
		t.Errorf("text = %q, want %q", res.Text, "Gmail")
	}
}

func TestPasswordExtractor_BundleIndexesOnlyNameAndMemo(t *testing.T) {
	body := `{"v":1,"id":"b-1","name":"Team AWS","memo":"rotate quarterly","kind":"api_key",
		"entries":["entries/aws-prod-1a2b3c4d"],"secret":"` + secretCiphertext + `"}`
	res, err := (passwordExtractor{}).Extract([]byte(body), format.MIMEPasswordBundle)
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "Team AWS\nrotate quarterly" {
		t.Fatalf("bundle text = %q", res.Text)
	}
	if format.FromMIME(format.MIMEPasswordBundle) != format.FormatData {
		t.Fatal("bundle MIME must map to the data format")
	}
}
