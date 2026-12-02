package passwordbook

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

const (
	entryVersion            = 1
	MaxCustomFieldKeyLength = 64
)

// Entry kinds. "password" is the original login credential; the others share the
// same collection and keyring but carry different metadata and sealed fields.
const (
	KindPassword = "password"
	KindCard     = "card"
	// KindSSHKey is the key-file entry. The id stays ssh_key for existing books.
	// key_format distinguishes SSH, PEM/RSA, PKCS#12, PGP, and other key files.
	KindSSHKey     = "ssh_key"
	KindSecureNote = "secure_note"
	KindAPIKey     = "api_key"
	KindIdentity   = "identity"
)

// Field names, used both as JSON keys (for the password kind's legacy slots)
// and as part of the AAD that binds a ciphertext to its slot.
const (
	FieldSecret               = "secret" // password kind: the login password
	FieldTOTP                 = "totp"
	FieldNumber               = "number" // card: PAN
	FieldCVV                  = "cvv"
	FieldPIN                  = "pin"
	FieldPrivateKey           = "private_key" // ssh_key
	FieldPassphrase           = "passphrase"  // ssh_key: optional key passphrase
	FieldAPIKey               = "api_key"
	FieldPersonalID           = "personal_id"            // identity: optional government-issued identifier
	FieldSocialSecurityNumber = "social_security_number" // identity: optional social security / national ID
)

var (
	ErrAccountRequired    = errors.New("account is required")
	ErrSecretRequired     = errors.New("password is required")
	ErrKindRequired       = errors.New("kind is required")
	ErrUnknownKind        = errors.New("unknown entry kind")
	ErrKindImmutable      = errors.New("entry kind cannot be changed")
	ErrCardNumberRequired = errors.New("card number is required")
	ErrPrivateKeyRequired = errors.New("private key is required")
	ErrPlatformRequired   = errors.New("platform is required")
	ErrAPIKeyRequired     = errors.New("api key is required")
	ErrIdentityName       = errors.New("identity name is required")
	ErrSecureNoteName     = errors.New("secure note name is required")
	ErrSecureNoteEmpty    = errors.New("secure note needs at least one field")
	ErrDuplicateFieldKey  = errors.New("duplicate field key")
	ErrEmptyFieldKey      = errors.New("field key is required")
	ErrFieldKeyTooLong    = fmt.Errorf("field key must be %d characters or fewer", MaxCustomFieldKeyLength)
	ErrReservedFieldKey   = errors.New("field key is reserved for this kind")
	ErrCorruptEntry       = errors.New("entry is malformed")
)

// reservedKeysFor returns the Secrets slots a kind fills itself.
//
// Custom fields share the one flat Secrets map with the fixed slots, so a
// custom key of "cvv" on a card would overwrite the real CVV ciphertext. We
// reject the key rather than quietly renaming it: a rename would leave the user
// believing they had saved a field that is not where they put it. The keys are
// only reserved on the kinds that actually use them — "cvv" is a perfectly good
// field name on a secure note.
func reservedKeysFor(kind string) map[string]struct{} {
	switch kind {
	case KindPassword:
		return map[string]struct{}{FieldSecret: {}, FieldTOTP: {}}
	case KindCard:
		return map[string]struct{}{FieldNumber: {}, FieldCVV: {}, FieldPIN: {}}
	case KindSSHKey:
		return map[string]struct{}{FieldPrivateKey: {}, FieldPassphrase: {}}
	case KindAPIKey:
		return map[string]struct{}{FieldAPIKey: {}}
	case KindIdentity:
		return map[string]struct{}{FieldPersonalID: {}, FieldSocialSecurityNumber: {}}
	default:
		return nil
	}
}

// SealedField is one encrypted value. The nonce travels with the ciphertext
// because each field is sealed independently under the shared data key.
type SealedField struct {
	Cipher string `json:"cipher"`
	Nonce  string `json:"nonce"`
	CT     string `json:"ct"`
}

// CustomField is one key/value pair on a secure note. When Secret is true the
// value lives in Secrets[Key] rather than in Value, so the plaintext never
// touches the searchable document body.
type CustomField struct {
	Key    string `json:"key"`
	Value  string `json:"value,omitempty"`
	Secret bool   `json:"secret,omitempty"`
}

