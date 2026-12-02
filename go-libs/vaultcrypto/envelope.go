// Package vaultcrypto holds the password-based encryption primitives shared by
// GhostVault (which stores encrypted documents) and the Ghost runtime (which
// encrypts password-book material before handing it to the vault).
//
// It lives in its own module because both sides must derive byte-identical keys.
// If the two services carried their own copies and one drifted — a different
// Argon2 memory cost, a different key length — nothing would fail at build or
// write time. The corruption would only surface when a user tried to unlock,
// with every existing keyring permanently undecryptable.
package vaultcrypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"unicode"

	"golang.org/x/crypto/argon2"
)

const (
	// KeyLen is the derived-key and data-key length: AES-256.
	KeyLen = 32
	// SaltLen and NonceLen are the sizes drawn from crypto/rand per operation.
	SaltLen  = 16
	NonceLen = 12

	// CipherAESGCM and KDFArgon2id are the only algorithm identifiers accepted
	// in an Envelope. They are written into persisted metadata, so they are part
	// of the storage format, not an implementation detail.
	CipherAESGCM = "aes-256-gcm"
	KDFArgon2id  = "argon2id"

	// EnvelopeVersion is the current envelope schema version.
	EnvelopeVersion = 1

	// Bound untrusted persisted parameters before invoking Argon2. Both shipped
	// profiles and historical per-component zero defaults remain supported.
	// These are resource ceilings, not new minimum passphrase/KDF strength.
	MaxKDFMemoryKB    = 256 * 1024
	MaxKDFIterations  = 10
	MaxKDFParallelism = 16
	// At most 512 MiB of requested Argon2 workspace is active per process.
	MaxConcurrentKDFs = 2

	historicalNoteMemoryKB    = 64 * 1024
	historicalNoteIterations  = 3
	historicalNoteParallelism = 4
)

// Every derivation path shares this gate, including direct DeriveKey callers.
// Waiting preserves the existing API instead of making valid books sporadically
// fail to unlock under concurrent load. No envelope can create its own limiter.
var kdfSlots = make(chan struct{}, MaxConcurrentKDFs)

var (
	ErrPasswordTooShort   = errors.New("password too short")
	ErrPasswordRequired   = errors.New("password required")
	ErrPasswordNeedsDigit = errors.New("password must contain a number")
	ErrPasswordNeedsPunct = errors.New("password must contain punctuation")
	ErrWrongPassword      = errors.New("wrong password")
	ErrInvalidEnvelope    = errors.New("invalid encryption envelope")
	ErrBadKeyLength       = errors.New("key must be 32 bytes")
)

// KDFParams are the Argon2id cost parameters. They are persisted per envelope
// rather than assumed globally, so a stored blob always carries the parameters
// needed to re-derive its key. That is what lets the password book use a much
// higher memory cost than per-note encryption without a migration.
type KDFParams struct {
	MemoryKB    uint32 `json:"memory_kb"`
	Iterations  uint32 `json:"iterations"`
	Parallelism uint8  `json:"parallelism"`
}

// Profile bundles the cost parameters and minimum secret length for one class of
// encrypted material.
type Profile struct {
	Params       KDFParams
	MinSecretLen int
}

// NoteProfile is the long-standing profile for single encrypted notes. Its
// values are frozen: changing them would break every note already stored.
var NoteProfile = Profile{
	Params:       KDFParams{MemoryKB: historicalNoteMemoryKB, Iterations: historicalNoteIterations, Parallelism: historicalNoteParallelism},
	MinSecretLen: 6,
}

// KeyringProfile guards a password book's data key. The cost is deliberately
// four times NoteProfile's: this one passphrase protects every credential the
// user owns, and the resulting ~0.4s is paid once per unlock (not per read),
// because the unwrapped data key is then cached for the session.
//
// MinSecretLen is the Seal/Open floor only. Choosing a new passphrase also goes
// through ValidateKeyringPassphrase (digit + punctuation).
var KeyringProfile = Profile{
	Params:       KDFParams{MemoryKB: 256 * 1024, Iterations: 3, Parallelism: 4},
	MinSecretLen: 8,
}

