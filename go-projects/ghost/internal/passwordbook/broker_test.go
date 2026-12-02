package passwordbook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

const brokerSecretCanary = "synthetic-broker-password-canary"
const brokerTOTPSeed = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

// No KDF is needed to test broker/field boundaries: use real encrypted entries,
// the real HTTP vault client, and independent session-owned copies of a test DEK.
func newBrokerFixture(t *testing.T) (*Broker, *Service, *fakeVault, context.Context, Key, string) {
	t.Helper()
	svc, fv := newTestService(t)
	ctx := WithIdentity(context.Background(), Identity{PrincipalID: "human", SessionID: "ui-session"})
	k, err := svc.key(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dek := testDEK(t)
	defer vaultcrypto.Zero(dek)
	path := "entries/broker-test"
	entry, err := BuildEntry(EntryInput{
		Name: "synthetic", Account: "synthetic@example.invalid", Secret: brokerSecretCanary, TOTP: brokerTOTPSeed,
	}, dek, "fixture-dek", path, time.Unix(59, 0), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
		t.Fatal(err)
	}
	svc.Sessions.Unlock(k, map[string]DEK{"fixture-dek": append(DEK(nil), dek...)}, "fixture-dek")
	t.Cleanup(func() { svc.Sessions.LockBook(k) })
	return NewBroker(), svc, fv, ctx, k, path
}

func brokerHTTPRequest(path string) CredentialRequest {
	return CredentialRequest{Path: path, Field: FieldSecret, Operation: "http_auth", Destination: "https://example.com/login", Method: http.MethodPost, Header: "Authorization", Scheme: "bearer"}
}

func claimedRequest(t *testing.T, broker *Broker, svc *Service, ctx context.Context, request CredentialRequest) *CredentialRequest {
	t.Helper()
	created, err := broker.Request(context.Background(), svc, request)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := broker.List(ctx, svc)
	if err != nil || len(listed) != 1 || listed[0].ID != created.ID {
		t.Fatalf("authenticated claim failed: %v", err)
	}
	return created
}

func TestBroker_RevokeBookAcrossAgentsAndHumanScopes(t *testing.T) {
	broker, svc, _, ctx, originalKey, path := newBrokerFixture(t)
	snapshot, ok := svc.Sessions.Get(originalKey)
	if !ok {
		t.Fatal("fixture is locked")
	}
	defer snapshot.Release()
	type boundRequest struct {
		svc     *Service
		ctx     context.Context
		key     Key
		request *CredentialRequest
		revoked bool
	}
	var requests []boundRequest
	for _, tc := range []struct {
		name       string
		agent      string
		tenant     string
		collection string
		claim      bool
		revoked    bool
	}{
		{"original claimed", svc.AgentID, originalKey.TenantID, originalKey.CollectionID, true, true},
		{"other agent claimed", "other-agent", originalKey.TenantID, originalKey.CollectionID, true, true},
		{"other agent unclaimed", "unclaimed-agent", originalKey.TenantID, originalKey.CollectionID, false, true},
		{"other tenant", svc.AgentID, "other-tenant", originalKey.CollectionID, true, false},
		{"other collection", svc.AgentID, originalKey.TenantID, "other-collection", false, false},
	} {
		client := NewClient(svc.Client.Endpoint, tc.tenant, "key", "")
		client.collID = tc.collection
		other := NewService(client, svc.Sessions, tc.agent)
		otherCtx := WithIdentity(context.Background(), Identity{PrincipalID: tc.name, SessionID: tc.name})
		key, err := other.key(otherCtx)
		if err != nil {
			t.Fatal(err)
		}
		svc.Sessions.Unlock(key, map[string]DEK{"fixture-dek": append(DEK(nil), snapshot.DEKs["fixture-dek"]...)}, "fixture-dek")
		t.Cleanup(func() { svc.Sessions.Lock(key) })
		created, err := broker.Request(context.Background(), other, brokerHTTPRequest(path))
		if err != nil {
			t.Fatal(err)
		}
		if tc.claim {
			if listed, err := broker.List(otherCtx, other); err != nil || len(listed) != 1 {
				t.Fatalf("claim %s: %v", tc.name, err)
			}
		}
		requests = append(requests, boundRequest{other, otherCtx, key, created, tc.revoked})
	}
	// Holding the physical-book gate must not block broker revocation.
	release := svc.Sessions.Serialize(originalKey)
	defer release()
	done := make(chan error, 1)
	go func() { done <- broker.RevokeBook(ctx, svc) }()
	if err := awaitServiceError(t, done); err != nil {
		t.Fatal(err)
	}
	release()
	for _, bound := range requests {
		if bound.revoked {
			// A later unlock must not resurrect a previously unclaimed request.
			svc.Sessions.Unlock(bound.key, map[string]DEK{"fixture-dek": append(DEK(nil), snapshot.DEKs["fixture-dek"]...)}, "fixture-dek")
			if listed, err := broker.List(bound.ctx, bound.svc); err != nil || len(listed) != 0 {
				t.Fatalf("revoked shared-book request became claimable: %v", err)
			}
			if _, err := broker.Status(bound.ctx, bound.svc, bound.request.ID); !errors.Is(err, ErrRequestNotFound) {
				t.Fatalf("revoked request still has status: %v", err)
			}
			if err := broker.ApproveAndUse(bound.ctx, bound.svc, bound.request.ID, func(context.Context, CredentialRequest, []byte) error {
				t.Error("revoked cross-agent request executed")
				return nil
			}); !errors.Is(err, ErrRequestNotFound) {
				t.Fatalf("revoked approval = %v", err)
			}
		} else {
			if listed, err := broker.List(bound.ctx, bound.svc); err != nil || len(listed) != 1 {
				t.Fatalf("unrelated book request was removed: %v", err)
			}
			if err := broker.ApproveAndUse(bound.ctx, bound.svc, bound.request.ID, func(_ context.Context, _ CredentialRequest, secret []byte) error {
				if string(secret) != brokerSecretCanary {
					t.Error("unrelated book secret changed")
				}
				return nil
			}); err != nil {
				t.Fatalf("unrelated request cannot execute: %v", err)
			}
		}
	}
}

func TestBroker_RevokeBookResolutionDoesNotHoldBrokerLock(t *testing.T) {
	broker, svc, _, ctx, _, path := newBrokerFixture(t)
	request, err := broker.Request(context.Background(), svc, brokerHTTPRequest(path))
	if err != nil {
		t.Fatal(err)
	}
	entered, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(resume) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-resume:
		case <-r.Context().Done():
			return
		}
		http.Error(w, "synthetic lookup failure", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(unblock)
	unresolved := NewService(NewClient(server.URL, "other-tenant", "key", ""), svc.Sessions, "other-agent")
	done := make(chan error, 1)
	go func() { done <- broker.RevokeBook(ctx, unresolved) }()
	waitForRequest(t, entered)
	statusDone := make(chan error, 1)
	go func() {
		status, err := broker.Status(ctx, svc, request.ID)
		if err == nil && status != "pending" {
			err = errors.New("unrelated request status changed during collection resolution")
		}
		statusDone <- err
	}()
	if err := awaitServiceError(t, statusDone); err != nil {
		t.Fatalf("collection I/O blocked broker access: %v", err)
	}
	unblock()
	if err := awaitServiceError(t, done); err == nil {
		t.Fatal("unresolved physical book reported successful revocation")
	}
	if _, err := broker.Status(ctx, svc, request.ID); err != nil {
		t.Fatalf("failed resolution removed unrelated request: %v", err)
	}
}

func TestBroker_RevokeBookAfterCancelledMutation(t *testing.T) {
	broker, svc, _, ctx, _, path := newBrokerFixture(t)
	if err := broker.RevokeBook(ctx, svc); err != nil {
		t.Fatal(err)
	}
	other := NewService(svc.Client, svc.Sessions, "other-agent")
	request, err := broker.Request(context.Background(), other, brokerHTTPRequest(path))
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	// Matches the handler's deferred cleanup when rotation fails/cancels after
	// the successful pre-mutation collection resolution.
	if err := broker.RevokeBook(cancelled, svc); err != nil {
		t.Fatalf("cached-book cleanup depended on live request context: %v", err)
	}
	if _, err := broker.Status(ctx, other, request.ID); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("request created during mutation survived cleanup: %v", err)
	}
}

