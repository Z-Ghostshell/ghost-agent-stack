package passwordbook

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

var ErrEntryNotFound = errors.New("password entry not found")

// ErrPassphraseTooShort applies only when choosing a new master passphrase.
// Existing keyrings retain their original unlock and rewrapping compatibility.
var ErrPassphraseTooShort = errors.New("passphrase must be at least 12 characters")

func validateNewPassphrase(secret string) error {
	if secret == "" {
		return vaultcrypto.ErrPasswordRequired
	}
	if utf8.RuneCountInString(secret) < 12 {
		return ErrPassphraseTooShort
	}
	// Preserve the existing Unicode digit and punctuation/symbol requirements;
	// do not change the shared crypto policy or apply this to existing secrets.
	return vaultcrypto.ValidateKeyringPassphrase(secret)
}

// Recovery wrap formats, recorded in the keyring's public metadata so the UI can
// tell an up-to-date book from one still holding the original dash-grouped code.
const (
	RecoveryFormatBIP39 = "bip39"
	RecoveryFormatCode  = "code"
)

// recoveryFormatFromMetadata reads the wrap format. Books written before the
// marker existed report the legacy format, which is exactly what they are.
func recoveryFormatFromMetadata(md map[string]any) string {
	book, _ := md["password_book"].(map[string]any)
	if f, ok := book["recovery_format"].(string); ok && f != "" {
		return f
	}
	return RecoveryFormatCode
}

// keyringPublicMetadata is the non-sensitive descriptor stored alongside the
// envelope. Readable without unlocking, so it must never carry anything derived
// from the passphrase or the data keys.
func keyringPublicMetadata(keyrings ...*Keyring) map[string]any {
	metadata := map[string]any{
		"password_book": map[string]any{
			"v":               1,
			"recovery_format": RecoveryFormatBIP39,
		},
	}
	if len(keyrings) > 0 && keyrings[0] != nil {
		metadata["password_book"].(map[string]any)["book_id"] = keyrings[0].BookID
		metadata["password_book"].(map[string]any)["sharing_key_id"] = keyrings[0].SharingKeyID
	}
	return metadata
}

// Service is the password book's operations, bound to one agent.
type Service struct {
	Client   *Client
	Sessions *Sessions
	AgentID  string
	now      func() time.Time
}

// NewService binds a client and the shared session store to one agent.
func NewService(c *Client, s *Sessions, agentID string) *Service {
	return &Service{Client: c, Sessions: s, AgentID: agentID, now: time.Now}
}

func (s *Service) key(ctx context.Context) (Key, error) {
	cid, err := s.Client.CollectionID(ctx)
	if err != nil {
		return Key{}, err
	}
	identity, _ := IdentityFromContext(ctx)
	return Key{AgentID: s.AgentID, TenantID: s.Client.TenantID, CollectionID: cid,
		PrincipalID: identity.PrincipalID, SessionID: identity.SessionID}, nil
}

// Status reports whether the book exists and whether it is currently unlocked.
// Polling this never extends an unlock window.
type Status struct {
	Initialized bool      `json:"initialized"`
	Unlocked    bool      `json:"unlocked"`
	ExpiresAt   time.Time `json:"expires_at,omitzero"`
	Collection  string    `json:"collection"`
	// RecoveryFormat is "bip39" for books whose recovery wrap is a 24-word
	// phrase, or "code" for the original dash-grouped code. Read from public
	// metadata, so it needs no unlock. Lets the UI offer an upgrade without
	// guessing.
	RecoveryFormat string `json:"recovery_format,omitempty"`
}

func (s *Service) Status(ctx context.Context) (*Status, error) {
	k, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	md, exists, err := s.Client.ReadMetadata(ctx, vaultcrypto.KeyringPath)
	if err != nil {
		return nil, err
	}
	unlocked, expiresAt := s.Sessions.Status(k)
	format := ""
	if exists {
		format = recoveryFormatFromMetadata(md)
	}
	return &Status{
		Initialized:    exists,
		Unlocked:       unlocked,
		ExpiresAt:      expiresAt,
		Collection:     s.Client.Collection,
		RecoveryFormat: format,
	}, nil
}

