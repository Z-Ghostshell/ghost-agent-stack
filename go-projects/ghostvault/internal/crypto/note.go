// Package crypto encrypts individual notes with a user-supplied password.
//
// The primitives live in the shared vaultcrypto module because the Ghost runtime
// must derive byte-identical keys for password-book material. This package is a
// thin note-shaped facade over them: it pins the note cost profile and keeps the
// long-standing EncryptNote/DecryptNote names used across the API layer.
package crypto

import (
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

// MinPasswordLen is the floor for a single note's password. It is deliberately
// lower than the password book's: a note password guards one document, whereas a
// keyring passphrase guards every credential the user owns.
const MinPasswordLen = 6

// Envelope and KDFParams are the on-disk encryption descriptors, persisted at
// document_versions.metadata.encryption.
type (
	Envelope  = vaultcrypto.Envelope
	KDFParams = vaultcrypto.KDFParams
	Result    = vaultcrypto.Result
)

// Errors are re-exported so callers can keep comparing against this package's
// names. They are the same values as vaultcrypto's, so errors.Is works across
// both.
var (
	ErrPasswordTooShort = vaultcrypto.ErrPasswordTooShort
	ErrPasswordRequired = vaultcrypto.ErrPasswordRequired
	ErrWrongPassword    = vaultcrypto.ErrWrongPassword
	ErrInvalidEnvelope  = vaultcrypto.ErrInvalidEnvelope
)

// ValidatePassword enforces the note password floor.
func ValidatePassword(password string) error {
	return vaultcrypto.NoteProfile.Validate(password)
}

// EncryptNote encrypts plaintext with a password-derived key.
func EncryptNote(plaintext []byte, password string) (*Result, error) {
	return vaultcrypto.Seal(plaintext, password, vaultcrypto.NoteProfile)
}

// DecryptNote decrypts ciphertext using the envelope and password. The
// envelope's own KDF parameters are used, so notes written under earlier
// parameters stay readable.
func DecryptNote(ciphertext []byte, env Envelope, password string) ([]byte, error) {
	return vaultcrypto.Open(ciphertext, env, password)
}

// EnvelopeFromMetadata reads an envelope out of a version's metadata map.
func EnvelopeFromMetadata(md map[string]any) (Envelope, error) {
	return vaultcrypto.EnvelopeFromMetadata(md)
}

// EnvelopeToMetadata renders an envelope for storage in version metadata.
func EnvelopeToMetadata(env Envelope) map[string]any {
	return vaultcrypto.EnvelopeToMetadata(env)
}