func TestBroker_ClaimApproveSingleUseAndSecretCleanup(t *testing.T) {
	broker, svc, _, ctx, _, path := newBrokerFixture(t)
	request, err := broker.Request(context.Background(), svc, brokerHTTPRequest(path))
	if err != nil {
		t.Fatal(err)
	}
	if request.Status != "pending" || len(request.ID) != 43 {
		t.Fatal("request did not get an opaque 256-bit identifier")
	}
	encoded, _ := json.Marshal(request)
	if bytes.Contains(encoded, []byte(brokerSecretCanary)) || bytes.Contains(encoded, []byte(brokerTOTPSeed)) {
		t.Fatal("credential request contains secret material")
	}
	called := false
	use := func(context.Context, CredentialRequest, []byte) error { called = true; return nil }
	if err := broker.ApproveAndUse(context.Background(), svc, request.ID, use); !errors.Is(err, ErrApprovalRequired) || called {
		t.Fatal("request ID let an unauthenticated tool approve")
	}
	if err := broker.ApproveAndUse(ctx, svc, request.ID, use); !errors.Is(err, ErrRequestNotFound) || called {
		t.Fatal("unclaimed request ID alone authorized execution")
	}
	listed, err := broker.List(ctx, svc)
	if err != nil || len(listed) != 1 {
		t.Fatalf("claim failed: %v", err)
	}
	// Mutating returned metadata cannot redirect the server-side request.
	listed[0].Destination = "https://attacker.example/"
	var retained []byte
	if err := broker.ApproveAndUse(ctx, svc, request.ID, func(_ context.Context, op CredentialRequest, secret []byte) error {
		called = true
		retained = secret
		if string(secret) != brokerSecretCanary || op.Destination != "https://example.com/login" {
			t.Error("approval used altered binding or wrong secret")
		}
		return nil
	}); err != nil || !called {
		t.Fatalf("approved execution failed: %v", err)
	}
	if !bytes.Equal(retained, make([]byte, len(retained))) {
		t.Fatal("broker retained callback plaintext after completion")
	}
	if status, err := broker.Status(context.Background(), svc, request.ID); err != nil || status != "completed" {
		t.Fatalf("safe model-facing status=%q err=%v", status, err)
	}
	called = false
	if err := broker.ApproveAndUse(ctx, svc, request.ID, use); !errors.Is(err, ErrRequestNotFound) || called {
		t.Fatal("single-use request replay executed twice")
	}
}