// Envelope describes how a ciphertext was produced. GhostVault persists it at
// document_versions.metadata.encryption.
type Envelope struct {
	V         int       `json:"v"`
	Cipher    string    `json:"cipher"`
	KDF       string    `json:"kdf"`
	KDFParams KDFParams `json:"kdf_params"`
	Salt      string    `json:"salt"`
	Nonce     string    `json:"nonce"`
}

// Result pairs a ciphertext with the envelope needed to decrypt it.
type Result struct {
	Ciphertext []byte
	Envelope   Envelope
}

// Validate checks a secret against a profile's minimum length.
//
// The bare sentinels are returned unwrapped so that callers comparing with ==
// (not just errors.Is) keep working. Callers wanting to tell the user how long
// the secret must be should read Profile.MinSecretLen rather than parsing this
// error's text.
func (p Profile) Validate(secret string) error {
	if secret == "" {
		return ErrPasswordRequired
	}
	if len(secret) < p.MinSecretLen {
		return ErrPasswordTooShort
	}
	return nil
}

// ValidateKeyringPassphrase checks a passphrase the user is choosing for a
// password book: KeyringProfile length plus at least one digit and one
// punctuation/symbol character (_, -, ,, !, @, …). Whitespace alone does not
// count as punctuation.
//
// Applied only when setting a new passphrase (init / rotate / reset), not when
// sealing under an existing one — otherwise older books without a digit could
// not rotate their data key.
func ValidateKeyringPassphrase(secret string) error {
	if err := KeyringProfile.Validate(secret); err != nil {
		return err
	}
	hasDigit, hasPunct := false, false
	for _, r := range secret {
		if unicode.IsDigit(r) {
			hasDigit = true
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsSpace(r) {
			hasPunct = true
		}
	}
	if !hasDigit {
		return ErrPasswordNeedsDigit
	}
	if !hasPunct {
		return ErrPasswordNeedsPunct
	}
	return nil
}

// Seal encrypts plaintext under a key derived from secret using the profile's
// cost parameters. A fresh salt and nonce are drawn on every call, so sealing
// the same plaintext twice yields different ciphertext — which GhostVault's
// content-addressed storage relies on to treat a rewrap as a new version.
func Seal(plaintext []byte, secret string, profile Profile) (*Result, error) {
	if err := profile.Validate(secret); err != nil {
		return nil, err
	}
	if _, ok := boundedKDFParams(profile.Params); !ok {
		return nil, ErrInvalidEnvelope
	}
	salt := make([]byte, SaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("salt: %w", err)
	}
	nonce := make([]byte, NonceLen)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("nonce: %w", err)
	}
	key := DeriveKey(secret, salt, profile.Params)
	defer Zero(key)
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	return &Result{
		Ciphertext: gcm.Seal(nil, nonce, plaintext, nil),
		Envelope: Envelope{
			V:         EnvelopeVersion,
			Cipher:    CipherAESGCM,
			KDF:       KDFArgon2id,
			KDFParams: profile.Params,
			Salt:      base64.RawURLEncoding.EncodeToString(salt),
			Nonce:     base64.RawURLEncoding.EncodeToString(nonce),
		},
	}, nil
}

// Open decrypts using the envelope's persisted parameters, subject to resource
// ceilings, not today's sealing profile or new-passphrase strength rules. Both
// shipped profiles and historical zero defaults remain readable.
func Open(ciphertext []byte, env Envelope, secret string) ([]byte, error) {
	if secret == "" {
		return nil, ErrPasswordRequired
	}
	if env.V != EnvelopeVersion || env.Cipher != CipherAESGCM || env.KDF != KDFArgon2id {
		return nil, ErrInvalidEnvelope
	}
	if _, ok := boundedKDFParams(env.KDFParams); !ok {
		return nil, ErrInvalidEnvelope
	}
	// All supported writers generate exactly these lengths. Check encoded size
	// before decoding so attacker-controlled metadata cannot allocate a huge
	// salt/nonce buffer, even before the much more expensive KDF runs.
	if len(env.Salt) != base64.RawURLEncoding.EncodedLen(SaltLen) || len(env.Nonce) != base64.RawURLEncoding.EncodedLen(NonceLen) {
		return nil, ErrInvalidEnvelope
	}
	salt, err := base64.RawURLEncoding.DecodeString(env.Salt)
	if err != nil || len(salt) != SaltLen {
		return nil, ErrInvalidEnvelope
	}
	nonce, err := base64.RawURLEncoding.DecodeString(env.Nonce)
	if err != nil || len(nonce) != NonceLen {
		return nil, ErrInvalidEnvelope
	}
	key := DeriveKey(secret, salt, env.KDFParams)
	defer Zero(key)
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		// GCM cannot distinguish a wrong key from tampering; for a
		// password-derived key the overwhelmingly likely cause is the former.
		return nil, ErrWrongPassword
	}
	return plain, nil
}

