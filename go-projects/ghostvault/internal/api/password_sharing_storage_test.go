package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/format"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

// The handler resolves content_format before validating the opaque record, so
// the only accepted format must also be one Resolve accepts.
func TestOpaqueSharingImportFormatResolves(t *testing.T) {
	cf, mime, err := format.Resolve(mimeSharingKeys, format.ExtensionFromPath(sharingKeysPath), vaultcrypto.ContentFormat)
	if err != nil {
		t.Fatalf("resolve sharing key format: %v", err)
	}
	if string(cf) != vaultcrypto.ContentFormat || mime != mimeSharingKeys {
		t.Fatalf("resolved %q %q", cf, mime)
	}
}

func TestOpaqueSharingImport(t *testing.T) {
	tenant, collection := uuid.New(), uuid.New()
	public := make([]byte, 32)
	public[0] = 9
	digest := sha256.Sum256(public)
	valid := map[string]any{
		"version": float64(1), "crypto_suite": "HPKE-X25519-HKDF-SHA256-AES256GCM",
		"key_id": uuid.NewString(), "book_id": uuid.NewString(), "ready": true,
		"tenant_id": tenant.String(), "collection_id": collection.String(),
		"public_key": base64.RawURLEncoding.EncodeToString(public), "fingerprint": hex.EncodeToString(digest[:]),
	}
	document := map[string]any{
		"version": 1, "dek_id": "test-dek", "nonce": base64.RawURLEncoding.EncodeToString(make([]byte, 12)),
		"ciphertext": base64.RawURLEncoding.EncodeToString(make([]byte, 32)),
	}
	body, _ := json.Marshal(document)
	if err := validateOpaqueSharingImport(sharingKeysPath, mimeSharingKeys, vaultcrypto.ContentFormat, tenant, collection, body, map[string]any{"password_sharing": valid}); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"tenant_id", "collection_id", "book_id", "key_id", "public_key", "fingerprint", "crypto_suite", "version", "ready"} {
		t.Run(field, func(t *testing.T) {
			copy := map[string]any{}
			for k, v := range valid {
				copy[k] = v
			}
			copy[field] = "invalid"
			if err := validateOpaqueSharingImport(sharingKeysPath, mimeSharingKeys, vaultcrypto.ContentFormat, tenant, collection, body, map[string]any{"password_sharing": copy}); err == nil {
				t.Fatal("accepted invalid descriptor")
			}
		})
	}
	for _, tc := range []struct {
		name, path, mime, format string
		body                     []byte
	}{
		{"wrong path", "entries/test", mimeSharingKeys, vaultcrypto.ContentFormat, body},
		{"wrong mime", sharingKeysPath, "application/json", vaultcrypto.ContentFormat, body},
		{"wrong format", sharingKeysPath, mimeSharingKeys, "text", body},
		{"json format", sharingKeysPath, mimeSharingKeys, "json", body},
		{"plaintext", sharingKeysPath, mimeSharingKeys, vaultcrypto.ContentFormat, []byte(`{"private_key":"secret"}`)},
		{"trailing", sharingKeysPath, mimeSharingKeys, vaultcrypto.ContentFormat, append(append([]byte{}, body...), []byte(`{}`)...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateOpaqueSharingImport(tc.path, tc.mime, tc.format, tenant, collection, tc.body, map[string]any{"password_sharing": valid}); err == nil {
				t.Fatal("accepted invalid opaque record")
			}
		})
	}
}