// Entry is a password-book entry as stored.
//
// Everything except the sealed fields is plaintext, deliberately: it is what
// makes the book listable, searchable, and answerable by the agent without the
// user having to unlock anything. Only the values that would actually let
// someone in (or expose a PAN / private key) are ciphertext.
type Entry struct {
	ID    string   `json:"id,omitempty"`
	V     int      `json:"v"`
	Kind  string   `json:"kind"`
	Name  string   `json:"name,omitempty"`
	Tags  []string `json:"tags,omitempty"`
	Notes string   `json:"notes,omitempty"`

	// Password (login) fields. Account stays required for that kind.
	Account string       `json:"account,omitempty"`
	URL     string       `json:"url,omitempty"`
	Secret  *SealedField `json:"secret,omitempty"`
	TOTP    *SealedField `json:"totp,omitempty"`

	// Card fields. Last4 is derived from the number so a locked book can still
	// show "•••• 4242" without holding the PAN.
	Cardholder string `json:"cardholder,omitempty"`
	Brand      string `json:"brand,omitempty"`
	ExpMonth   string `json:"exp_month,omitempty"`
	ExpYear    string `json:"exp_year,omitempty"`
	Last4      string `json:"last4,omitempty"`

	// Key file fields (kind ssh_key). The public key or certificate is plaintext
	// on purpose: it is routinely pasted into GitHub, authorized_keys, or a
	// trust store, and is useless without the private key. The private key and
	// its passphrase are sealed. Filenames are metadata, not secrets.
	KeyFormat       string `json:"key_format,omitempty"` // openssh, pem, pkcs12, pgp, other
	KeyType         string `json:"key_type,omitempty"`
	Fingerprint     string `json:"fingerprint,omitempty"`
	PublicKey       string `json:"public_key,omitempty"`
	PublicFilename  string `json:"public_filename,omitempty"`
	PrivateFilename string `json:"private_filename,omitempty"`
	PrivateEncoding string `json:"private_encoding,omitempty"` // "base64" for PKCS#12 and other binary files

	// API key identification metadata. The key itself is always sealed in
	// Secrets[FieldAPIKey].
	Platform            string `json:"platform,omitempty"`
	AccountIdentifier   string `json:"account_identifier,omitempty"`
	WorkspaceIdentifier string `json:"workspace_identifier,omitempty"`

	// Identity has no dedicated plaintext metadata beyond the shared name. Its
	// optional identifiers are always sealed in the dedicated Secrets slots.

	// Secure note: ordered custom fields. Secret values are absent from Value
	// and live in Secrets under the same key.
	Fields []CustomField `json:"fields,omitempty"`

	// Secrets holds sealed values for card / ssh_key / secure_note (and any
	// future kind). Password kind keeps using the top-level Secret/TOTP slots
	// for backward compatibility with entries written before multi-kind support.
	Secrets map[string]*SealedField `json:"secrets,omitempty"`

	// DEKID names the data key this entry's fields are sealed under. Recording it
	// per entry is what makes a data-key rotation resumable: an interrupted
	// rotation leaves a mix of old and new keys, and every entry still says which
	// one it needs.
	DEKID string `json:"dek_id"`

	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// FieldInput is one custom field supplied when creating or updating a secure note.
type FieldInput struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

// EntryInput is the plaintext form callers supply when creating or updating.
//
// Empty secret fields on update mean "keep the existing sealed value" — retyping
// a long SSH private key (or a card number the UI never re-fetched) would
// otherwise be required on every metadata edit.
type EntryInput struct {
	Kind  string
	Name  string
	Tags  []string
	Notes string

	// password
	Account string
	URL     string
	Secret  string
	TOTP    string

	// card
	Cardholder string
	Brand      string
	ExpMonth   string
	ExpYear    string
	Number     string
	CVV        string
	PIN        string

	// ssh_key — SSH, PEM/RSA pair, PKCS#12, PGP, or another key file
	KeyFormat       string
	KeyType         string
	Fingerprint     string
	PublicKey       string
	PublicFilename  string
	PrivateFilename string
	PrivateEncoding string
	PrivateKey      string
	Passphrase      string

	// api_key
	Platform            string
	AccountIdentifier   string
	WorkspaceIdentifier string
	APIKey              string

	// identity
	PersonalID           string
	SocialSecurityNumber string

	// secure_note
	Fields    []FieldInput
	FieldsSet bool
}

// NormalizeKind returns a canonical kind, defaulting blank to password so older
// clients that omit the field keep working.
func NormalizeKind(kind string) string {
	k := strings.TrimSpace(strings.ToLower(kind))
	if k == "" {
		return KindPassword
	}
	return k
}

// Validate enforces kind-specific required fields for creating an entry.
func (in *EntryInput) Validate() error {
	return in.validate(false)
}

// ValidateUpdate enforces kind-specific required fields for updating an entry.
// Empty secret fields are allowed — BuildEntry keeps the prior sealed values.
func (in *EntryInput) ValidateUpdate() error {
	return in.validate(true)
}

func (in *EntryInput) validate(updating bool) error {
	in.Kind = NormalizeKind(in.Kind)
	switch in.Kind {
	case KindPassword:
		if strings.TrimSpace(in.Account) == "" {
			return ErrAccountRequired
		}
		if !updating && in.Secret == "" {
			return ErrSecretRequired
		}
	case KindCard:
		if !updating && strings.TrimSpace(in.Number) == "" {
			return ErrCardNumberRequired
		}
	case KindSSHKey:
		if !updating && strings.TrimSpace(in.PrivateKey) == "" {
			return ErrPrivateKeyRequired
		}
		if err := validateKeyFiles(in); err != nil {
			return err
		}
	case KindAPIKey:
		if strings.TrimSpace(in.Platform) == "" {
			return ErrPlatformRequired
		}
		if !updating && in.APIKey == "" {
			return ErrAPIKeyRequired
		}
	case KindIdentity:
		if strings.TrimSpace(in.Name) == "" {
			return ErrIdentityName
		}
	case KindSecureNote:
		if strings.TrimSpace(in.Name) == "" {
			return ErrSecureNoteName
		}
		// Only a secure note is *made of* its fields; every other kind has its
		// own required slots and treats custom fields as extras.
		if len(in.Fields) == 0 {
			return ErrSecureNoteEmpty
		}
	default:
		return ErrUnknownKind
	}
	return in.validateFields(updating)
}

// validateFields checks the custom fields, which every kind may now carry.
func (in *EntryInput) validateFields(updating bool) error {
	reserved := reservedKeysFor(in.Kind)
	seen := make(map[string]struct{}, len(in.Fields))
	for _, f := range in.Fields {
		key := strings.TrimSpace(f.Key)
		if key == "" {
			return ErrEmptyFieldKey
		}
		if utf8.RuneCountInString(key) > MaxCustomFieldKeyLength {
			return ErrFieldKeyTooLong
		}
		// Case-insensitive: "CVV" and "cvv" would collide in Secrets just the
		// same, since sealing lower-cases nothing.
		if _, bad := reserved[strings.ToLower(key)]; bad {
			return fmt.Errorf("%w: %q", ErrReservedFieldKey, key)
		}
		keyIdentity := strings.ToLower(key)
		if _, ok := seen[keyIdentity]; ok {
			return ErrDuplicateFieldKey
		}
		seen[keyIdentity] = struct{}{}
		if !updating && f.Secret && f.Value == "" {
			return fmt.Errorf("secret field %q is required", key)
		}
	}
	return nil
}

// fieldAAD binds a sealed field to its data key, its document path, and its
// field name.
//
// Without this, the ciphertexts are interchangeable: anyone able to write to the
// collection could copy the sealed password from a low-value entry onto a
// high-value one, or swap a TOTP seed into the password slot, and the result
// would decrypt cleanly. Authenticating the location makes those edits fail.
func fieldAAD(dekID, path, field string) []byte {
	return []byte(dekID + "\x00" + path + "\x00" + field)
}

func sealField(dek DEK, plaintext, dekID, path, field string) (*SealedField, error) {
	if plaintext == "" {
		return nil, nil
	}
	ct, nonce, err := vaultcrypto.SealField(dek.Bytes(), []byte(plaintext), fieldAAD(dekID, path, field))
	if err != nil {
		return nil, err
	}
	return &SealedField{
		Cipher: vaultcrypto.CipherAESGCM,
		Nonce:  base64.RawURLEncoding.EncodeToString(nonce),
		CT:     base64.RawURLEncoding.EncodeToString(ct),
	}, nil
}

func openField(dek DEK, f *SealedField, dekID, path, field string) (string, error) {
	if f == nil {
		return "", nil
	}
	if f.Cipher != vaultcrypto.CipherAESGCM {
		return "", ErrCorruptEntry
	}
	ct, err := base64.RawURLEncoding.DecodeString(f.CT)
	if err != nil {
		return "", ErrCorruptEntry
	}
	nonce, err := base64.RawURLEncoding.DecodeString(f.Nonce)
	if err != nil {
		return "", ErrCorruptEntry
	}
	plain, err := vaultcrypto.OpenField(dek.Bytes(), ct, nonce, fieldAAD(dekID, path, field))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// last4Digits returns the last four decimal digits of a card number, ignoring
// spaces and dashes. Empty when fewer than four digits are present.
func last4Digits(number string) string {
	var digits strings.Builder
	for _, r := range number {
		if unicode.IsDigit(r) {
			digits.WriteRune(r)
		}
	}
	s := digits.String()
	if len(s) < 4 {
		return ""
	}
	return s[len(s)-4:]
}

// BuildEntry seals an input into a storable entry at the given path.
// existing may be nil (create) or the prior entry (update); empty secret inputs
// keep the prior sealed values so metadata-only edits do not wipe credentials.
func BuildEntry(in EntryInput, dek DEK, dekID, path string, now time.Time, createdAt string, existing *Entry) (*Entry, error) {
	updating := existing != nil
	if err := in.validate(updating); err != nil {
		return nil, err
	}
	ts := now.UTC().Format(time.RFC3339)
	if createdAt == "" {
		createdAt = ts
	}

	e := &Entry{
		V:         entryVersion,
		Kind:      in.Kind,
		Name:      strings.TrimSpace(in.Name),
		Notes:     in.Notes,
		Tags:      in.Tags,
		DEKID:     dekID,
		CreatedAt: createdAt,
		UpdatedAt: ts,
	}
	if existing == nil || existing.ID == "" {
		e.ID = uuid.NewString()
	} else {
		e.ID = existing.ID
	}
	if existing != nil && !in.FieldsSet {
		e.Fields = existing.Fields
		in.Fields = make([]FieldInput, 0, len(existing.Fields))
		for _, field := range existing.Fields {
			in.Fields = append(in.Fields, FieldInput(field))
		}
	}

	switch in.Kind {
	case KindPassword:
		if err := sealPassword(e, in, dek, dekID, path, existing); err != nil {
			return nil, err
		}
	case KindCard:
		if err := sealCard(e, in, dek, dekID, path, existing); err != nil {
			return nil, err
		}
	case KindSSHKey:
		if err := sealSSHKey(e, in, dek, dekID, path, existing); err != nil {
			return nil, err
		}
	case KindAPIKey:
		if err := sealAPIKey(e, in, dek, dekID, path, existing); err != nil {
			return nil, err
		}
	case KindIdentity:
		if err := sealIdentity(e, in, dek, dekID, path, existing); err != nil {
			return nil, err
		}
	case KindSecureNote:
		if err := sealSecureNote(e, in, dek, dekID, path, existing); err != nil {
			return nil, err
		}
	}
	return e, nil
}

func sealOrKeep(dek DEK, plaintext, dekID, path, field string, prior *SealedField) (*SealedField, error) {
	if plaintext != "" {
		return sealField(dek, plaintext, dekID, path, field)
	}
	// Keep the prior ciphertext as-is: path and dek_id are unchanged on a normal
	// Put, so the AAD still verifies. Returning the same pointer is fine — the
	// document is re-serialized immediately.
	return prior, nil
}

func putSecret(m map[string]*SealedField, key string, f *SealedField) {
	if f == nil {
		return
	}
	m[key] = f
}

func sealPassword(e *Entry, in EntryInput, dek DEK, dekID, path string, existing *Entry) error {
	e.Account = strings.TrimSpace(in.Account)
	e.URL = strings.TrimSpace(in.URL)
	var priorSecret, priorTOTP *SealedField
	var prior map[string]*SealedField
	if existing != nil {
		priorSecret, priorTOTP = existing.Secret, existing.TOTP
		prior = existing.Secrets
	}
	secret, err := sealOrKeep(dek, in.Secret, dekID, path, FieldSecret, priorSecret)
	if err != nil {
		return err
	}
	if secret == nil {
		return ErrSecretRequired
	}
	totp, err := sealOrKeep(dek, in.TOTP, dekID, path, FieldTOTP, priorTOTP)
	if err != nil {
		return err
	}
	e.Secret = secret
	e.TOTP = totp
	// The password kind keeps its legacy top-level slots, so Secrets holds only
	// the custom fields here.
	secrets := map[string]*SealedField{}
	if err := sealCustomFields(e, in, dek, dekID, path, prior, secrets); err != nil {
		return err
	}
	if len(secrets) > 0 {
		e.Secrets = secrets
	}
	return nil
}

func sealCard(e *Entry, in EntryInput, dek DEK, dekID, path string, existing *Entry) error {
	e.Cardholder = strings.TrimSpace(in.Cardholder)
	e.Brand = strings.TrimSpace(in.Brand)
	e.ExpMonth = strings.TrimSpace(in.ExpMonth)
	e.ExpYear = strings.TrimSpace(in.ExpYear)
	secrets := map[string]*SealedField{}
	var prior map[string]*SealedField
	if existing != nil {
		prior = existing.Secrets
		if e.Last4 == "" {
			e.Last4 = existing.Last4
		}
	}
	number, err := sealOrKeep(dek, in.Number, dekID, path, FieldNumber, prior[FieldNumber])
	if err != nil {
		return err
	}
	if number == nil {
		return ErrCardNumberRequired
	}
	putSecret(secrets, FieldNumber, number)
	if in.Number != "" {
		e.Last4 = last4Digits(in.Number)
	}
	cvv, err := sealOrKeep(dek, in.CVV, dekID, path, FieldCVV, prior[FieldCVV])
	if err != nil {
		return err
	}
	putSecret(secrets, FieldCVV, cvv)
	pin, err := sealOrKeep(dek, in.PIN, dekID, path, FieldPIN, prior[FieldPIN])
	if err != nil {
		return err
	}
	putSecret(secrets, FieldPIN, pin)
	if err := sealCustomFields(e, in, dek, dekID, path, prior, secrets); err != nil {
		return err
	}
	e.Secrets = secrets
	return nil
}

func sealAPIKey(e *Entry, in EntryInput, dek DEK, dekID, path string, existing *Entry) error {
	e.Platform = strings.TrimSpace(in.Platform)
	e.AccountIdentifier = strings.TrimSpace(in.AccountIdentifier)
	e.WorkspaceIdentifier = strings.TrimSpace(in.WorkspaceIdentifier)
	secrets := map[string]*SealedField{}
	var prior map[string]*SealedField
	if existing != nil {
		prior = existing.Secrets
	}
	apiKey, err := sealOrKeep(dek, in.APIKey, dekID, path, FieldAPIKey, prior[FieldAPIKey])
	if err != nil {
		return err
	}
	if apiKey == nil {
		return ErrAPIKeyRequired
	}
	putSecret(secrets, FieldAPIKey, apiKey)
	if err := sealCustomFields(e, in, dek, dekID, path, prior, secrets); err != nil {
		return err
	}
	e.Secrets = secrets
	return nil
}

func sealIdentity(e *Entry, in EntryInput, dek DEK, dekID, path string, existing *Entry) error {
	secrets := map[string]*SealedField{}
	var prior map[string]*SealedField
	if existing != nil {
		prior = existing.Secrets
	}
	personalID, err := sealOrKeep(dek, in.PersonalID, dekID, path, FieldPersonalID, prior[FieldPersonalID])
	if err != nil {
		return err
	}
	putSecret(secrets, FieldPersonalID, personalID)
	socialSecurityNumber, err := sealOrKeep(dek, in.SocialSecurityNumber, dekID, path, FieldSocialSecurityNumber, prior[FieldSocialSecurityNumber])
	if err != nil {
		return err
	}
	putSecret(secrets, FieldSocialSecurityNumber, socialSecurityNumber)
	if err := sealCustomFields(e, in, dek, dekID, path, prior, secrets); err != nil {
		return err
	}
	if len(secrets) > 0 {
		e.Secrets = secrets
	}
	return nil
}

func sealSSHKey(e *Entry, in EntryInput, dek DEK, dekID, path string, existing *Entry) error {
	if err := prepareSSHKey(&in, existing); err != nil {
		return err
	}
	e.KeyFormat = in.KeyFormat
	e.KeyType = in.KeyType
	e.Fingerprint = in.Fingerprint
	e.PublicKey = in.PublicKey
	e.PublicFilename = in.PublicFilename
	e.PrivateFilename = in.PrivateFilename
	e.PrivateEncoding = in.PrivateEncoding
	secrets := map[string]*SealedField{}
	var prior map[string]*SealedField
	if existing != nil {
		prior = existing.Secrets
	}
	priv, err := sealOrKeep(dek, in.PrivateKey, dekID, path, FieldPrivateKey, prior[FieldPrivateKey])
	if err != nil {
		return err
	}
	if priv == nil {
		return ErrPrivateKeyRequired
	}
	putSecret(secrets, FieldPrivateKey, priv)
	pass, err := sealOrKeep(dek, in.Passphrase, dekID, path, FieldPassphrase, prior[FieldPassphrase])
	if err != nil {
		return err
	}
	putSecret(secrets, FieldPassphrase, pass)
	if err := sealCustomFields(e, in, dek, dekID, path, prior, secrets); err != nil {
		return err
	}
	e.Secrets = secrets
	return nil
}

// sealCustomFields seals the user-named fields into secrets and records them on
// the entry. Every kind may carry these, not just secure notes.
//
// It writes into the caller's map rather than replacing e.Secrets, and is
// called *after* the fixed slots are filled, so a custom key that slipped past
// validation still cannot clobber a card's real PAN.
func sealCustomFields(e *Entry, in EntryInput, dek DEK, dekID, path string, prior map[string]*SealedField, secrets map[string]*SealedField) error {
	if len(in.Fields) == 0 {
		if !in.FieldsSet {
			return nil
		}
		e.Fields = []CustomField{}
		return nil
	}
	fields := make([]CustomField, 0, len(in.Fields))
	for _, f := range in.Fields {
		key := strings.TrimSpace(f.Key)
		cf := CustomField{Key: key, Secret: f.Secret}
		if f.Secret {
			sealed, err := sealOrKeep(dek, f.Value, dekID, path, key, prior[key])
			if err != nil {
				return err
			}
			if sealed == nil {
				return fmt.Errorf("secret field %q is required", key)
			}
			putSecret(secrets, key, sealed)
		} else {
			cf.Value = f.Value
		}
		fields = append(fields, cf)
	}
	e.Fields = fields
	return nil
}

func sealSecureNote(e *Entry, in EntryInput, dek DEK, dekID, path string, existing *Entry) error {
	var prior map[string]*SealedField
	if existing != nil {
		prior = existing.Secrets
	}
	secrets := map[string]*SealedField{}
	if err := sealCustomFields(e, in, dek, dekID, path, prior, secrets); err != nil {
		return err
	}
	// A note whose fields are all non-secret has nothing sealed; leave Secrets
	// nil rather than serializing an empty object.
	if len(secrets) > 0 {
		e.Secrets = secrets
	}
	return nil
}

// RevealField opens only the requested slot, preserving the original field AAD.
func (e *Entry) RevealField(dek DEK, path, field string) (string, error) {
	sealed := e.sealedField(field)
	if sealed == nil {
		return "", ErrFieldNotFound
	}
	return openField(dek, sealed, e.DEKID, path, field)
}

func (e *Entry) sealedField(field string) *SealedField {
	var sealed *SealedField
	switch field {
	case FieldSecret:
		sealed = e.Secret
	case FieldTOTP:
		sealed = e.TOTP
	}
	if f := e.Secrets[field]; f != nil {
		sealed = f
	}
	return sealed
}

// RevealAll decrypts every sealed field on the entry. The returned map uses the
// logical field names (password kind: "secret"/"totp"; others: secrets keys).
func (e *Entry) RevealAll(dek DEK, path string) (map[string]string, error) {
	out := map[string]string{}
	if e.Secret != nil {
		v, err := openField(dek, e.Secret, e.DEKID, path, FieldSecret)
		if err != nil {
			return nil, err
		}
		out[FieldSecret] = v
	}
	if e.TOTP != nil {
		v, err := openField(dek, e.TOTP, e.DEKID, path, FieldTOTP)
		if err != nil {
			return nil, err
		}
		out[FieldTOTP] = v
	}
	for name, f := range e.Secrets {
		v, err := openField(dek, f, e.DEKID, path, name)
		if err != nil {
			return nil, err
		}
		out[name] = v
	}
	return out, nil
}

// Reveal decrypts the entry's secret fields. Kept for the password-shaped API:
// returns the login password and TOTP (empty for other kinds).
func (e *Entry) Reveal(dek DEK, path string) (secret, totp string, err error) {
	all, err := e.RevealAll(dek, path)
	if err != nil {
		return "", "", err
	}
	return all[FieldSecret], all[FieldTOTP], nil
}

// Reseal re-encrypts the entry's fields under a different data key, preserving
// the plaintext metadata. Used by data-key rotation.
func (e *Entry) Reseal(oldDEK, newDEK DEK, newDEKID, path string, now time.Time) (*Entry, error) {
	plain, err := e.RevealAll(oldDEK, path)
	if err != nil {
		return nil, err
	}
	in := EntryInput{
		Kind:                 NormalizeKind(e.Kind),
		Name:                 e.Name,
		Tags:                 e.Tags,
		Notes:                e.Notes,
		Account:              e.Account,
		URL:                  e.URL,
		Secret:               plain[FieldSecret],
		TOTP:                 plain[FieldTOTP],
		Cardholder:           e.Cardholder,
		Brand:                e.Brand,
		ExpMonth:             e.ExpMonth,
		ExpYear:              e.ExpYear,
		Number:               plain[FieldNumber],
		CVV:                  plain[FieldCVV],
		PIN:                  plain[FieldPIN],
		KeyFormat:            e.KeyFormat,
		KeyType:              e.KeyType,
		Fingerprint:          e.Fingerprint,
		PublicKey:            e.PublicKey,
		PublicFilename:       e.PublicFilename,
		PrivateFilename:      e.PrivateFilename,
		PrivateEncoding:      e.PrivateEncoding,
		PrivateKey:           plain[FieldPrivateKey],
		Passphrase:           plain[FieldPassphrase],
		Platform:             e.Platform,
		AccountIdentifier:    e.AccountIdentifier,
		WorkspaceIdentifier:  e.WorkspaceIdentifier,
		APIKey:               plain[FieldAPIKey],
		PersonalID:           plain[FieldPersonalID],
		SocialSecurityNumber: plain[FieldSocialSecurityNumber],
	}
	// Every kind can carry custom fields, so this must not be scoped to secure
	// notes: skipping it would silently drop a card's custom secrets on rotation.
	if len(e.Fields) > 0 {
		in.Fields = make([]FieldInput, 0, len(e.Fields))
		for _, f := range e.Fields {
			fi := FieldInput(f)
			if f.Secret {
				fi.Value = plain[f.Key]
			}
			in.Fields = append(in.Fields, fi)
		}
	}
	resealed, err := BuildEntry(in, newDEK, newDEKID, path, now, e.CreatedAt, nil)
	if err != nil {
		return nil, err
	}
	// Rotation changes ciphertext, not the logical entry or its edit timestamp.
	resealed.ID = e.ID
	resealed.UpdatedAt = e.UpdatedAt
	return resealed, nil
}

// Summary is the secret-free view of an entry: safe to list, to search, and to
// hand to the agent while the book is locked.
type Summary struct {
	EntryID       string   `json:"entry_id,omitempty"`
	SourceVersion string   `json:"source_version"`
	Path          string   `json:"path"`
	Kind          string   `json:"kind"`
	Name          string   `json:"name,omitempty"`
	Account       string   `json:"account,omitempty"`
	URL           string   `json:"url,omitempty"`
	Notes         string   `json:"notes,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	HasTOTP       bool     `json:"has_totp"`
	UpdatedAt     string   `json:"updated_at,omitempty"`

	// Card
	Cardholder string `json:"cardholder,omitempty"`
	Brand      string `json:"brand,omitempty"`
	ExpMonth   string `json:"exp_month,omitempty"`
	ExpYear    string `json:"exp_year,omitempty"`
	Last4      string `json:"last4,omitempty"`
	HasCVV     bool   `json:"has_cvv,omitempty"`
	HasPIN     bool   `json:"has_pin,omitempty"`

	// Key file (kind ssh_key)
	KeyFormat       string `json:"key_format,omitempty"`
	KeyType         string `json:"key_type,omitempty"`
	Fingerprint     string `json:"fingerprint,omitempty"`
	PublicKey       string `json:"public_key,omitempty"`
	PublicFilename  string `json:"public_filename,omitempty"`
	PrivateFilename string `json:"private_filename,omitempty"`
	PrivateEncoding string `json:"private_encoding,omitempty"`
	HasPassphrase   bool   `json:"has_passphrase,omitempty"`

	// API key
	Platform            string `json:"platform,omitempty"`
	AccountIdentifier   string `json:"account_identifier,omitempty"`
	WorkspaceIdentifier string `json:"workspace_identifier,omitempty"`

	// Secure note: non-secret field values plus which keys are sealed.
	Fields       []CustomField `json:"fields,omitempty"`
	SecretFields []string      `json:"secret_fields,omitempty"`
}

// Summarize returns the entry without any secret material.
func (e *Entry) Summarize(path string) Summary {
	kind := NormalizeKind(e.Kind)
	sum := Summary{
		EntryID: e.ID, SourceVersion: EntryVersion(e),
		Path: path, Kind: kind, Name: e.Name, Account: e.Account, URL: e.URL,
		Notes: e.Notes, Tags: e.Tags, HasTOTP: e.TOTP != nil, UpdatedAt: e.UpdatedAt,
		Cardholder: e.Cardholder, Brand: e.Brand, ExpMonth: e.ExpMonth, ExpYear: e.ExpYear,
		Last4: e.Last4, KeyFormat: e.KeyFormat, KeyType: e.KeyType, Fingerprint: e.Fingerprint,
		PublicKey: e.PublicKey, PublicFilename: e.PublicFilename, PrivateFilename: e.PrivateFilename,
		PrivateEncoding: e.PrivateEncoding,
		Platform:        e.Platform, AccountIdentifier: e.AccountIdentifier, WorkspaceIdentifier: e.WorkspaceIdentifier,
	}
	if e.Secrets != nil {
		sum.HasCVV = e.Secrets[FieldCVV] != nil
		sum.HasPIN = e.Secrets[FieldPIN] != nil
		sum.HasPassphrase = e.Secrets[FieldPassphrase] != nil
	}
	seen := map[string]bool{}
	if e.Secret != nil {
		seen[FieldSecret] = true
	}
	if e.TOTP != nil {
		seen[FieldTOTP] = true
	}
	for name, field := range e.Secrets {
		if field != nil {
			seen[name] = true
		}
	}
	for name := range seen {
		sum.SecretFields = append(sum.SecretFields, name)
	}
	sort.Strings(sum.SecretFields)
	if len(e.Fields) > 0 {
		// Copy so a caller cannot mutate the stored entry through the summary.
		sum.Fields = make([]CustomField, len(e.Fields))
		copy(sum.Fields, e.Fields)
	}
	return sum
}

// ParseEntry decodes a stored entry document.
func ParseEntry(data []byte) (*Entry, error) {
	var e Entry
	if err := json.Unmarshal(data, &e); err != nil {
		return nil, ErrCorruptEntry
	}
	if e.V != entryVersion || e.DEKID == "" {
		return nil, ErrCorruptEntry
	}
	if e.Kind == "" {
		e.Kind = KindPassword
	}
	return &e, nil
}

var slugUnsafe = regexp.MustCompile(`[^a-z0-9]+`)

// EntryPath builds the document path for a new entry.
//
// A random suffix is always appended rather than relying on the name being
// unique: two "gmail" entries are entirely legitimate (work and personal), and
// silently overwriting the first would destroy a credential.
//
// The path carries no file extension on purpose — GhostVault resolves a
// document's format from its extension before its MIME type, so a leaf like
// "gmail.com" would be read as a ".com" file and misclassified.
func EntryPath(name, account string) string {
	base := slugify(name)
	if base == "" {
		base = slugify(account)
	}
	if base == "" {
		base = "entry"
	}
	if len(base) > 48 {
		base = base[:48]
	}
	return vaultcrypto.EntryPrefix + base + "-" + strings.ToLower(uuid.NewString()[:8])
}

// EntryPathFor picks a slug base from the kind's most identifying plaintext field.
func EntryPathFor(in EntryInput) string {
	switch NormalizeKind(in.Kind) {
	case KindCard:
		label := in.Name
		if label == "" {
			label = in.Cardholder
		}
		if label == "" && in.Brand != "" {
			label = in.Brand + "-card"
		}
		return EntryPath(label, "")
	case KindSSHKey:
		label := in.Name
		if label == "" {
			label = in.Fingerprint
		}
		if label == "" {
			label = "ssh-key"
		}
		return EntryPath(label, "")
	case KindSecureNote:
		return EntryPath(in.Name, "")
	case KindAPIKey:
		label := in.Name
		if strings.TrimSpace(label) == "" {
			label = in.Platform
		}
		return EntryPath(label, "api-key")
	case KindIdentity:
		return EntryPath(in.Name, "identity")
	default:
		return EntryPath(in.Name, in.Account)
	}
}

func slugify(s string) string {
	return strings.Trim(slugUnsafe.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-"), "-")
}

// ValidateEntryPath rejects paths that escape the entry namespace, so a caller
// cannot overwrite the keyring by passing its path as an entry.
func ValidateEntryPath(path string) error {
	p := strings.TrimPrefix(strings.TrimSpace(path), "/")
	if !strings.HasPrefix(p, vaultcrypto.EntryPrefix) {
		return fmt.Errorf("entry path must start with %q", vaultcrypto.EntryPrefix)
	}
	if strings.Contains(p, "..") {
		return errors.New("entry path must not contain '..'")
	}
	if vaultcrypto.IsInternalPath(p) {
		return errors.New("entry path must not target password book internals")
	}
	if strings.HasSuffix(p, "/") || p == vaultcrypto.EntryPrefix {
		return errors.New("entry path must name a document")
	}
	return nil
}
