package passwordbook

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
	bip39 "github.com/tyler-smith/go-bip39"
)

// keyringVersion is the schema version of the decrypted keyring body.
const keyringVersion = 1

// recoveryEntropyBits is the entropy behind a recovery phrase: 256 bits, which
// BIP-39 encodes as 24 words. The phrase wraps the data keys just as directly as
// the passphrase does, so it gets the strongest standard size.
const recoveryEntropyBits = 256

// RecoveryPhraseWords is the expected word count, exported so the UI can
// pre-validate before spending a round trip.
const RecoveryPhraseWords = 24

var (
	ErrNotInitialized  = errors.New("password book is not initialized")
	ErrAlreadyExists   = errors.New("password book is already initialized")
	ErrLocked          = errors.New("password book is locked")
	ErrWrongPassphrase = vaultcrypto.ErrWrongPassword
	ErrUnknownDEK      = errors.New("entry references an unknown data key")
	ErrCorruptKeyring  = errors.New("keyring is malformed")
	// ErrInvalidRecoveryPhrase means the words are not a well-formed BIP-39
	// mnemonic — a mistyped or missing word, caught by the checksum before any
	// decryption is attempted. Deliberately distinct from ErrWrongPassphrase:
	// "you typed it wrong" and "this is the wrong phrase" call for different
	// advice, and conflating them at the moment someone is locked out is cruel.
	ErrInvalidRecoveryPhrase = errors.New("recovery phrase is not valid")
)

// dekRecord is one data key inside the keyring.
type dekRecord struct {
	ID        string `json:"id"`
	Key       string `json:"key"` // base64url raw
	CreatedAt string `json:"created_at"`
}

// keyringBody is the plaintext that sits inside the keyring's ciphertext. It is
// never written to disk or logged in this form.
type keyringBody struct {
	SharingKeyID string      `json:"sharing_key_id,omitempty"`
	BookID       string      `json:"book_id,omitempty"`
	V            int         `json:"v"`
	DEKs         []dekRecord `json:"deks"`
	ActiveDEKID  string      `json:"active_dek_id"`
	Verifier     string      `json:"verifier"`
	RotatedAt    string      `json:"rotated_at,omitempty"`
}

// Keyring is the decrypted keyring: the data keys plus which one is active.
type Keyring struct {
	SharingKeyID string
	BookID       string
	DEKs         map[string]DEK
	ActiveDEKID  string
	RotatedAt    string
}

// NewKeyring mints a keyring with a single fresh data key.
func NewKeyring(now time.Time) (*Keyring, error) {
	id, key, err := newDEK()
	if err != nil {
		return nil, err
	}
	return &Keyring{
		BookID:      uuid.NewString(),
		DEKs:        map[string]DEK{id: key},
		ActiveDEKID: id,
		RotatedAt:   now.UTC().Format(time.RFC3339),
	}, nil
}

func newDEK() (string, DEK, error) {
	key, err := vaultcrypto.NewKey()
	if err != nil {
		return "", nil, err
	}
	return "dek-" + uuid.NewString(), DEK(key), nil
}

// AddDEK mints an additional data key and makes it active. Existing keys are
// retained so entries still sealed under them stay readable while a rotation is
// in progress.
func (k *Keyring) AddDEK() (string, error) {
	id, key, err := newDEK()
	if err != nil {
		return "", err
	}
	k.DEKs[id] = key
	k.ActiveDEKID = id
	return id, nil
}

// PruneDEKs drops every data key except keep. Call only after verifying no entry
// still references the dropped keys, since a dropped key is unrecoverable.
func (k *Keyring) PruneDEKs(keep string) {
	for id, d := range k.DEKs {
		if id == keep {
			continue
		}
		vaultcrypto.Zero(d)
		delete(k.DEKs, id)
	}
	k.ActiveDEKID = keep
}

// Active returns the data key new entries are sealed under.
func (k *Keyring) Active() (DEK, error) {
	d, ok := k.DEKs[k.ActiveDEKID]
	if !ok {
		return nil, ErrCorruptKeyring
	}
	return d, nil
}

// Zero wipes every key held by the keyring.
func (k *Keyring) Zero() {
	for id, d := range k.DEKs {
		vaultcrypto.Zero(d)
		delete(k.DEKs, id)
	}
}

// Seal encrypts the keyring under a passphrase (or recovery phrase), returning the
// ciphertext and the envelope needed to reverse it.
//
// Sealing is non-deterministic, which is load-bearing: GhostVault addresses
// versions by content hash and would treat a byte-identical rewrap as the
// existing version, silently discarding the new envelope and leaving a rotation
// that reports success but changed nothing.
func (k *Keyring) Seal(secret string) (*vaultcrypto.Result, error) {
	if err := vaultcrypto.KeyringProfile.Validate(secret); err != nil {
		return nil, err
	}
	body := keyringBody{
		BookID: k.BookID, SharingKeyID: k.SharingKeyID,
		V:           keyringVersion,
		ActiveDEKID: k.ActiveDEKID,
		Verifier:    vaultcrypto.KeyringVerifier,
		RotatedAt:   k.RotatedAt,
	}
	for id, d := range k.DEKs {
		body.DEKs = append(body.DEKs, dekRecord{
			ID:        id,
			Key:       base64.RawURLEncoding.EncodeToString(d.Bytes()),
			CreatedAt: k.RotatedAt,
		})
	}
	plain, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	defer vaultcrypto.Zero(plain)
	return vaultcrypto.Seal(plain, secret, vaultcrypto.KeyringProfile)
}