// InitResult carries the recovery phrase, which is shown once and never stored
// in retrievable form.
type InitResult struct {
	RecoveryPhrase string    `json:"recovery_phrase"`
	ExpiresAt      time.Time `json:"expires_at"`
}

// Init creates the book: one fresh data key, wrapped twice — once under the
// passphrase and once under a generated recovery phrase. Leaves the book
// unlocked so the user can add entries immediately.
func (s *Service) init(ctx context.Context, passphrase string) (*InitResult, error) {
	if err := validateNewPassphrase(passphrase); err != nil {
		return nil, err
	}
	if _, exists, err := s.Client.ReadMetadata(ctx, vaultcrypto.KeyringPath); err != nil {
		return nil, err
	} else if exists {
		return nil, ErrAlreadyExists
	}

	kr, err := NewKeyring(s.now())
	if err != nil {
		return nil, err
	}
	defer kr.Zero()
	phrase, err := NewRecoveryPhrase()
	if err != nil {
		return nil, err
	}
	if err := s.writeKeyring(ctx, kr, passphrase, phrase); err != nil {
		return nil, err
	}

	k, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	expires, err := s.publishKeys(ctx, k, kr)
	if err != nil {
		return nil, err
	}
	slog.Info("passwordbook: initialized", "agent_id", s.AgentID, "collection", s.Client.Collection)
	return &InitResult{RecoveryPhrase: phrase, ExpiresAt: expires}, nil
}

// writeKeyring seals the keyring under both secrets and stores both blobs.
//
// INVARIANT: both wraps must always describe the *same* keyring. A write that
// updates one and not the other leaves the stale wrap decrypting to data keys no
// entry uses — the book still opens, then every read fails. The only sanctioned
// exception is the transient mid-rotation write in RotateDEK, where both keys
// are still live.
//
// The passphrase wrap is written last: if the recovery wrap fails, the book is
// left in its previous consistent state rather than reachable only by a phrase
// the user has not been shown yet.
func (s *Service) writeKeyring(ctx context.Context, kr *Keyring, passphrase, recoveryPhrase string) error {
	// Commit ordinary book wraps before provisioning optional sharing material.
	// A failed initialization must never orphan a private key under a lost DEK.
	if err := s.writeKeyringWraps(ctx, kr, passphrase, recoveryPhrase); err != nil {
		return err
	}
	oldBook, oldKey := kr.BookID, kr.SharingKeyID
	if err := s.ensureSharingPrivate(ctx, kr); err != nil {
		return nil
	}
	if oldBook != kr.BookID || oldKey != kr.SharingKeyID {
		// Failure leaves sharing unready (public sentinel mismatch), but the
		// already committed ordinary book and recovery phrase remain usable.
		_ = s.writeKeyringWraps(ctx, kr, passphrase, recoveryPhrase)
	}
	return nil
}

func (s *Service) writeKeyringWraps(ctx context.Context, kr *Keyring, passphrase, recoveryPhrase string) error {
	if err := s.checkAttempt(ctx); err != nil {
		return err
	}
	if recoveryPhrase != "" {
		sealed, err := kr.Seal(NormalizeRecoveryPhrase(recoveryPhrase))
		if err != nil {
			return err
		}
		if err := s.checkAttempt(ctx); err != nil {
			return err
		}
		if err := s.Client.WriteEncrypted(ctx, vaultcrypto.RecoveryPath, sealed.Ciphertext, sealed.Envelope, keyringPublicMetadata(kr)); err != nil {
			return fmt.Errorf("write recovery keyring: %w", err)
		}
	}
	sealed, err := kr.Seal(passphrase)
	if err != nil {
		return err
	}
	if err := s.checkAttempt(ctx); err != nil {
		return err
	}
	if err := s.Client.WriteEncrypted(ctx, vaultcrypto.KeyringPath, sealed.Ciphertext, sealed.Envelope, keyringPublicMetadata(kr)); err != nil {
		return fmt.Errorf("write keyring: %w", err)
	}
	return nil
}

