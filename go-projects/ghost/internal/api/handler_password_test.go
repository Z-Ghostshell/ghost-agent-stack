package api

import (
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

func TestUnlockThrottle_allowsUpToLimitThenBlocks(t *testing.T) {
	tt := newUnlockThrottle()
	now := time.Now()
	tt.now = func() time.Time { return now }

	for i := 0; i < maxUnlockAttempts; i++ {
		if !tt.allow("agent|Password") {
			t.Fatalf("attempt %d was blocked before the limit", i+1)
		}
	}
	if tt.allow("agent|Password") {
		t.Fatal("attempt past the limit was allowed")
	}

	// The window is rolling: once the oldest attempts age out, new ones proceed.
	now = now.Add(unlockWindow + time.Second)
	if !tt.allow("agent|Password") {
		t.Fatal("attempt after the window expired was still blocked")
	}
}

// Throttling is per book, so one agent exhausting its attempts must not lock out
// another.
func TestUnlockThrottle_isPerKey(t *testing.T) {
	tt := newUnlockThrottle()
	for i := 0; i < maxUnlockAttempts; i++ {
		tt.allow("agent-1|Password")
	}
	if tt.allow("agent-1|Password") {
		t.Fatal("agent-1 should be throttled")
	}
	if !tt.allow("agent-2|Password") {
		t.Fatal("agent-2 was throttled by agent-1's attempts")
	}
}

// A user who mistypes a few times and then succeeds should not stay throttled.
func TestUnlockThrottle_resetClearsHistory(t *testing.T) {
	tt := newUnlockThrottle()
	for i := 0; i < maxUnlockAttempts-1; i++ {
		tt.allow("agent|Password")
	}
	tt.reset("agent|Password")
	for i := 0; i < maxUnlockAttempts; i++ {
		if !tt.allow("agent|Password") {
			t.Fatalf("attempt %d blocked after reset", i+1)
		}
	}
}

// The pruning path rewrites the slice in place; make sure that is race-free.
func TestUnlockThrottle_concurrent(t *testing.T) {
	tt := newUnlockThrottle()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := "agent|Password"
			tt.allow(key)
			if i%10 == 0 {
				tt.reset(key)
			}
		}(i)
	}
	wg.Wait()
}

func TestWritePasswordErr_statusMapping(t *testing.T) {
	cases := []struct {
		err        error
		wantStatus int
		wantBody   string
	}{
		{passwordbook.ErrLocked, 423, "locked"},
		{passwordbook.ErrWrongPassphrase, 403, "wrong passphrase"},
		// 400 and distinct from the book-auth statuses above: a mistyped word is a
		// different problem from a wrong phrase, and must not read as "your book
		// is gone".
		{passwordbook.ErrInvalidRecoveryPhrase, 400, "check the words"},
		{passwordbook.ErrNotInitialized, 404, "not set up"},
		{passwordbook.ErrAlreadyExists, 409, "already exists"},
		{passwordbook.ErrEntryNotFound, 404, "not found"},
		{passwordbook.ErrPassphraseTooShort, 400, "12 characters"},
		{vaultcrypto.ErrPasswordTooShort, 400, "8 characters"},
		{vaultcrypto.ErrPasswordNeedsDigit, 400, "number"},
		{vaultcrypto.ErrPasswordNeedsPunct, 400, "punctuation"},
		{vaultcrypto.ErrPasswordRequired, 400, "required"},
		{passwordbook.ErrAccountRequired, 400, "account"},
		{passwordbook.ErrSecretRequired, 400, "password"},
		{passwordbook.ErrPlatformRequired, 400, "platform"},
		{passwordbook.ErrAPIKeyRequired, 400, "api key"},
		{passwordbook.ErrIdentityName, 400, "identity name"},
		{passwordbook.ErrFieldKeyTooLong, 400, "64 characters"},
		{passwordbook.ErrReservedFieldKey, 400, "reserved"},
		{passwordbook.ErrUnknownDEK, 409, "unlock again"},
		{passwordbook.ErrCorruptKeyring, 422, "keyring"},
		{passwordbook.ErrCorruptEntry, 422, "entry"},
		{errors.New("vault unreachable"), 502, "operation unavailable"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		writePasswordErr(rec, tc.err)
		if rec.Code != tc.wantStatus {
			t.Errorf("%v: status = %d, want %d", tc.err, rec.Code, tc.wantStatus)
		}
		if !strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(tc.wantBody)) {
			t.Errorf("%v: body = %q, want it to mention %q", tc.err, rec.Body.String(), tc.wantBody)
		}
	}
}

// Wrapped errors must map the same way; the service layer wraps vault failures.
func TestWritePasswordErr_unwrapsWrapped(t *testing.T) {
	rec := httptest.NewRecorder()
	writePasswordErr(rec, errors.Join(errors.New("context"), passwordbook.ErrLocked))
	if rec.Code != 423 {
		t.Fatalf("wrapped ErrLocked: status = %d, want 423", rec.Code)
	}
}

func TestWritePasswordErr_newMasterPolicyIsSafe(t *testing.T) {
	const canary = "synthetic-new-master-secret"
	rec := httptest.NewRecorder()
	writePasswordErr(rec, errors.Join(errors.New(canary), passwordbook.ErrPassphraseTooShort))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "at least 12 characters") {
		t.Fatalf("new-master policy response: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), canary) {
		t.Fatal("wrapped validation error leaked input context")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("password validation response must not be cached")
	}
}

// Secrets must never appear in a URL: query strings land in access logs and
// proxy traces. This asserts the request struct keeps them in the JSON body.
func TestPasswordRequest_secretsAreBodyFields(t *testing.T) {
	body := `{"passphrase":"p","new_passphrase":"n","recovery_phrase":"r","password":"pw","totp":"t","api_key":"sk-body-only","personal_id":"personal-body-only","social_security_number":"ssn-body-only"}`
	req := httptest.NewRequest("POST", "/api/agents/a/password/unlock", strings.NewReader(body))
	rec := httptest.NewRecorder()
	got, ok := decodePasswordRequest(rec, req)
	if !ok {
		t.Fatalf("decode failed: %s", rec.Body.String())
	}
	if got.Passphrase != "p" || got.NewPassphrase != "n" || got.RecoveryPhrase != "r" ||
		got.Password != "pw" || got.TOTP != "t" || got.APIKey != "sk-body-only" ||
		got.PersonalID != "personal-body-only" || got.SocialSecurityNumber != "ssn-body-only" {
		t.Fatalf("decoded = %+v", got)
	}
}

func TestDecodePasswordRequest_rejectsNonPost(t *testing.T) {
	rec := httptest.NewRecorder()
	if _, ok := decodePasswordRequest(rec, httptest.NewRequest("GET", "/x", nil)); ok {
		t.Fatal("GET should be rejected")
	}
	if rec.Code != 405 {
		t.Errorf("status = %d, want 405", rec.Code)
	}

	rec = httptest.NewRecorder()
	if _, ok := decodePasswordRequest(rec, httptest.NewRequest("POST", "/x", strings.NewReader("not json"))); ok {
		t.Fatal("malformed body should be rejected")
	}
	if rec.Code != 400 {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}