// SealField encrypts a single field under a raw data key, binding aad so the
// ciphertext cannot be relocated. Unlike Seal there is no KDF here: the caller
// already holds the key, and re-deriving per field would make reads unusably
// slow.
func SealField(key []byte, plaintext, aad []byte) (ciphertext, nonce []byte, err error) {
	if len(key) != KeyLen {
		return nil, nil, ErrBadKeyLength
	}
	nonce = make([]byte, NonceLen)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, fmt.Errorf("nonce: %w", err)
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, nil, err
	}
	return gcm.Seal(nil, nonce, plaintext, aad), nonce, nil
}

// OpenField reverses SealField. A mismatched aad fails authentication, which is
// what stops a ciphertext from being moved between entries or between fields.
func OpenField(key, ciphertext, nonce, aad []byte) ([]byte, error) {
	if len(key) != KeyLen {
		return nil, ErrBadKeyLength
	}
	if len(nonce) != NonceLen {
		return nil, ErrInvalidEnvelope
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrWrongPassword
	}
	return plain, nil
}

// NewKey returns a fresh random 32-byte data key.
func NewKey() ([]byte, error) {
	k := make([]byte, KeyLen)
	if _, err := io.ReadFull(rand.Reader, k); err != nil {
		return nil, fmt.Errorf("key: %w", err)
	}
	return k, nil
}

// boundedKDFParams normalizes each zero independently, matching historical note
// envelopes. Freeze the fallbacks separately from mutable exported profiles so
// changing a sealing profile can never change old zero-parameter derivations.
func boundedKDFParams(p KDFParams) (KDFParams, bool) {
	if p.MemoryKB == 0 {
		p.MemoryKB = historicalNoteMemoryKB
	}
	if p.Iterations == 0 {
		p.Iterations = historicalNoteIterations
	}
	if p.Parallelism == 0 {
		p.Parallelism = historicalNoteParallelism
	}
	if p.MemoryKB > MaxKDFMemoryKB || p.Iterations > MaxKDFIterations || p.Parallelism > MaxKDFParallelism {
		return KDFParams{}, false
	}
	return p, true
}

// DeriveKey runs bounded, process-wide concurrency-limited Argon2id. Zero-valued
// parameters retain the historical note defaults. Invalid parameters or a salt
// not exactly SaltLen bytes return nil, without allocating Argon2 workspace.
// Callers own the returned key and must Zero it when done. Seal/Open surface
// invalid parameters as ErrInvalidEnvelope while preserving this API signature.
func DeriveKey(secret string, salt []byte, p KDFParams) []byte {
	p, ok := boundedKDFParams(p)
	if !ok || len(salt) != SaltLen {
		return nil
	}
	kdfSlots <- struct{}{}
	defer func() { <-kdfSlots }()
	password := []byte(secret)
	defer Zero(password)
	return argon2.IDKey(password, salt, p.Iterations, p.MemoryKB, p.Parallelism, KeyLen)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// EnvelopeFromMetadata reads an envelope out of a document's metadata map.
func EnvelopeFromMetadata(md map[string]any) (Envelope, error) {
	raw, ok := md["encryption"]
	if !ok {
		return Envelope{}, ErrInvalidEnvelope
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return Envelope{}, ErrInvalidEnvelope
	}
	var env Envelope
	if err := json.Unmarshal(b, &env); err != nil {
		return Envelope{}, ErrInvalidEnvelope
	}
	return env, nil
}

// EnvelopeToMetadata renders an envelope for storage in document metadata.
func EnvelopeToMetadata(env Envelope) map[string]any {
	return map[string]any{"encryption": env}
}

// Zero overwrites a key in place. Go's garbage collector will not scrub freed
// memory, and these processes are long-lived, so cached keys are wiped
// explicitly when a session ends.
func Zero(b []byte) {
	clear(b)
	runtime.KeepAlive(b)
}
