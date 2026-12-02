package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

const sharingKeysPath = ".sharing-keys"
const mimeSharingKeys = "application/vnd.ghost.password-sharing-key+json"

// This is an opaque DEK-sealed infrastructure record, not a Vault passphrase
// envelope. Vault validates the format and excludes it from plaintext indexing.
func validateOpaqueSharingImport(path, mime, format string, tenant, collection uuid.UUID, data []byte, metadata map[string]any) error {
	invalid := errors.New("invalid encrypted sharing key record")
	if path != sharingKeysPath || mime != mimeSharingKeys || format != vaultcrypto.ContentFormat || len(data) > 256<<10 || len(metadata) != 1 {
		return invalid
	}
	var doc struct {
		Version    int    `json:"version"`
		DEKID      string `json:"dek_id"`
		Nonce      string `json:"nonce"`
		Ciphertext string `json:"ciphertext"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&doc) != nil || decoder.Decode(new(any)) != io.EOF || doc.Version != 1 || doc.DEKID == "" || len(doc.DEKID) > 128 {
		return invalid
	}
	nonce, err := base64.RawURLEncoding.Strict().DecodeString(doc.Nonce)
	if err != nil || len(nonce) != 12 || base64.RawURLEncoding.EncodeToString(nonce) != doc.Nonce {
		return invalid
	}
	ct, err := base64.RawURLEncoding.Strict().DecodeString(doc.Ciphertext)
	if err != nil || len(ct) < 16 || base64.RawURLEncoding.EncodeToString(ct) != doc.Ciphertext {
		return invalid
	}
	descriptor, ok := metadata["password_sharing"].(map[string]any)
	if !ok || len(descriptor) != 9 || descriptor["version"] != float64(1) || descriptor["ready"] != true || descriptor["crypto_suite"] != "HPKE-X25519-HKDF-SHA256-AES256GCM" || descriptor["tenant_id"] != tenant.String() || descriptor["collection_id"] != collection.String() {
		return invalid
	}
	for _, field := range []string{"key_id", "book_id"} {
		value, ok := descriptor[field].(string)
		id, err := uuid.Parse(value)
		if !ok || err != nil || id == uuid.Nil || id.String() != value {
			return invalid
		}
	}
	publicKey, ok := descriptor["public_key"].(string)
	pub, err := base64.RawURLEncoding.Strict().DecodeString(publicKey)
	if !ok || err != nil || len(pub) != 32 || base64.RawURLEncoding.EncodeToString(pub) != publicKey {
		return invalid
	}
	hash := sha256.Sum256(pub)
	if descriptor["fingerprint"] != hex.EncodeToString(hash[:]) {
		return invalid
	}
	return nil
}
