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
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

// pausedVault blocks exactly one matching real HTTP request before the fake
// vault handles it. It holds no fake-vault or session mutex while blocked, so
// lock can proceed and test a real read/decrypt/write interleaving.
type pausedVault struct {
	vault   *fakeVault
	mu      sync.Mutex
	request *pausedVaultRequest
}

type pausedVaultRequest struct {
	method  string
	path    string
	raw     bool
	entered chan struct{}
	resume  chan struct{}
}

func (p *pausedVault) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	pause := p.request
	if pause != nil && r.Method == pause.method && strings.HasSuffix(r.URL.Path, "/paths/"+pause.path) && (!pause.raw || r.URL.Query().Get("content") == "raw") {
		p.request = nil
	} else {
		pause = nil
	}
	p.mu.Unlock()
	if pause != nil {
		close(pause.entered)
		select {
		case <-pause.resume:
		case <-r.Context().Done():
			return
		}
	}
	p.vault.ServeHTTP(w, r)
}

func (p *pausedVault) pause(t *testing.T, method, path string, raw bool) (<-chan struct{}, func()) {
	t.Helper()
	request := &pausedVaultRequest{method: method, path: path, raw: raw, entered: make(chan struct{}), resume: make(chan struct{})}
	p.mu.Lock()
	p.request = request
	p.mu.Unlock()
	var once sync.Once
	resume := func() { once.Do(func() { close(request.resume) }) }
	t.Cleanup(resume)
	return request.entered, resume
}

func newPausedService(t *testing.T) (*Service, *pausedVault) {
	t.Helper()
	p := &pausedVault{vault: &fakeVault{docs: map[string]fakeDoc{}}}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	s := NewService(NewClient(srv.URL+"/v1", "tenant-1", "key", ""), New(DefaultTTL), "agent-1")
	t.Cleanup(func() { s.Sessions.LockAgent(s.AgentID) })
	return s, p
}

func waitForRequest(t *testing.T, entered <-chan struct{}) {
	t.Helper()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("operation did not reach its expected HTTP boundary")
	}
}

func awaitServiceError(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("service operation remained blocked")
		return nil
	}
}

func lockDuringRequest(t *testing.T, svc *Service, ctx context.Context) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := svc.Lock(ctx)
		done <- err
	}()
	if err := awaitServiceError(t, done); err != nil {
		t.Fatalf("lock blocked or failed during network operation: %v", err)
	}
}

func assertPersistedSecret(t *testing.T, svc *Service, vault *fakeVault, path, expected string) {
	t.Helper()
	kr, err := svc.openKeyring(context.Background(), vaultcrypto.KeyringPath, testPassphrase)
	if err != nil {
		t.Fatalf("persisted passphrase keyring became unreadable: %v", err)
	}
	defer kr.Zero()
	doc, ok := vault.doc(path)
	if !ok {
		t.Fatal("persisted entry disappeared")
	}
	if bytes.Contains(doc.body, []byte(expected)) {
		t.Fatal("entry was stored as plaintext")
	}
	var entry Entry
	if err := json.Unmarshal(doc.body, &entry); err != nil {
		t.Fatal(err)
	}
	dek, ok := kr.DEKs[entry.DEKID]
	if !ok {
		t.Fatal("persisted entry names a data key absent from persisted keyring")
	}
	plain, err := entry.RevealAll(dek, path)
	if err != nil || plain[FieldSecret] != expected {
		t.Fatalf("concurrent lock/write/rotation corrupted persisted entry: %v", err)
	}
}