// OpenKeyring decrypts a keyring blob with a passphrase or recovery phrase.
func OpenKeyring(ciphertext []byte, env vaultcrypto.Envelope, secret string) (*Keyring, error) {
	plain, err := vaultcrypto.Open(ciphertext, env, secret)
	if err != nil {
		return nil, err
	}
	defer vaultcrypto.Zero(plain)

	var body keyringBody
	if err := json.Unmarshal(plain, &body); err != nil {
		return nil, ErrCorruptKeyring
	}
	// The passphrase authenticated via AES-GCM, so reaching here with the wrong
	// shape means the blob is damaged rather than the secret being wrong. The
	// verifier distinguishes the two for the caller's error message.
	if body.V != keyringVersion || body.Verifier != vaultcrypto.KeyringVerifier {
		return nil, ErrCorruptKeyring
	}
	kr := &Keyring{BookID: body.BookID, SharingKeyID: body.SharingKeyID, DEKs: make(map[string]DEK, len(body.DEKs)), ActiveDEKID: body.ActiveDEKID, RotatedAt: body.RotatedAt}
	for _, rec := range body.DEKs {
		raw, err := base64.RawURLEncoding.DecodeString(rec.Key)
		if err != nil || len(raw) != vaultcrypto.KeyLen {
			kr.Zero()
			return nil, ErrCorruptKeyring
		}
		kr.DEKs[rec.ID] = DEK(raw)
	}
	if _, ok := kr.DEKs[kr.ActiveDEKID]; !ok {
		kr.Zero()
		return nil, ErrCorruptKeyring
	}
	return kr, nil
}

// Sessions converts a keyring into the DEK map held by an unlock session.
//
// The keys are copied, not aliased. Ownership has to be clean here: callers
// routinely `defer kr.Zero()` after handing the keys to a session, and sharing
// the backing arrays would let that wipe the live session's keys out from under
// it — producing decryption failures far from the cause.
func (k *Keyring) Sessions() map[string]DEK {
	out := make(map[string]DEK, len(k.DEKs))
	for id, d := range k.DEKs {
		out[id] = DEK(bytes.Clone(d))
	}
	return out
}

// NewRecoveryPhrase returns a fresh 24-word BIP-39 recovery phrase.
//
// BIP-39 rather than a random string because the last word encodes a checksum
// over the entropy: a single mistyped or transposed word is caught locally,
// before any decryption is attempted. That turns the worst moment in this
// feature — "I think I lost my passwords" — from an ambiguous "wrong secret"
// into a specific "word 7 isn't a valid word". Words also transcribe off a
// screen far more reliably than random characters, which is why every hardware
// wallet converged on this.
func NewRecoveryPhrase() (string, error) {
	entropy, err := bip39.NewEntropy(recoveryEntropyBits)
	if err != nil {
		return "", fmt.Errorf("recovery phrase entropy: %w", err)
	}
	phrase, err := bip39.NewMnemonic(entropy)
	if err != nil {
		return "", fmt.Errorf("recovery phrase: %w", err)
	}
	return phrase, nil
}

// NormalizeRecoveryPhrase makes a phrase forgiving to retype: case is ignored
// and any run of whitespace (including newlines from a pasted block) collapses
// to a single space.
//
// Note this is the inverse of what a dash-grouped code would need — BIP-39
// words are lowercase and space-separated, and an uppercase phrase fails
// validation outright. Normalization here is required for correctness, not
// politeness.
func NormalizeRecoveryPhrase(phrase string) string {
	return strings.Join(strings.Fields(strings.ToLower(phrase)), " ")
}

// ValidateRecoveryPhrase checks the word count and BIP-39 checksum of an
// already-normalized phrase.
//
// Called before the Argon2id unwrap so an obvious typo costs nothing: deriving
// the key takes ~0.4s and 256 MiB, and there is no reason to spend it on words
// that cannot possibly be right.
func ValidateRecoveryPhrase(phrase string) error {
	if phrase == "" {
		return vaultcrypto.ErrPasswordRequired
	}
	if len(strings.Fields(phrase)) != RecoveryPhraseWords {
		return fmt.Errorf("%w: expected %d words", ErrInvalidRecoveryPhrase, RecoveryPhraseWords)
	}
	if !bip39.IsMnemonicValid(phrase) {
		return ErrInvalidRecoveryPhrase
	}
	return nil
}
