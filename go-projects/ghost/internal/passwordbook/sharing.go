package passwordbook

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

const (
	MaxSharingSecretFields        = 100
	MaxSharingFieldPlaintextBytes = 262128
)

var ErrSharingSizeLimit = errors.New("password sharing size limit exceeded")

type SharingSessionReceipt struct {
	RuntimeID         string    `json:"runtime_id"`
	SessionGeneration string    `json:"session_generation"`
	ExpiresAt         time.Time `json:"expires_at"`
	TenantID          string    `json:"tenant_id"`
	CollectionID      string    `json:"collection_id"`
	BookID            string    `json:"book_id"`
}
type SharingPrepareRequest struct {
	Version     int                `json:"version"`
	CryptoSuite string             `json:"crypto_suite"`
	Source      SourceContext      `json:"source"`
	Recipients  []SharingRecipient `json:"recipients"`
}
type SharingPrepared struct {
	Version     int                     `json:"version"`
	CryptoSuite string                  `json:"crypto_suite"`
	Source      SourceContext           `json:"source"`
	Metadata    Summary                 `json:"metadata"`
	Fields      map[string]SharingField `json:"fields"`
	Envelopes   []SharingEnvelope       `json:"envelopes"`
	Session     SharingSessionReceipt   `json:"session"`
}
type SharingDecryptRequest struct {
	Version     int             `json:"version"`
	CryptoSuite string          `json:"crypto_suite"`
	Source      SourceContext   `json:"source"`
	Envelope    SharingEnvelope `json:"envelope"`
	Field       string          `json:"field"`
	Operation   string          `json:"operation"`
	SealedField SharingField    `json:"sealed_field"`
	ExpiresAt   *time.Time      `json:"expires_at"`
}
type SharingDecrypted struct {
	Field      string                `json:"field"`
	Value      string                `json:"value"`
	Code       string                `json:"code,omitempty"`
	ValidUntil *time.Time            `json:"valid_until,omitempty"`
	Period     int                   `json:"period,omitempty"`
	RevisionID string                `json:"revision_id"`
	Session    SharingSessionReceipt `json:"session"`
}

