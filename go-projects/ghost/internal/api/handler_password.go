package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

// Unlock attempt throttling.
//
// Argon2id at the keyring's cost is ~0.4s and 256 MiB per attempt, which makes an
// unthrottled unlock endpoint two problems at once: an online guessing oracle
// against the master passphrase, and a memory-exhaustion lever where a handful of
// concurrent requests can consume gigabytes.
const (
	maxUnlockAttempts = 5
	unlockWindow      = time.Minute
)

type unlockThrottle struct {
	mu       sync.Mutex
	attempts map[string][]time.Time
	now      func() time.Time
}

func newUnlockThrottle() *unlockThrottle {
	return &unlockThrottle{attempts: map[string][]time.Time{}, now: time.Now}
}

// allow records an attempt and reports whether it may proceed.
func (t *unlockThrottle) allow(key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	cutoff := now.Add(-unlockWindow)
	kept := t.attempts[key][:0]
	for _, ts := range t.attempts[key] {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= maxUnlockAttempts {
		t.attempts[key] = kept
		return false
	}
	t.attempts[key] = append(kept, now)
	return true
}

// reset clears the attempt history after a successful unlock, so a user who
// mistyped a few times is not still throttled once they get it right.
func (t *unlockThrottle) reset(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.attempts, key)
}

// passwordService resolves the agent and its password book, writing the response
// itself on failure. Returns nil when the caller should stop.
func (s *Server) passwordService(w http.ResponseWriter, r *http.Request) *passwordbook.Service {
	if !s.requireWorld(w) {
		return nil
	}
	id := r.PathValue("id")
	if _, ok := s.cp.GetAgent(id); !ok {
		if !s.cp.RestoreAgent(r.Context(), id) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return nil
		}
	}
	svc := s.cp.PasswordService(id)
	if svc == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("no vault binding configured for this agent"))
		return nil
	}
	return svc
}

// passwordRequest is the body shared by the password endpoints.
//
// Secrets travel in the JSON body, never in a header or query string: query
// strings are routinely written to access logs, and the admin gateway forwards
// arbitrary headers to places this code does not control.
type passwordRequest struct {
	Passphrase       string   `json:"passphrase"`
	NewPassphrase    string   `json:"new_passphrase"`
	RecoveryPhrase   string   `json:"recovery_phrase"`
	Path             string   `json:"path"`
	Field            string   `json:"field"`
	RequestID        string   `json:"request_id"`
	Length           int      `json:"length"`
	GeneratePassword bool     `json:"generate_password"`
	Kind             string   `json:"kind"`
	Name             string   `json:"name"`
	Account          string   `json:"account"`
	Password         string   `json:"password"`
	URL              string   `json:"url"`
	Notes            string   `json:"notes"`
	TOTP             string   `json:"totp"`
	Tags             []string `json:"tags"`

	// card
	Cardholder string `json:"cardholder"`
	Brand      string `json:"brand"`
	ExpMonth   string `json:"exp_month"`
	ExpYear    string `json:"exp_year"`
	Number     string `json:"number"`
	CVV        string `json:"cvv"`
	PIN        string `json:"pin"`

	// ssh_key — SSH, PEM/RSA, PKCS#12, PGP, or another key file
	KeyFormat       string `json:"key_format"`
	KeyType         string `json:"key_type"`
	Fingerprint     string `json:"fingerprint"`
	PublicKey       string `json:"public_key"`
	PublicFilename  string `json:"public_filename"`
	PrivateFilename string `json:"private_filename"`
	PrivateEncoding string `json:"private_encoding"`
	PrivateKey      string `json:"private_key"`
	PassphraseKey   string `json:"key_passphrase"` // distinct from book passphrase

	// api_key
	Platform            string `json:"platform"`
	AccountIdentifier   string `json:"account_identifier"`
	WorkspaceIdentifier string `json:"workspace_identifier"`
	APIKey              string `json:"api_key"`

	// identity
	PersonalID           string `json:"personal_id"`
	SocialSecurityNumber string `json:"social_security_number"`

	// secure_note
	Fields []passwordbook.FieldInput `json:"fields"`
}