func TestBroker_ApprovalBoundToCompleteScope(t *testing.T) {
	for _, mismatch := range []string{"principal", "session", "agent", "tenant", "collection", "locked", "missing identity"} {
		t.Run(mismatch, func(t *testing.T) {
			broker, svc, _, ctx, k, path := newBrokerFixture(t)
			request := claimedRequest(t, broker, svc, ctx, brokerHTTPRequest(path))
			wrongCtx, wrongSvc := ctx, svc
			switch mismatch {
			case "principal":
				wrongCtx = WithIdentity(context.Background(), Identity{PrincipalID: "other", SessionID: k.SessionID})
			case "session":
				wrongCtx = WithIdentity(context.Background(), Identity{PrincipalID: k.PrincipalID, SessionID: "other"})
			case "agent":
				wrongSvc = NewService(svc.Client, svc.Sessions, "other-agent")
			case "tenant", "collection":
				client := NewClient(svc.Client.Endpoint, "other-tenant", "key", "")
				if mismatch == "collection" {
					client.TenantID = svc.Client.TenantID
					client.collID = "other-collection"
				}
				wrongSvc = NewService(client, svc.Sessions, svc.AgentID)
			case "locked":
				svc.Sessions.Lock(k)
			case "missing identity":
				wrongCtx = context.Background()
			}
			called := false
			err := broker.ApproveAndUse(wrongCtx, wrongSvc, request.ID, func(context.Context, CredentialRequest, []byte) error {
				called = true
				return nil
			})
			if err == nil || called {
				t.Fatal("mismatched scope authorized credential execution")
			}
		})
	}
}