func TestService_ConcurrentLateUnlockCannotRepublish(t *testing.T) {
	svc, vault := newPausedService(t)
	ctx := WithIdentity(context.Background(), Identity{PrincipalID: "human", SessionID: "session"})
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	lockDuringRequest(t, svc, ctx)
	entered, resume := vault.pause(t, http.MethodGet, vaultcrypto.KeyringPath, true)
	done := make(chan error, 1)
	go func() {
		_, err := svc.Unlock(ctx, testPassphrase, "")
		done <- err
	}()
	waitForRequest(t, entered)
	lockDuringRequest(t, svc, ctx) // revokes a pending attempt, even though locked
	resume()
	if err := awaitServiceError(t, done); !errors.Is(err, ErrLocked) {
		t.Fatalf("late unlock = %v, want ErrLocked", err)
	}
	key, err := svc.key(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if unlocked, _ := svc.Sessions.Status(key); unlocked {
		t.Fatal("late successful KDF undid explicit lock")
	}
	if _, err := svc.Unlock(ctx, testPassphrase, ""); err != nil {
		t.Fatalf("fresh explicit unlock no longer works: %v", err)
	}
}

func TestService_ConcurrentLockBeforeWriteRejectsAndPreservesEntry(t *testing.T) {
	svc, vault := newPausedService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(ctx, "", EntryInput{Name: "test", Account: "test@example.invalid", Secret: "synthetic-original"})
	if err != nil {
		t.Fatal(err)
	}
	original, _ := vault.vault.doc(sum.Path)
	entered, resume := vault.pause(t, http.MethodGet, sum.Path, true)
	done := make(chan error, 1)
	go func() {
		_, err := svc.Put(ctx, sum.Path, EntryInput{Name: "updated", Account: "test@example.invalid", Secret: "synthetic-replacement"})
		done <- err
	}()
	waitForRequest(t, entered)
	lockDuringRequest(t, svc, ctx)
	resume()
	if err := awaitServiceError(t, done); !errors.Is(err, ErrLocked) {
		t.Fatalf("revoked write = %v, want ErrLocked", err)
	}
	after, _ := vault.vault.doc(sum.Path)
	if !bytes.Equal(original.body, after.body) {
		t.Fatal("revoked write changed stored entry")
	}
	assertPersistedSecret(t, svc, vault.vault, sum.Path, "synthetic-original")
}

func TestService_ConcurrentLockAfterWriteDispatchKeepsCiphertextValid(t *testing.T) {
	svc, vault := newPausedService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(ctx, "", EntryInput{Name: "test", Account: "test@example.invalid", Secret: "synthetic-original"})
	if err != nil {
		t.Fatal(err)
	}
	entered, resume := vault.pause(t, http.MethodPost, sum.Path, false)
	done := make(chan error, 1)
	go func() {
		_, err := svc.Put(ctx, sum.Path, EntryInput{Name: "updated", Account: "test@example.invalid", Secret: "synthetic-after-dispatch"})
		done <- err
	}()
	waitForRequest(t, entered)
	lockDuringRequest(t, svc, ctx)
	resume()
	// Lock cannot recall a dispatched remote write. A safe implementation may
	// report success or revocation, but it must not store zero-key ciphertext.
	if err := awaitServiceError(t, done); err != nil && !errors.Is(err, ErrLocked) {
		t.Fatalf("dispatched write failed unexpectedly: %v", err)
	}
	assertPersistedSecret(t, svc, vault.vault, sum.Path, "synthetic-after-dispatch")
	key, err := svc.key(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if unlocked, _ := svc.Sessions.Status(key); unlocked {
		t.Fatal("finishing dispatched write reopened locked session")
	}
}

func TestService_ConcurrentLockDropsLateReveal(t *testing.T) {
	svc, vault := newPausedService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(ctx, "", EntryInput{Name: "test", Account: "test@example.invalid", Secret: "synthetic-reveal"})
	if err != nil {
		t.Fatal(err)
	}
	entered, resume := vault.pause(t, http.MethodGet, sum.Path, true)
	done := make(chan error, 1)
	go func() {
		revealed, err := svc.Reveal(ctx, sum.Path)
		if revealed != nil {
			done <- errors.New("late reveal returned secret-bearing result")
			return
		}
		done <- err
	}()
	waitForRequest(t, entered)
	lockDuringRequest(t, svc, ctx)
	resume()
	if err := awaitServiceError(t, done); !errors.Is(err, ErrLocked) {
		t.Fatalf("late reveal = %v, want ErrLocked", err)
	}
}

func TestService_ConcurrentRotationAndWriteSerializeAcrossScopes(t *testing.T) {
	svc, vault := newPausedService(t)
	first := WithIdentity(context.Background(), Identity{PrincipalID: "human", SessionID: "first"})
	second := WithIdentity(context.Background(), Identity{PrincipalID: "human", SessionID: "second"})
	if _, err := svc.Init(first, testPassphrase); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Unlock(second, testPassphrase, ""); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(first, "", EntryInput{Name: "test", Account: "test@example.invalid", Secret: "synthetic-original"})
	if err != nil {
		t.Fatal(err)
	}
	entered, resume := vault.pause(t, http.MethodPost, sum.Path, false)
	writeDone := make(chan error, 1)
	go func() {
		_, err := svc.Put(first, sum.Path, EntryInput{Name: "updated", Account: "test@example.invalid", Secret: "synthetic-before-rotation"})
		writeDone <- err
	}()
	waitForRequest(t, entered)
	rotateDone := make(chan error, 1)
	go func() {
		res, err := svc.RotateDEK(second, testPassphrase)
		if err == nil && (res == nil || !res.Complete) {
			err = errors.New("rotation did not complete")
		}
		rotateDone <- err
	}()
	key, err := svc.key(first)
	if err != nil {
		t.Fatal(err)
	}
	// Observe a real waiter under the store mutex rather than assuming a sleep
	// means the rotation goroutine reached serialization.
	deadline := time.Now().Add(5 * time.Second)
	for {
		svc.Sessions.mu.Lock()
		op := svc.Sessions.operations[physicalBook(key)]
		waiting := op != nil && op.refs == 2
		svc.Sessions.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("rotation did not queue behind same-book write")
		}
		runtime.Gosched()
	}
	select {
	case err := <-rotateDone:
		t.Fatalf("rotation bypassed in-flight write: %v", err)
	default:
	}
	resume()
	if err := awaitServiceError(t, writeDone); err != nil {
		t.Fatal(err)
	}
	if err := awaitServiceError(t, rotateDone); err != nil {
		t.Fatal(err)
	}
	assertPersistedSecret(t, svc, vault.vault, sum.Path, "synthetic-before-rotation")
	if unlocked, _ := svc.Sessions.Status(key); unlocked {
		t.Fatal("rotation retained another human session's stale data key")
	}
}

func TestService_ConcurrentLockDuringRotationPreservesPersistedKeys(t *testing.T) {
	svc, vault := newPausedService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Put(ctx, "", EntryInput{Name: "test", Account: "test@example.invalid", Secret: "synthetic-rotation"})
	if err != nil {
		t.Fatal(err)
	}
	entered, resume := vault.pause(t, http.MethodPost, sum.Path, false)
	done := make(chan error, 1)
	go func() {
		_, err := svc.RotateDEK(ctx, testPassphrase)
		done <- err
	}()
	waitForRequest(t, entered)
	lockDuringRequest(t, svc, ctx)
	resume()
	if err := awaitServiceError(t, done); !errors.Is(err, ErrLocked) {
		t.Fatalf("revoked rotation = %v, want ErrLocked", err)
	}
	assertPersistedSecret(t, svc, vault.vault, sum.Path, "synthetic-rotation")
	key, err := svc.key(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if unlocked, _ := svc.Sessions.Status(key); unlocked {
		t.Fatal("rotation completion republished keys after lock")
	}
}

func TestService_QueuedUnlockRevokedBeforeKDF(t *testing.T) {
	svc, vault := newPausedService(t)
	ctx := context.Background()
	if _, err := svc.Init(ctx, testPassphrase); err != nil {
		t.Fatal(err)
	}
	lockDuringRequest(t, svc, ctx)
	key, err := svc.key(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entered, _ := vault.pause(t, http.MethodGet, vaultcrypto.KeyringPath, true)
	release := svc.Sessions.Serialize(key)
	defer release()
	done := make(chan error, 1)
	go func() {
		_, err := svc.Unlock(ctx, testPassphrase, "")
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		svc.Sessions.mu.Lock()
		op := svc.Sessions.operations[physicalBook(key)]
		waiting := op != nil && op.refs == 2
		svc.Sessions.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("attempt did not queue")
		}
		runtime.Gosched()
	}
	lockDuringRequest(t, svc, ctx)
	release()
	if err := awaitServiceError(t, done); !errors.Is(err, ErrLocked) {
		t.Fatalf("queued revoked unlock = %v, want ErrLocked", err)
	}
	select {
	case <-entered:
		t.Fatal("queued revoked unlock reached storage/KDF")
	default:
	}
}