func decodePasswordRequest(w http.ResponseWriter, r *http.Request) (*passwordRequest, bool) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return nil, false
	}
	var body passwordRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return nil, false
	}
	return &body, true
}

// writePasswordErr maps a book error to a status code, with messages a UI can
// show verbatim.
func writePasswordErr(w http.ResponseWriter, err error) {
	passwordNoStore(w)
	switch {
	case errors.Is(err, passwordbook.ErrLocked):
		// 423, not 401: the caller is authenticated to Ghost; the book itself is
		// locked. Returning 401 here makes cloud clients treat it as a dead JWT
		// and force a full re-login.
		writeJSON(w, http.StatusLocked, errorResp("password book is locked"))
	case errors.Is(err, passwordbook.ErrInvalidRecoveryPhrase):
		// 400, not 401: the words are malformed, which is a different problem from
		// "this is the wrong phrase" and calls for different advice. Conflating
		// them tells a user who mistyped one word that their book is unreachable.
		writeJSON(w, http.StatusBadRequest, errorResp("recovery phrase is not valid — check the words and try again"))
	case errors.Is(err, passwordbook.ErrWrongPassphrase):
		// 403, not 401: same reason as ErrLocked — this is book authorization,
		// not cloud session expiry.
		writeJSON(w, http.StatusForbidden, errorResp("wrong passphrase"))
	case errors.Is(err, passwordbook.ErrNotInitialized):
		writeJSON(w, http.StatusNotFound, errorResp("password book is not set up yet"))
	case errors.Is(err, passwordbook.ErrAlreadyExists):
		writeJSON(w, http.StatusConflict, errorResp("password book already exists"))
	case errors.Is(err, passwordbook.ErrEntryNotFound):
		writeJSON(w, http.StatusNotFound, errorResp("entry not found"))
	case errors.Is(err, passwordbook.ErrBundleNotFound):
		writeJSON(w, http.StatusNotFound, errorResp("bundle not found"))
	case errors.Is(err, passwordbook.ErrBundleName):
		writeJSON(w, http.StatusBadRequest, errorResp("bundle name is required"))
	case errors.Is(err, passwordbook.ErrBundleNameTooLong), errors.Is(err, passwordbook.ErrBundleMemoTooLong),
		errors.Is(err, passwordbook.ErrBundleTooLarge):
		writeJSON(w, http.StatusBadRequest, errorResp(err.Error()))
	case errors.Is(err, passwordbook.ErrKindRequired):
		writeJSON(w, http.StatusBadRequest, errorResp("kind is required"))
	case errors.Is(err, passwordbook.ErrPassphraseTooShort):
		writeJSON(w, http.StatusBadRequest, errorResp("passphrase must be at least 12 characters"))
	case errors.Is(err, vaultcrypto.ErrPasswordTooShort):
		writeJSON(w, http.StatusBadRequest, errorResp("passphrase must be at least 8 characters"))
	case errors.Is(err, vaultcrypto.ErrPasswordNeedsDigit):
		writeJSON(w, http.StatusBadRequest, errorResp("passphrase must contain a number"))
	case errors.Is(err, vaultcrypto.ErrPasswordNeedsPunct):
		writeJSON(w, http.StatusBadRequest, errorResp("passphrase must contain punctuation"))
	case errors.Is(err, vaultcrypto.ErrPasswordRequired):
		writeJSON(w, http.StatusBadRequest, errorResp("passphrase is required"))
	case errors.Is(err, passwordbook.ErrAccountRequired):
		writeJSON(w, http.StatusBadRequest, errorResp("account is required"))
	case errors.Is(err, passwordbook.ErrSecretRequired):
		writeJSON(w, http.StatusBadRequest, errorResp("password is required"))
	case errors.Is(err, passwordbook.ErrCardNumberRequired):
		writeJSON(w, http.StatusBadRequest, errorResp("card number is required"))
	case errors.Is(err, passwordbook.ErrPrivateKeyRequired):
		writeJSON(w, http.StatusBadRequest, errorResp("private key is required"))
	case errors.Is(err, passwordbook.ErrUnknownKeyFormat):
		writeJSON(w, http.StatusBadRequest, errorResp("key format must be openssh, pem, pkcs12, pgp, or other"))
	case errors.Is(err, passwordbook.ErrUnknownKeyEncoding):
		writeJSON(w, http.StatusBadRequest, errorResp("key encoding must be text or base64"))
	case errors.Is(err, passwordbook.ErrKeyMaterialTooLarge):
		writeJSON(w, http.StatusBadRequest, errorResp("key file must be 128 KB or smaller"))
	case errors.Is(err, passwordbook.ErrInvalidKeyMaterial):
		writeJSON(w, http.StatusBadRequest, errorResp("key file is not valid base64"))
	case errors.Is(err, passwordbook.ErrKeyFilename):
		writeJSON(w, http.StatusBadRequest, errorResp("key filename is too long"))
	case errors.Is(err, passwordbook.ErrPlatformRequired):
		writeJSON(w, http.StatusBadRequest, errorResp("platform is required"))
	case errors.Is(err, passwordbook.ErrAPIKeyRequired):
		writeJSON(w, http.StatusBadRequest, errorResp("api key is required"))
	case errors.Is(err, passwordbook.ErrIdentityName):
		writeJSON(w, http.StatusBadRequest, errorResp("identity name is required"))
	case errors.Is(err, passwordbook.ErrSecureNoteName):
		writeJSON(w, http.StatusBadRequest, errorResp("secure note name is required"))
	case errors.Is(err, passwordbook.ErrSecureNoteEmpty):
		writeJSON(w, http.StatusBadRequest, errorResp("secure note needs at least one field"))
	case errors.Is(err, passwordbook.ErrDuplicateFieldKey):
		writeJSON(w, http.StatusBadRequest, errorResp("duplicate field key"))
	case errors.Is(err, passwordbook.ErrEmptyFieldKey):
		writeJSON(w, http.StatusBadRequest, errorResp("field key is required"))
	case errors.Is(err, passwordbook.ErrFieldKeyTooLong):
		writeJSON(w, http.StatusBadRequest, errorResp(passwordbook.ErrFieldKeyTooLong.Error()))
	case errors.Is(err, passwordbook.ErrReservedFieldKey):
		writeJSON(w, http.StatusBadRequest, errorResp("field key is reserved for this kind"))
	case errors.Is(err, passwordbook.ErrUnknownKind):
		writeJSON(w, http.StatusBadRequest, errorResp("unknown entry kind"))
	case errors.Is(err, passwordbook.ErrKindImmutable):
		writeJSON(w, http.StatusConflict, errorResp("entry kind cannot be changed"))
	case errors.Is(err, passwordbook.ErrUnknownDEK):
		writeJSON(w, http.StatusConflict, errorResp("entry was encrypted with a key this session does not hold; unlock again"))
	case errors.Is(err, passwordbook.ErrCorruptKeyring):
		writeJSON(w, http.StatusUnprocessableEntity, errorResp("invalid encrypted keyring"))
	case errors.Is(err, passwordbook.ErrCorruptEntry):
		writeJSON(w, http.StatusUnprocessableEntity, errorResp("invalid encrypted entry"))
	case errors.Is(err, passwordbook.ErrFieldNotFound), errors.Is(err, passwordbook.ErrRequestNotFound):
		writeJSON(w, http.StatusNotFound, errorResp("field or approval request not found"))
	case errors.Is(err, passwordbook.ErrInvalidReference):
		writeJSON(w, http.StatusBadRequest, errorResp("invalid password reference"))
	case errors.Is(err, passwordbook.ErrReferenceMismatch):
		writeJSON(w, http.StatusConflict, errorResp("password reference does not match this book"))
	case errors.Is(err, passwordbook.ErrEntryChanged):
		writeJSON(w, http.StatusConflict, errorResp("entry changed; request approval again"))
	case errors.Is(err, passwordbook.ErrApprovalRequired):
		writeJSON(w, http.StatusForbidden, errorResp("explicit human approval required"))
	case errors.Is(err, passwordbook.ErrInvalidOperation), errors.Is(err, passwordbook.ErrInvalidTOTP):
		writeJSON(w, http.StatusBadRequest, errorResp("invalid credential operation"))
	case errors.Is(err, passwordbook.ErrRequestLimit):
		writeJSON(w, http.StatusTooManyRequests, errorResp("too many pending approval requests"))
	case errors.Is(err, passwordbook.ErrCredentialTransport):
		writeJSON(w, http.StatusBadGateway, errorResp("credential operation failed; submission may have occurred; do not retry automatically"))
	default:
		writeJSON(w, http.StatusBadGateway, errorResp("password book operation unavailable"))
	}
}