func TestBroker_ExpiredChangedCancelledAndRevokedRequestsFailClosed(t *testing.T) {
	for _, invalidation := range []string{"expired", "entry changed", "cancel", "agent revoke", "reunlock"} {
		t.Run(invalidation, func(t *testing.T) {
			broker, svc, _, ctx, k, path := newBrokerFixture(t)
			request := claimedRequest(t, broker, svc, ctx, brokerHTTPRequest(path))
			switch invalidation {
			case "expired":
				broker.now = func() time.Time { return request.ExpiresAt }
			case "entry changed":
				entry, err := svc.Client.ReadEntry(ctx, path)
				if err != nil {
					t.Fatal(err)
				}
				entry.Name = "metadata changed at the same timestamp"
				if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				if err := broker.Cancel(ctx, svc, request.ID); err != nil {
					t.Fatal(err)
				}
			case "agent revoke":
				broker.RevokeAgent(svc.AgentID)
			case "reunlock":
				svc.Sessions.Unlock(k, map[string]DEK{"fixture-dek": testDEK(t)}, "fixture-dek")
			}
			called := false
			err := broker.ApproveAndUse(ctx, svc, request.ID, func(context.Context, CredentialRequest, []byte) error {
				called = true
				return nil
			})
			if err == nil || called {
				t.Fatal("invalidated request executed")
			}
			if invalidation == "entry changed" && !errors.Is(err, ErrEntryChanged) {
				t.Fatalf("changed entry = %v, want ErrEntryChanged", err)
			}
		})
	}
}

func TestBroker_ConcurrentApprovalExactlyOnce(t *testing.T) {
	broker, svc, _, ctx, _, path := newBrokerFixture(t)
	request := claimedRequest(t, broker, svc, ctx, brokerHTTPRequest(path))
	var calls, successes atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := broker.ApproveAndUse(ctx, svc, request.ID, func(context.Context, CredentialRequest, []byte) error {
				calls.Add(1)
				return nil
			})
			if err == nil {
				successes.Add(1)
			} else if !errors.Is(err, ErrRequestNotFound) {
				t.Errorf("unexpected concurrent approval error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if calls.Load() != 1 || successes.Load() != 1 {
		t.Fatalf("approval calls=%d successes=%d, want one", calls.Load(), successes.Load())
	}
}

func TestBroker_ExpiryAndLockWhileQueued(t *testing.T) {
	for _, invalidate := range []string{"expiry", "lock", "broker revoke", "shared book revoke"} {
		t.Run(invalidate, func(t *testing.T) {
			broker, svc, _, ctx, k, path := newBrokerFixture(t)
			var elapsed atomic.Int64
			start := time.Now()
			broker.now = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
			request := claimedRequest(t, broker, svc, ctx, brokerHTTPRequest(path))
			release := svc.Sessions.Serialize(k)
			defer release()
			var calls atomic.Int32
			done := make(chan error, 1)
			go func() {
				done <- broker.ApproveAndUse(ctx, svc, request.ID, func(context.Context, CredentialRequest, []byte) error {
					calls.Add(1)
					return nil
				})
			}()
			deadline := time.Now().Add(5 * time.Second)
			for {
				svc.Sessions.mu.Lock()
				op := svc.Sessions.operations[physicalBook(k)]
				waiting := op != nil && op.refs == 2
				svc.Sessions.mu.Unlock()
				if waiting {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("approved request did not queue")
				}
				runtime.Gosched()
			}
			switch invalidate {
			case "expiry":
				elapsed.Store(int64(GrantTTL))
			case "lock":
				svc.Sessions.Lock(k)
			case "broker revoke":
				broker.RevokeAgent(svc.AgentID)
			case "shared book revoke":
				other := NewService(svc.Client, svc.Sessions, "rotating-other-agent")
				if err := broker.RevokeBook(ctx, other); err != nil {
					t.Fatal(err)
				}
			}
			release()
			if err := awaitServiceError(t, done); err == nil || calls.Load() != 0 {
				t.Fatalf("queued invalidated approval dispatched: %v", err)
			}
		})
	}
}

func TestBroker_TOTPDeliversCodeNotSeedAndWipesOnFailure(t *testing.T) {
	broker, svc, _, ctx, _, path := newBrokerFixture(t)
	broker.now = func() time.Time { return time.Unix(59, 0) }
	op := brokerHTTPRequest(path)
	op.Field = FieldTOTP
	request := claimedRequest(t, broker, svc, ctx, op)
	failure := errors.New("synthetic destination failure")
	var retained []byte
	err := broker.ApproveAndUse(ctx, svc, request.ID, func(_ context.Context, _ CredentialRequest, secret []byte) error {
		retained = secret
		if string(secret) != "287082" || bytes.Contains(secret, []byte(brokerTOTPSeed)) {
			t.Error("TOTP broker delivered seed or wrong code")
		}
		return failure
	})
	if !errors.Is(err, failure) || !bytes.Equal(retained, make([]byte, len(retained))) {
		t.Fatal("failed use did not wipe transient secret")
	}
	if status, err := broker.Status(ctx, svc, request.ID); err != nil || status != "failed" {
		t.Fatalf("failure status=%q err=%v", status, err)
	}
	if err := broker.ApproveAndUse(ctx, svc, request.ID, func(context.Context, CredentialRequest, []byte) error {
		t.Error("failed ambiguous submission automatically replayed")
		return nil
	}); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("failed request replay = %v", err)
	}
}