// openKeyring loads and decrypts a keyring blob from the given path.
func (s *Service) openKeyring(ctx context.Context, path, secret string) (*Keyring, error) {
	md, ok, err := s.Client.ReadMetadata(ctx, path)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotInitialized
	}
	env, err := vaultcrypto.EnvelopeFromMetadata(md)
	if err != nil {
		return nil, ErrCorruptKeyring
	}
	data, ok, err := s.Client.ReadRaw(ctx, path)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotInitialized
	}
	return OpenKeyring(data, env, secret)
}

// Unlock opens the book with a passphrase or a recovery phrase and caches its
// data keys for the session TTL.
//
// A recovery phrase is accepted in either format: a 24-word BIP-39 mnemonic, or
// the original dash-grouped code for books that predate the phrase. Books are
// only migrated when their passphrase next changes, so both must keep working.
func (s *Service) unlock(ctx context.Context, passphrase, recoveryPhrase string) (time.Time, error) {
	path, secret := vaultcrypto.KeyringPath, passphrase
	if passphrase == "" && recoveryPhrase != "" {
		path = vaultcrypto.RecoveryPath
		secret = normalizeRecoverySecret(recoveryPhrase)
	}
	if secret == "" {
		return time.Time{}, vaultcrypto.ErrPasswordRequired
	}
	kr, err := s.openKeyring(ctx, path, secret)
	if err != nil {
		return time.Time{}, err
	}
	// Legacy books acquire one persistent instance ID under a verified unlock.
	// A prior upgrade through the other wrap is recovered from the authenticated
	// private document, never regenerated on a failed lookup.
	defer kr.Zero()
	identity, human := IdentityFromContext(ctx)
	if human && identity.PrincipalID != "" && (kr.BookID == "" || kr.SharingKeyID == "") {
		body, lookupErr := s.readSharingPrivate(ctx, kr.DEKs)
		if lookupErr != nil {
			// Sharing damage does not revoke a verified ordinary book unlock.
			return s.publishKeysForUnlock(ctx, kr)
		}
		if kr.BookID == "" {
			if body != nil {
				kr.BookID = body.BookID
			} else {
				kr.BookID = uuid.NewString()
			}
		}
		if err := s.ensureSharingPrivate(ctx, kr); err != nil {
			return s.publishKeysForUnlock(ctx, kr)
		}
		sealed, sealErr := kr.Seal(secret)
		if sealErr != nil {
			return s.publishKeysForUnlock(ctx, kr)
		}
		if err := s.checkAttempt(ctx); err != nil {
			return time.Time{}, err
		}
		metadata := keyringPublicMetadata(kr)
		previous, exists, readErr := s.Client.ReadMetadata(ctx, path)
		if readErr != nil || !exists {
			return s.publishKeysForUnlock(ctx, kr)
		}
		metadata["password_book"].(map[string]any)["recovery_format"] = recoveryFormatFromMetadata(previous)
		if err := s.Client.WriteEncrypted(ctx, path, sealed.Ciphertext, sealed.Envelope, metadata); err != nil {
			return s.publishKeysForUnlock(ctx, kr)
		}
	}
	k, err := s.key(ctx)
	if err != nil {
		return time.Time{}, err
	}
	expires, err := s.publishKeys(ctx, k, kr)
	if err != nil {
		return time.Time{}, err
	}
	slog.Info("passwordbook: unlocked", "agent_id", s.AgentID, "collection", s.Client.Collection,
		"via", map[bool]string{true: "recovery_phrase", false: "passphrase"}[path == vaultcrypto.RecoveryPath])
	return expires, nil
}

// normalizeRecoverySecret prepares a user-supplied recovery secret for use as a
// decryption key, in whichever format the book was written with.
//
// A 24-word phrase normalizes to lowercase words; a legacy code normalizes to
// uppercase with dashes stripped. Applying the wrong one silently yields the
// wrong key, so the format is detected from the input rather than assumed:
// anything containing a space is a phrase.
func normalizeRecoverySecret(secret string) string {
	if strings.ContainsAny(strings.TrimSpace(secret), " \t\n") {
		return NormalizeRecoveryPhrase(secret)
	}
	return legacyNormalizeRecoveryCode(secret)
}