func (s *Server) passwordStatus(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	st, err := svc.Status(r.Context())
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) passwordInit(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordRequest(w, r)
	if !ok {
		return
	}
	res, err := svc.Init(r.Context(), body.Passphrase)
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	// The recovery phrase is returned exactly once, here. It is stored only as a
	// wrap of the data keys, so it cannot be re-read later.
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) passwordUnlock(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordRequest(w, r)
	if !ok {
		return
	}
	throttleKey := r.PathValue("id") + "|" + svc.Client.Collection
	if !s.unlockThrottle.allow(throttleKey) {
		w.Header().Set("Retry-After", "60")
		writeJSON(w, http.StatusTooManyRequests, errorResp("too many unlock attempts; wait a minute and try again"))
		return
	}
	expiresAt, err := svc.Unlock(r.Context(), body.Passphrase, body.RecoveryPhrase)
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	s.unlockThrottle.reset(throttleKey)
	writeJSON(w, http.StatusOK, map[string]any{"unlocked": true, "expires_at": expiresAt})
}

func (s *Server) passwordLock(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return
	}
	// Revoke even when the current vault binding cannot be resolved. A stale
	// binding or an unavailable vault must not prevent an explicit lock.
	if s.cp != nil {
		defer s.cp.RevokePasswordAccess(r.PathValue("id"))
	}
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	wasUnlocked, err := svc.Lock(r.Context())
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"locked": true, "was_unlocked": wasUnlocked})
}