func TestBroker_RequestValidationAndBrowserBindingCopies(t *testing.T) {
	broker, svc, _, ctx, _, path := newBrokerFixture(t)
	for _, mutate := range []func(*CredentialRequest){
		func(r *CredentialRequest) { r.Field = "not-a-field" },
		func(r *CredentialRequest) { r.Operation = "reveal" },
		func(r *CredentialRequest) { r.Destination = "http://example.com" },
		func(r *CredentialRequest) { r.Browser = &BrowserTarget{} },
	} {
		r := brokerHTTPRequest(path)
		mutate(&r)
		if _, err := broker.Request(context.Background(), svc, r); err == nil {
			t.Fatal("invalid credential operation accepted")
		}
	}
	browser := &BrowserTarget{ConnectionID: "connection", TabID: 2, FrameID: 0, DocumentID: "document", ElementID: "element", Origin: "https://example.com", FormAction: "https://example.com/login"}
	created, err := broker.Request(context.Background(), svc, CredentialRequest{
		Path: path, Field: FieldSecret, Operation: "browser_fill", Destination: browser.Origin, Browser: browser,
	})
	if err != nil {
		t.Fatal(err)
	}
	browser.ElementID = "attacker-input"
	created.Browser.DocumentID = "attacker-document"
	listed, err := broker.List(ctx, svc)
	if err != nil || len(listed) != 1 {
		t.Fatalf("browser request claim failed: %v", err)
	}
	listed[0].Browser.ConnectionID = "attacker-connection"
	if err := broker.ApproveAndUse(ctx, svc, created.ID, func(_ context.Context, op CredentialRequest, _ []byte) error {
		if op.Browser.ElementID != "element" || op.Browser.DocumentID != "document" || op.Browser.ConnectionID != "connection" {
			t.Error("mutable request copy redirected approved browser target")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestBroker_ListDoesNotExtendUnlock(t *testing.T) {
	broker, svc, _, ctx, k, path := newBrokerFixture(t)
	start := time.Now()
	svc.Sessions.now = func() time.Time { return start }
	// Establish deadlines against the injected clock using an owned key copy.
	snapshot, ok := svc.Sessions.Get(k)
	if !ok {
		t.Fatal("missing fixture session")
	}
	snapshot.Release()
	_, initial := svc.Sessions.Status(k)
	if _, err := broker.Request(context.Background(), svc, brokerHTTPRequest(path)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		start = start.Add(time.Minute)
		if _, err := broker.List(ctx, svc); err != nil {
			t.Fatal(err)
		}
		_, current := svc.Sessions.Status(k)
		if !current.Equal(initial) {
			t.Fatal("approval polling extended unlock TTL")
		}
	}
	start = initial
	if _, err := broker.List(ctx, svc); !errors.Is(err, ErrLocked) {
		t.Fatalf("expired unlock list=%v", err)
	}
}

func TestBroker_RevocationDuringRequestReadPreventsLateInsertion(t *testing.T) {
	for _, wholeBook := range []bool{false, true} {
		name := "agent"
		if wholeBook {
			name = "other agent sharing book"
		}
		t.Run(name, func(t *testing.T) { testBrokerRevocationDuringRequestRead(t, wholeBook) })
	}
}

func testBrokerRevocationDuringRequestRead(t *testing.T, wholeBook bool) {
	t.Helper()
	svc, paused := newPausedService(t)
	ctx := context.Background()
	dek := testDEK(t)
	defer vaultcrypto.Zero(dek)
	path := "entries/request-race"
	entry, err := BuildEntry(EntryInput{Name: "test", Account: "a@example.invalid", Secret: brokerSecretCanary}, dek, "dek", path, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
		t.Fatal(err)
	}
	broker := NewBroker()
	entered, resume := paused.pause(t, http.MethodGet, path, true)
	done := make(chan error, 1)
	go func() {
		request, err := broker.Request(ctx, svc, brokerHTTPRequest(path))
		if request != nil {
			done <- errors.New("revoked in-flight request inserted a pending grant")
			return
		}
		done <- err
	}()
	waitForRequest(t, entered)
	if wholeBook {
		other := NewService(svc.Client, svc.Sessions, "rotating-other-agent")
		if err := broker.RevokeBook(ctx, other); err != nil {
			t.Fatal(err)
		}
	} else {
		broker.RevokeAgent(svc.AgentID)
	}
	resume()
	if err := awaitServiceError(t, done); err == nil {
		t.Fatal("late request insertion survived revocation")
	}
	broker.mu.Lock()
	defer broker.mu.Unlock()
	if len(broker.pending) != 0 {
		t.Fatal("revocation left an in-flight request claimable")
	}
}

func TestBroker_ExpiryDuringFieldReadPreventsDispatch(t *testing.T) {
	testBrokerRevocationDuringFieldRead(t, "expiry")
}

func TestBroker_RevocationDuringFieldReadPreventsDispatch(t *testing.T) {
	testBrokerRevocationDuringFieldRead(t, "agent")
}

func TestBroker_BookRevocationDuringFieldReadPreventsDispatch(t *testing.T) {
	testBrokerRevocationDuringFieldRead(t, "book")
}

func testBrokerRevocationDuringFieldRead(t *testing.T, revoke string) {
	t.Helper()
	svc, paused := newPausedService(t)
	ctx := WithIdentity(context.Background(), Identity{PrincipalID: "human", SessionID: "ui"})
	k, err := svc.key(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dek := testDEK(t)
	defer vaultcrypto.Zero(dek)
	path := "entries/expired-field-read"
	entry, err := BuildEntry(EntryInput{Name: "test", Account: "a@example.invalid", Secret: brokerSecretCanary}, dek, "dek", path, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Client.WriteEntry(ctx, path, entry); err != nil {
		t.Fatal(err)
	}
	svc.Sessions.Unlock(k, map[string]DEK{"dek": append(DEK(nil), dek...)}, "dek")
	broker := NewBroker()
	var elapsed atomic.Int64
	start := time.Now()
	broker.now = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
	request := claimedRequest(t, broker, svc, ctx, brokerHTTPRequest(path))
	entered, resume := paused.pause(t, http.MethodGet, path, true)
	var calls atomic.Int32
	done := make(chan error, 1)
	go func() {
		done <- broker.ApproveAndUse(ctx, svc, request.ID, func(context.Context, CredentialRequest, []byte) error {
			calls.Add(1)
			return nil
		})
	}()
	waitForRequest(t, entered)
	switch revoke {
	case "agent":
		broker.RevokeAgent(svc.AgentID)
	case "book":
		other := NewService(svc.Client, svc.Sessions, "rotating-other-agent")
		if err := broker.RevokeBook(ctx, other); err != nil {
			t.Fatal(err)
		}
	default:
		elapsed.Store(int64(GrantTTL))
	}
	resume()
	if err := awaitServiceError(t, done); err == nil || calls.Load() != 0 {
		t.Fatalf("request expired or revoked during decryption read but dispatched: %v", err)
	}
}

func TestBroker_RequestIDUniquenessAndCapacity(t *testing.T) {
	broker, svc, _, _, _, path := newBrokerFixture(t)
	ids := map[string]bool{}
	for i := 0; i < 20; i++ {
		r, err := broker.Request(context.Background(), svc, brokerHTTPRequest(path))
		if err != nil {
			t.Fatal(err)
		}
		if ids[r.ID] || strings.Contains(r.ID, path) {
			t.Fatal("request identifiers reused or encode authority-bearing path")
		}
		ids[r.ID] = true
	}
	if _, err := broker.Request(context.Background(), svc, brokerHTTPRequest(path)); !errors.Is(err, ErrRequestLimit) {
		t.Fatalf("request cap error=%v", err)
	}
	broker.RevokeAgent(svc.AgentID)
	if _, err := broker.Request(context.Background(), svc, brokerHTTPRequest(path)); err != nil {
		t.Fatalf("revocation did not reclaim pending capacity: %v", err)
	}
}