// legacyNormalizeRecoveryCode normalizes a pre-BIP-39 recovery code. Retained
// so books issued before the phrase can still be opened.
func legacyNormalizeRecoveryCode(code string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
}

// Lock relocks the book immediately.
func (s *Service) Lock(ctx context.Context) (bool, error) {
	k, err := s.key(ctx)
	if err != nil {
		return false, err
	}
	locked := s.Sessions.Lock(k)
	if locked {
		slog.Info("passwordbook: locked", "agent_id", s.AgentID, "collection", s.Client.Collection)
	}
	return locked, nil
}

// session returns the live unlock session, sliding its expiry.
func (s *Service) session(ctx context.Context) (*Session, error) {
	k, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	sess, ok := s.Sessions.Get(k)
	if !ok {
		return nil, ErrLocked
	}
	return sess, nil
}

// List returns every entry's non-secret fields. Works while locked: knowing
// *which* accounts exist requires no key, and only revealing a secret does.
func (s *Service) List(ctx context.Context) ([]Summary, error) {
	stored, err := s.Client.ListEntries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Summary, 0, len(stored))
	for _, se := range stored {
		out = append(out, se.Entry.Summarize(se.Path))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// Get returns one entry's non-secret fields. Also works while locked.
func (s *Service) Get(ctx context.Context, path string) (*Summary, error) {
	e, err := s.Client.ReadEntry(ctx, path)
	if err != nil {
		return nil, err
	}
	sum := e.Summarize(path)
	return &sum, nil
}

// Find locates entries by a case-insensitive substring of searchable plaintext
// fields. Used to resolve a human reference like "my gmail" to a path.
func (s *Service) Find(ctx context.Context, query string) ([]Summary, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	if query == "" {
		return all, nil
	}
	var out []Summary
	for _, sum := range all {
		if summaryMatches(sum, query) {
			out = append(out, sum)
		}
	}
	return out, nil
}

func summaryMatches(sum Summary, query string) bool {
	fields := []string{
		sum.Name, sum.Account, sum.URL, sum.Path, sum.Notes,
		sum.Cardholder, sum.Brand, sum.Last4, sum.KeyFormat, sum.KeyType, sum.Fingerprint, sum.PublicKey,
		sum.PublicFilename, sum.PrivateFilename,
		sum.Platform, sum.AccountIdentifier, sum.WorkspaceIdentifier,
	}
	for _, field := range fields {
		if containsFold(field, query) {
			return true
		}
	}
	for _, f := range sum.Fields {
		if containsFold(f.Key, query) || (!f.Secret && containsFold(f.Value, query)) {
			return true
		}
	}
	for _, tag := range sum.Tags {
		if containsFold(tag, query) {
			return true
		}
	}
	return false
}

// containsFold reports a case-insensitive substring match.
func containsFold(haystack, needle string) bool {
	return strings.Contains(strings.ToLower(haystack), strings.ToLower(needle))
}

// Revealed is a decrypted entry. Callers must not persist this.
//
// Password/TOTP keep their dedicated fields for older clients; Secrets carries
// every sealed value by field name (including secret/totp for password entries).
type Revealed struct {
	Summary
	Password   string            `json:"password,omitempty"`
	TOTP       string            `json:"totp,omitempty"`
	Number     string            `json:"number,omitempty"`
	CVV        string            `json:"cvv,omitempty"`
	PIN        string            `json:"pin,omitempty"`
	PrivateKey string            `json:"private_key,omitempty"`
	Passphrase string            `json:"passphrase,omitempty"`
	APIKey     string            `json:"api_key,omitempty"`
	Secrets    map[string]string `json:"secrets,omitempty"`
}

// Reveal decrypts an entry's secrets. Requires an unlocked book.
func (s *Service) Reveal(ctx context.Context, path string) (*Revealed, error) {
	sess, err := s.session(ctx)
	if err != nil {
		return nil, err
	}
	defer sess.Release()
	e, err := s.Client.ReadEntry(ctx, path)
	if err != nil {
		return nil, err
	}
	dek, ok := sess.DEKFor(e.DEKID)
	if !ok {
		// The entry names a key this session does not hold — e.g. it was written
		// under a data key that a later rotation pruned.
		return nil, ErrUnknownDEK
	}
	plain, err := e.RevealAll(dek, path)
	if err != nil {
		return nil, err
	}
	k, err := s.key(ctx)
	if err != nil || !s.Sessions.Valid(k, sess.Generation) {
		return nil, ErrLocked
	}
	// Deliberately logs the path but never the secret: enough for an audit trail,
	// nothing usable if the logs leak.
	slog.Info("passwordbook: reveal", "agent_id", s.AgentID, "path", path, "kind", NormalizeKind(e.Kind))
	rev := &Revealed{
		Summary:    e.Summarize(path),
		Password:   plain[FieldSecret],
		TOTP:       plain[FieldTOTP],
		Number:     plain[FieldNumber],
		CVV:        plain[FieldCVV],
		PIN:        plain[FieldPIN],
		PrivateKey: plain[FieldPrivateKey],
		Passphrase: plain[FieldPassphrase],
		APIKey:     plain[FieldAPIKey],
		Secrets:    plain,
	}
	return rev, nil
}

// Put creates or updates an entry. Requires an unlocked book. When path is empty
// a new path is derived from kind-specific identifying fields.
func (s *Service) put(ctx context.Context, path string, in EntryInput) (*Summary, error) {
	sess, err := s.session(ctx)
	if err != nil {
		return nil, err
	}
	defer sess.Release()
	dek, ok := sess.Active()
	if !ok {
		return nil, ErrCorruptKeyring
	}

	var existing *Entry
	createdAt := ""
	if path == "" {
		if err := in.Validate(); err != nil {
			return nil, err
		}
		path = EntryPathFor(in)
	} else {
		if existing, err = s.Client.ReadEntry(ctx, path); err == nil {
			createdAt = existing.CreatedAt
			if strings.TrimSpace(in.Kind) == "" {
				in.Kind = existing.Kind
			} else if NormalizeKind(in.Kind) != NormalizeKind(existing.Kind) {
				return nil, ErrKindImmutable
			}
		} else if !errors.Is(err, ErrEntryNotFound) {
			return nil, err
		}
		// Create-via-explicit-path still needs full secrets; update may omit them.
		if err := in.validate(existing != nil); err != nil {
			return nil, err
		}
	}

	e, err := BuildEntry(in, dek, sess.ActiveDEKID, path, s.now(), createdAt, existing)
	if err != nil {
		return nil, err
	}
	if err := s.checkAttempt(ctx); err != nil {
		return nil, err
	}
	if err := s.Client.WriteEntry(ctx, path, e); err != nil {
		return nil, err
	}
	sum := e.Summarize(path)
	return &sum, nil
}

// Delete removes an entry. Requires an unlocked book so a locked agent cannot
// destroy credentials it cannot read.
func (s *Service) delete(ctx context.Context, path string) error {
	sess, err := s.session(ctx)
	if err != nil {
		return err
	}
	defer sess.Release()
	if err := s.checkAttempt(ctx); err != nil {
		return err
	}
	if err := s.Client.DeleteEntry(ctx, path); err != nil {
		return err
	}
	s.pruneBundleMember(ctx, strings.TrimPrefix(strings.TrimSpace(path), "/"))
	return nil
}

// RotatePassphrase re-wraps the existing data keys under a new passphrase.
//
// Entries are untouched. The two keyring documents are separate writes, not a
// cross-document transaction. A new recovery phrase is issued because the old
// one still wraps the same keys and would otherwise remain a valid credential
// that the user believes they have rotated away from.
func (s *Service) rotatePassphrase(ctx context.Context, oldPassphrase, newPassphrase string) (*InitResult, error) {
	if err := validateNewPassphrase(newPassphrase); err != nil {
		return nil, err
	}
	kr, err := s.openKeyring(ctx, vaultcrypto.KeyringPath, oldPassphrase)
	if err != nil {
		return nil, err
	}
	defer kr.Zero()

	phrase, err := NewRecoveryPhrase()
	if err != nil {
		return nil, err
	}
	kr.RotatedAt = s.now().UTC().Format(time.RFC3339)
	if err := s.writeKeyring(ctx, kr, newPassphrase, phrase); err != nil {
		return nil, err
	}

	k, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	expires, err := s.publishKeys(ctx, k, kr)
	if err != nil {
		return nil, err
	}
	slog.Info("passwordbook: passphrase rotated", "agent_id", s.AgentID, "collection", s.Client.Collection)
	return &InitResult{RecoveryPhrase: phrase, ExpiresAt: expires}, nil
}

// ResetPassphrase sets a new passphrase using only the recovery phrase.
//
// This is the flow the recovery phrase exists for. Unlock alone is not enough:
// it opens the book but leaves the user with no passphrase they know, so every
// future session would need the phrase again — turning a one-time backup into a
// daily credential and steadily eroding the reason it was kept offline.
//
// Entries are untouched. Both keyring wraps are rewritten separately; callers
// must retain the new passphrase if a response is interrupted.
func (s *Service) resetPassphrase(ctx context.Context, recoveryPhrase, newPassphrase string) (*InitResult, error) {
	if err := validateNewPassphrase(newPassphrase); err != nil {
		return nil, err
	}
	normalized := normalizeRecoverySecret(recoveryPhrase)
	if normalized == "" {
		return nil, vaultcrypto.ErrPasswordRequired
	}
	// Check the phrase's own checksum before the Argon2id unwrap: deriving the
	// key costs ~0.4s and 256 MiB, and a mistyped word cannot possibly be right.
	// Only phrases are checkable this way — legacy codes carry no checksum.
	if strings.Contains(normalized, " ") {
		if err := ValidateRecoveryPhrase(normalized); err != nil {
			return nil, err
		}
	}

	kr, err := s.openKeyring(ctx, vaultcrypto.RecoveryPath, normalized)
	if err != nil {
		return nil, err
	}
	defer kr.Zero()

	// A fresh phrase is issued because the old one still wraps these same data
	// keys. Leaving it valid would mean a user who reset *because* they believed
	// the phrase was exposed has changed nothing.
	phrase, err := NewRecoveryPhrase()
	if err != nil {
		return nil, err
	}
	kr.RotatedAt = s.now().UTC().Format(time.RFC3339)
	if err := s.writeKeyring(ctx, kr, newPassphrase, phrase); err != nil {
		return nil, err
	}

	k, err := s.key(ctx)
	if err != nil {
		return nil, err
	}
	expires, err := s.publishKeys(ctx, k, kr)
	if err != nil {
		return nil, err
	}
	slog.Info("passwordbook: passphrase reset via recovery phrase",
		"agent_id", s.AgentID, "collection", s.Client.Collection)
	return &InitResult{RecoveryPhrase: phrase, ExpiresAt: expires}, nil
}

// RotateResult reports what a data-key rotation achieved.
type RotateResult struct {
	NewDEKID string   `json:"new_dek_id"`
	Rotated  int      `json:"rotated"`
	Failed   []string `json:"failed,omitempty"`
	Complete bool     `json:"complete"`
	// RecoveryPhrase is a freshly issued phrase, set only when the rotation
	// completed. The old phrase wraps the discarded data key and is now useless,
	// so the UI MUST show this one — a rotation that hides it silently strips the
	// user of their fallback.
	RecoveryPhrase string `json:"recovery_phrase,omitempty"`
}

// RotateDEK mints a new data key and re-encrypts every entry under it.
//
// This cannot be atomic: the vault has no cross-document transaction, so a book
// with N entries needs N writes. The design absorbs that instead of fighting it —
// the keyring keeps both keys while the migration runs and each entry records
// which key it uses, so an interruption leaves every entry readable and simply
// re-running the rotation finishes the job. The old key is dropped only once
// nothing references it.
func (s *Service) rotateDEK(ctx context.Context, passphrase string) (*RotateResult, error) {
	kr, err := s.openKeyring(ctx, vaultcrypto.KeyringPath, passphrase)
	if err != nil {
		return nil, err
	}
	defer kr.Zero()

	oldID := kr.ActiveDEKID
	newID, err := kr.AddDEK()
	if err != nil {
		return nil, err
	}
	newDEK, err := kr.Active()
	if err != nil {
		return nil, err
	}
	kr.RotatedAt = s.now().UTC().Format(time.RFC3339)

	// Publish both keys before touching any entry, so an entry written under the
	// new key is never orphaned by a keyring that does not know about it.
	if err := s.writeKeyringPassphraseOnly(ctx, kr, passphrase); err != nil {
		return nil, err
	}
	k, err := s.key(ctx)
	if err != nil {
		return nil, err
	}

	res := &RotateResult{NewDEKID: newID}
	stored, err := s.Client.ListEntries(ctx)
	if err != nil {
		return res, err
	}
	for _, se := range stored {
		if err := s.checkAttempt(ctx); err != nil {
			return res, err
		}
		if se.Entry.DEKID == newID {
			continue
		}
		oldDEK, ok := kr.DEKs[se.Entry.DEKID]
		if !ok {
			res.Failed = append(res.Failed, se.Path)
			continue
		}
		resealed, err := se.Entry.Reseal(oldDEK, newDEK, newID, se.Path, s.now())
		if err != nil {
			res.Failed = append(res.Failed, se.Path)
			continue
		}
		if err := s.checkAttempt(ctx); err != nil {
			return res, err
		}
		if err := s.Client.WriteEntry(ctx, se.Path, resealed); err != nil {
			res.Failed = append(res.Failed, se.Path)
			continue
		}
		res.Rotated++
	}

	// Infrastructure private keys must migrate before their old DEKs disappear.
	private, privateErr := s.readSharingPrivate(ctx, kr.DEKs)
	if privateErr != nil {
		return res, privateErr
	}
	if private != nil {
		if err := s.writeSharingPrivate(ctx, kr, private); err != nil {
			return res, err
		}
	}
	if len(res.Failed) == 0 {
		kr.PruneDEKs(newID)
		// Both wraps, not just the passphrase one. Pruning drops the old data key,
		// so a recovery wrap left describing it would still open the book and then
		// fail every read with ErrUnknownDEK — the fallback broken with no signal.
		// That requires a new phrase, since the old one cannot be re-derived.
		phrase, phraseErr := NewRecoveryPhrase()
		if phraseErr != nil {
			slog.Warn("passwordbook: could not mint recovery phrase for rotation", "error", phraseErr, "agent_id", s.AgentID)
		} else if err := s.writeKeyring(ctx, kr, passphrase, phrase); err != nil {
			// The book is fully migrated and readable by passphrase; the old key
			// and the previous recovery wrap linger. Re-running finishes the job.
			slog.Warn("passwordbook: could not finalize key rotation", "agent_id", s.AgentID)
		} else {
			res.Complete = true
			res.RecoveryPhrase = phrase
		}
	}
	if _, err := s.publishKeys(ctx, k, kr); err != nil {
		return res, err
	}
	slog.Info("passwordbook: data key rotated", "agent_id", s.AgentID,
		"rotated", res.Rotated, "failed", len(res.Failed), "complete", res.Complete, "from", oldID, "to", newID)
	return res, nil
}

// writeKeyringPassphraseOnly updates ONLY the passphrase wrap, deliberately
// leaving the recovery wrap stale.
//
// The passphrase wrap holds BOTH old and new keys during rotation. The stale
// recovery wrap does NOT contain the new key: after an interrupted partial
// migration, recovery alone cannot read migrated entries. Preserve the working
// passphrase until rotation completes and the replacement recovery is saved.
//
// It must never be the last write of an operation. Once the old key is pruned,
// a recovery wrap that still names it opens the book to a key nothing uses —
// the user's fallback silently stops working while appearing to succeed.
func (s *Service) writeKeyringPassphraseOnly(ctx context.Context, kr *Keyring, passphrase string) error {
	sealed, err := kr.Seal(passphrase)
	if err != nil {
		return err
	}
	if err := s.checkAttempt(ctx); err != nil {
		return err
	}
	return s.Client.WriteEncrypted(ctx, vaultcrypto.KeyringPath, sealed.Ciphertext, sealed.Envelope, keyringPublicMetadata(kr))
}