func (s *Server) passwordList(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	// Listing works while locked: the whole point of keeping account metadata in
	// the clear is that the user can see what is in the book before unlocking.
	entries, err := svc.Find(r.Context(), r.URL.Query().Get("query"))
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "count": len(entries)})
}

func (s *Server) passwordReveal(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordRequest(w, r)
	if !ok {
		return
	}
	if body.Path == "" || body.Field == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("path and field are required"))
		return
	}
	rev, err := svc.RevealField(r.Context(), body.Path, body.Field)
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	// Never cacheable: this response body is a live credential.
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, rev)
}

func (s *Server) passwordPutEntry(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordRequest(w, r)
	if !ok {
		return
	}
	if body.GeneratePassword {
		if body.Password != "" || (body.Kind != "" && body.Kind != passwordbook.KindPassword) {
			writeJSON(w, http.StatusBadRequest, errorResp("generation requires a password entry without a supplied password"))
			return
		}
		generated, err := passwordbook.GeneratePassword(body.Length)
		if err != nil {
			writePasswordErr(w, err)
			return
		}
		body.Password = generated
		body.Kind = passwordbook.KindPassword
	}
	sum, err := svc.Put(r.Context(), body.Path, passwordbook.EntryInput{
		Kind: body.Kind, Name: body.Name, Account: body.Account, URL: body.URL,
		Notes: body.Notes, Tags: body.Tags, Secret: body.Password, TOTP: body.TOTP,
		Cardholder: body.Cardholder, Brand: body.Brand, ExpMonth: body.ExpMonth,
		ExpYear: body.ExpYear, Number: body.Number, CVV: body.CVV, PIN: body.PIN,
		KeyFormat: body.KeyFormat, KeyType: body.KeyType, Fingerprint: body.Fingerprint,
		PublicKey: body.PublicKey, PublicFilename: body.PublicFilename,
		PrivateFilename: body.PrivateFilename, PrivateEncoding: body.PrivateEncoding,
		PrivateKey: body.PrivateKey, Passphrase: body.PassphraseKey,
		Platform: body.Platform, AccountIdentifier: body.AccountIdentifier,
		WorkspaceIdentifier: body.WorkspaceIdentifier, APIKey: body.APIKey,
		PersonalID: body.PersonalID, SocialSecurityNumber: body.SocialSecurityNumber,
		Fields: body.Fields, FieldsSet: body.Fields != nil,
	})
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": true, "entry": sum})
}