func (s *Sessions) unlockBookIfCurrent(k Key, expected uint64, deks map[string]DEK, active, bookID string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.current(k, s.now())
	if state == nil || expected == 0 || state.generation != expected {
		(&Session{DEKs: deks}).Release()
		return time.Time{}, false
	}
	expires := s.unlock(k, deks, active)
	s.m[k].session.BookID = bookID
	return expires, true
}
func (s *Sessions) sharingReceipt(k Key, generation uint64) (SharingSessionReceipt, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.current(k, s.now())
	if state == nil || state.session == nil || state.generation != generation || state.session.BookID == "" {
		return SharingSessionReceipt{}, false
	}
	return SharingSessionReceipt{s.runtimeID, strconv.FormatUint(generation, 10), state.expiresAt.UTC(), k.TenantID, k.CollectionID, state.session.BookID}, true
}
func (s *Service) ValidateSharingSession(ctx context.Context, receipt SharingSessionReceipt) (time.Time, error) {
	identity, ok := IdentityFromContext(ctx)
	if !ok || identity.PrincipalID == "" {
		return time.Time{}, ErrInvalidSharing
	}
	k, err := s.key(ctx)
	if err != nil {
		return time.Time{}, err
	}
	generation, err := strconv.ParseUint(receipt.SessionGeneration, 10, 64)
	if err != nil || generation == 0 || strconv.FormatUint(generation, 10) != receipt.SessionGeneration {
		return time.Time{}, ErrLocked
	}
	current, ok := s.Sessions.sharingReceipt(k, generation)
	if !ok || current.RuntimeID != receipt.RuntimeID || current.TenantID != receipt.TenantID || current.CollectionID != receipt.CollectionID || current.BookID != receipt.BookID || !s.now().Before(receipt.ExpiresAt) || receipt.ExpiresAt.After(current.ExpiresAt) {
		return time.Time{}, ErrLocked
	}
	info, err := s.SharingKeyInfo(ctx)
	if err != nil || !info.Ready || info.BookID != current.BookID {
		return time.Time{}, ErrLocked
	}
	if !s.Sessions.Valid(k, generation) {
		return time.Time{}, ErrLocked
	}
	// Validation never enlarges the deadline granted by this receipt, even if
	// an unrelated ordinary book operation slid the current idle window.
	return receipt.ExpiresAt, nil
}
func validSharingSource(source SourceContext, legacy bool) bool {
	for _, value := range []string{source.ID, source.OwnerID, source.TenantID, source.CollectionID, source.BookID, source.Path, source.RevisionID, source.SourceVersion} {
		if strings.TrimSpace(value) != value || value == "" || len(value) > 512 {
			return false
		}
	}
	return (source.EntryID != "" || legacy) && len(source.EntryID) <= 256 && ValidateEntryPath(source.Path) == nil
}
func validSharingRecipient(recipient SharingRecipient) bool {
	for _, value := range []string{recipient.KeyID, recipient.GrantID, recipient.RecipientID} {
		if value == "" || len(value) > 256 || strings.TrimSpace(value) != value {
			return false
		}
	}
	version, err := strconv.ParseUint(recipient.AuthorizationVersion, 10, 64)
	if err != nil || version == 0 || strconv.FormatUint(version, 10) != recipient.AuthorizationVersion {
		return false
	}
	_, err = sharingDecode(recipient.PublicKey, 32)
	return err == nil
}
func (s *Service) PrepareSharing(ctx context.Context, req SharingPrepareRequest) (result *SharingPrepared, err error) {
	if req.Version != 1 || req.CryptoSuite != SharingCryptoSuite || !validSharingSource(req.Source, true) || len(req.Recipients) == 0 || len(req.Recipients) > 100 {
		return nil, ErrInvalidSharing
	}
	identity, ok := IdentityFromContext(ctx)
	if !ok || identity.PrincipalID != req.Source.OwnerID {
		return nil, ErrInvalidSharing
	}
	seen := map[string]bool{}
	for _, recipient := range req.Recipients {
		if !validSharingRecipient(recipient) || seen[recipient.GrantID] || seen["recipient:"+recipient.RecipientID] {
			return nil, ErrInvalidSharing
		}
		seen[recipient.GrantID] = true
		seen["recipient:"+recipient.RecipientID] = true
	}
	err = s.mutate(ctx, false, func(ctx context.Context) error {
		k, err := s.key(ctx)
		if err != nil {
			return err
		}
		sess, err := s.session(ctx)
		if err != nil {
			return err
		}
		defer sess.Release()
		info, infoErr := s.SharingKeyInfo(ctx)
		if infoErr != nil || !info.Ready || info.BookID != sess.BookID {
			return ErrSharingUnavailable
		}
		source := req.Source
		if source.TenantID != k.TenantID || source.CollectionID != k.CollectionID || source.BookID != sess.BookID {
			return ErrSharingUnavailable
		}
		entry, err := s.readSharingEntry(ctx, source.Path)
		if err != nil {
			return err
		}
		if entry.ID != source.EntryID || EntryVersion(entry) != source.SourceVersion {
			return ErrSharingUnavailable
		}
		dek, ok := sess.DEKFor(entry.DEKID)
		if !ok {
			return ErrUnknownDEK
		}
		if entry.ID == "" {
			entry.ID = uuid.NewString()
			if err := s.checkAttempt(ctx); err != nil {
				return err
			}
			if err := s.Client.WriteEntry(ctx, source.Path, entry); err != nil {
				return err
			}
			source.EntryID = entry.ID
			source.SourceVersion = EntryVersion(entry)
		}
		revisionKey, err := vaultcrypto.NewKey()
		if err != nil {
			return ErrSharingUnavailable
		}
		defer vaultcrypto.Zero(revisionKey)
		result = &SharingPrepared{Version: 1, CryptoSuite: SharingCryptoSuite, Source: source, Metadata: entry.Summarize(source.Path), Fields: map[string]SharingField{}, Envelopes: []SharingEnvelope{}}
		if len(result.Metadata.SecretFields) > MaxSharingSecretFields {
			return ErrSharingSizeLimit
		}
		for _, field := range result.Metadata.SecretFields {
			value, err := entry.RevealField(dek, source.Path, field)
			if err != nil {
				return err
			}
			if len(value) > MaxSharingFieldPlaintextBytes {
				return ErrSharingSizeLimit
			}
			plain := []byte(value)
			sealed, err := sealSharingField(revisionKey, source, field, plain)
			vaultcrypto.Zero(plain)
			if err != nil {
				return err
			}
			result.Fields[field] = sealed
		}
		for _, recipient := range req.Recipients {
			envelope, err := wrapSharingKey(revisionKey, source, recipient)
			if err != nil {
				return err
			}
			result.Envelopes = append(result.Envelopes, envelope)
		}
		receipt, ok := s.Sessions.sharingReceipt(k, sess.Generation)
		if !ok {
			return ErrLocked
		}
		result.Session = receipt
		return s.checkAttempt(ctx)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
func (s *Service) DecryptSharing(ctx context.Context, req SharingDecryptRequest) (result *SharingDecrypted, err error) {
	if req.Version != 1 || req.CryptoSuite != SharingCryptoSuite || !validSharingSource(req.Source, false) || req.Field == "" || (!utf8.ValidString(req.Field) || utf8.RuneCountInString(req.Field) > MaxCustomFieldKeyLength) || (req.Operation != "reveal" && req.Operation != "totp") || (req.Operation == "reveal" && req.Field == FieldTOTP) || (req.Operation == "totp" && req.Field != FieldTOTP) {
		return nil, ErrInvalidSharing
	}
	identity, ok := IdentityFromContext(ctx)
	if !ok || identity.PrincipalID != req.Envelope.RecipientID {
		return nil, ErrSharingUnavailable
	}
	if req.ExpiresAt != nil && !s.now().Before(*req.ExpiresAt) {
		return nil, ErrSharingUnavailable
	}
	err = s.mutate(ctx, false, func(ctx context.Context) error {
		k, err := s.key(ctx)
		if err != nil {
			return err
		}
		sess, err := s.session(ctx)
		if err != nil {
			return err
		}
		defer sess.Release()
		info, infoErr := s.SharingKeyInfo(ctx)
		if infoErr != nil || !info.Ready || info.BookID != sess.BookID {
			return ErrSharingUnavailable
		}
		body, err := s.readSharingPrivate(ctx, sess.DEKs)
		if err != nil {
			return err
		}
		if body == nil || body.PrincipalID != identity.PrincipalID || body.BookID != sess.BookID {
			return ErrSharingUnavailable
		}
		var private []byte
		for _, record := range body.Keys {
			if record.KeyID == req.Envelope.KeyID {
				private, err = sharingDecode(record.PrivateKey, 32)
				break
			}
		}
		if err != nil || len(private) == 0 {
			return ErrSharingUnavailable
		}
		defer vaultcrypto.Zero(private)
		key, err := unwrapSharingKey(private, req.Source, req.Envelope)
		if err != nil {
			return err
		}
		defer vaultcrypto.Zero(key)
		plain, err := openSharingField(key, req.Source, req.Field, req.SealedField)
		if err != nil {
			return err
		}
		defer vaultcrypto.Zero(plain)
		result = &SharingDecrypted{Field: req.Field, RevisionID: req.Source.RevisionID}
		if req.Operation == "totp" {
			code, err := GenerateTOTP(string(plain), s.now())
			if err != nil {
				return err
			}
			result.Code = code.Code
			result.ValidUntil = &code.ExpiresAt
			result.Period = 30
			if strings.HasPrefix(string(plain), "otpauth://") {
				u, _ := url.Parse(string(plain))
				if u != nil {
					if period, _ := strconv.Atoi(u.Query().Get("period")); period != 0 {
						result.Period = period
					}
				}
			}
		} else {
			result.Value = string(plain)
		}
		if req.ExpiresAt != nil && !s.now().Before(*req.ExpiresAt) {
			return ErrSharingUnavailable
		}
		receipt, ok := s.Sessions.sharingReceipt(k, sess.Generation)
		if !ok {
			return ErrLocked
		}
		result.Session = receipt
		return s.checkAttempt(ctx)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