func (s *Server) passwordDeleteEntry(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordRequest(w, r)
	if !ok {
		return
	}
	if body.Path == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("path is required"))
		return
	}
	if err := svc.Delete(r.Context(), body.Path); err != nil {
		writePasswordErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "path": body.Path})
}

func (s *Server) passwordRotatePassphrase(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordRequest(w, r)
	if !ok {
		return
	}
	// Throttled like unlock: this endpoint also verifies the current passphrase,
	// so leaving it open would just move the guessing oracle here.
	throttleKey := r.PathValue("id") + "|" + svc.Client.Collection
	if !s.unlockThrottle.allow(throttleKey) {
		w.Header().Set("Retry-After", "60")
		writeJSON(w, http.StatusTooManyRequests, errorResp("too many attempts; wait a minute and try again"))
		return
	}
	broker := s.cp.PasswordBroker()
	broker.RevokeAgent(r.PathValue("id"))
	if err := broker.RevokeBook(r.Context(), svc); err != nil {
		writePasswordErr(w, err)
		return
	}
	// Revoke requests created during mutation too, including failure/partial
	// results. The successful first lookup cached this physical collection, so
	// cleanup is local and also works after request cancellation.
	defer func() { _ = broker.RevokeBook(r.Context(), svc) }()
	res, err := svc.RotatePassphrase(r.Context(), body.Passphrase, body.NewPassphrase)
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	s.unlockThrottle.reset(throttleKey)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) passwordRotateKey(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordRequest(w, r)
	if !ok {
		return
	}
	throttleKey := r.PathValue("id") + "|" + svc.Client.Collection
	if !s.unlockThrottle.allow(throttleKey) {
		w.Header().Set("Retry-After", "60")
		writeJSON(w, http.StatusTooManyRequests, errorResp("too many attempts; wait a minute and try again"))
		return
	}
	broker := s.cp.PasswordBroker()
	broker.RevokeAgent(r.PathValue("id"))
	if err := broker.RevokeBook(r.Context(), svc); err != nil {
		writePasswordErr(w, err)
		return
	}
	// Revoke requests created during mutation too, including failure/partial
	// results. The successful first lookup cached this physical collection, so
	// cleanup is local and also works after request cancellation.
	defer func() { _ = broker.RevokeBook(r.Context(), svc) }()
	res, err := svc.RotateDEK(r.Context(), body.Passphrase)
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	s.unlockThrottle.reset(throttleKey)
	// A partial rotation remains readable using the current passphrase, but the
	// old recovery wrap may not read migrated entries. The UI must warn about it.
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) passwordResetPassphrase(w http.ResponseWriter, r *http.Request) {
	svc := s.passwordService(w, r)
	if svc == nil {
		return
	}
	body, ok := decodePasswordRequest(w, r)
	if !ok {
		return
	}
	// Throttled like unlock: this verifies a secret, so leaving it open would
	// just relocate the guessing oracle.
	throttleKey := r.PathValue("id") + "|" + svc.Client.Collection
	if !s.unlockThrottle.allow(throttleKey) {
		w.Header().Set("Retry-After", "60")
		writeJSON(w, http.StatusTooManyRequests, errorResp("too many attempts; wait a minute and try again"))
		return
	}
	broker := s.cp.PasswordBroker()
	broker.RevokeAgent(r.PathValue("id"))
	if err := broker.RevokeBook(r.Context(), svc); err != nil {
		writePasswordErr(w, err)
		return
	}
	// Revoke requests created during mutation too, including failure/partial
	// results. The successful first lookup cached this physical collection, so
	// cleanup is local and also works after request cancellation.
	defer func() { _ = broker.RevokeBook(r.Context(), svc) }()
	res, err := svc.ResetPassphrase(r.Context(), body.RecoveryPhrase, body.NewPassphrase)
	if err != nil {
		writePasswordErr(w, err)
		return
	}
	s.unlockThrottle.reset(throttleKey)
	// Carries a freshly issued recovery phrase, shown once.
	writeJSON(w, http.StatusOK, res)
}
