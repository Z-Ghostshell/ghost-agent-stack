package passwordbook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

func fixedClock(start time.Time) (*Sessions, *time.Time) {
	now := start
	s := New(15 * time.Minute)
	s.now = func() time.Time { return now }
	return s, &now
}

var testKey = Key{AgentID: "agent-1", TenantID: "tenant-1", CollectionID: "coll-1"}

func unlockTest(t *testing.T, s *Sessions, k Key) DEK {
	t.Helper()
	dek := testDEK(t)
	s.Unlock(k, map[string]DEK{"dek-1": dek}, "dek-1")
	return dek
}

func TestSessions_UnlockGetLock(t *testing.T) {
	s, _ := fixedClock(time.Now())
	if _, ok := s.Get(testKey); ok {
		t.Fatal("fresh store reported an unlocked book")
	}
	dek := unlockTest(t, s, testKey)

	sess, ok := s.Get(testKey)
	if !ok {
		t.Fatal("Get after Unlock failed")
	}
	defer sess.Release()
	active, ok := sess.Active()
	if !ok || !bytes.Equal(active.Bytes(), dek.Bytes()) {
		t.Fatal("Active did not return the unlocked key")
	}
	if _, ok := sess.DEKFor("dek-nope"); ok {
		t.Fatal("DEKFor returned an unknown key")
	}

	if !s.Lock(testKey) {
		t.Fatal("Lock reported no session")
	}
	if _, ok := s.Get(testKey); ok {
		t.Fatal("book still unlocked after Lock")
	}
	if s.Lock(testKey) {
		t.Fatal("Lock on an absent session reported success")
	}
}

// Use extends the idle deadline but never the absolute unlock lifetime.
func TestSessions_GetSlidesExpiry(t *testing.T) {
	start := time.Now()
	s, now := fixedClock(start)
	unlockTest(t, s, testKey)

	for i := 0; i < 2; i++ {
		*now = now.Add(14 * time.Minute)
		sess, ok := s.Get(testKey)
		if !ok {
			t.Fatalf("book locked at step %d despite continuous use", i)
		}
		want := minTime(now.Add(DefaultTTL), start.Add(AbsoluteTTL))
		if !sess.ExpiresAt.Equal(want) || !sess.AbsoluteExpiresAt.Equal(start.Add(AbsoluteTTL)) {
			t.Fatal("idle extension moved or exceeded absolute deadline")
		}
		sess.Release()
	}
	*now = start.Add(AbsoluteTTL)
	if sess, ok := s.Get(testKey); ok {
		sess.Release()
		t.Fatal("continuous use kept a session alive at the absolute deadline")
	}
}

// Status must NOT slide, or a UI polling the lock indicator would hold the book
// open forever and the idle timeout would never fire.
func TestSessions_StatusDoesNotSlideExpiry(t *testing.T) {
	s, now := fixedClock(time.Now())
	unlockTest(t, s, testKey)

	_, firstExpiry := s.Status(testKey)
	for i := 0; i < 10; i++ {
		*now = now.Add(time.Minute)
		unlocked, expiresAt := s.Status(testKey)
		if !unlocked {
			t.Fatalf("locked early at minute %d", i+1)
		}
		if !expiresAt.Equal(firstExpiry) {
			t.Fatalf("Status moved the expiry from %v to %v", firstExpiry, expiresAt)
		}
	}
	*now = now.Add(6 * time.Minute) // 16 min total, no Get calls
	if unlocked, _ := s.Status(testKey); unlocked {
		t.Fatal("book did not expire while only being polled")
	}
}

func TestSessions_ExpiryZeroesKeys(t *testing.T) {
	s, now := fixedClock(time.Now())
	dek := unlockTest(t, s, testKey)
	retained := dek.Bytes() // same backing array the store holds

	*now = now.Add(16 * time.Minute)
	if _, ok := s.Get(testKey); ok {
		t.Fatal("expected expiry")
	}
	if !bytes.Equal(retained, make([]byte, len(retained))) {
		t.Fatal("expired key was not zeroed; key material lingers in memory")
	}
}

func TestSessions_LockZeroesKeys(t *testing.T) {
	s, _ := fixedClock(time.Now())
	dek := unlockTest(t, s, testKey)
	retained := dek.Bytes()

	s.Lock(testKey)
	if !bytes.Equal(retained, make([]byte, len(retained))) {
		t.Fatal("Lock did not zero the key")
	}
}

func TestSessions_UnlockReplacesAndZeroesPrevious(t *testing.T) {
	s, _ := fixedClock(time.Now())
	first := unlockTest(t, s, testKey)
	retained := first.Bytes()

	second := testDEK(t)
	s.Unlock(testKey, map[string]DEK{"dek-2": second}, "dek-2")

	if !bytes.Equal(retained, make([]byte, len(retained))) {
		t.Fatal("re-unlocking left the previous key in memory")
	}
	sess, _ := s.Get(testKey)
	defer sess.Release()
	if sess.ActiveDEKID != "dek-2" {
		t.Fatalf("ActiveDEKID = %q, want dek-2", sess.ActiveDEKID)
	}
}

// An agent's vault tenant comes from mutable metadata and can be repointed by a
// relink. If the session key ignored the tenant, a book unlocked against the old
// tenant would keep serving keys after the switch.
func TestSessions_TenantIsPartOfIdentity(t *testing.T) {
	s, _ := fixedClock(time.Now())
	unlockTest(t, s, testKey)

	other := testKey
	other.TenantID = "tenant-2"
	if _, ok := s.Get(other); ok {
		t.Fatal("a different tenant shared the unlock session")
	}

	otherColl := testKey
	otherColl.CollectionID = "coll-2"
	if _, ok := s.Get(otherColl); ok {
		t.Fatal("a different collection shared the unlock session")
	}

	otherAgent := testKey
	otherAgent.AgentID = "agent-2"
	if _, ok := s.Get(otherAgent); ok {
		t.Fatal("a different agent shared the unlock session")
	}
}

func TestSessions_LockAgent(t *testing.T) {
	s, _ := fixedClock(time.Now())
	a1c1 := testKey
	a1c2 := testKey
	a1c2.CollectionID = "coll-2"
	a2 := testKey
	a2.AgentID = "agent-2"

	unlockTest(t, s, a1c1)
	unlockTest(t, s, a1c2)
	unlockTest(t, s, a2)

	if n := s.LockAgent("agent-1"); n != 2 {
		t.Fatalf("LockAgent locked %d books, want 2", n)
	}
	if _, ok := s.Get(a1c1); ok {
		t.Error("agent-1 book still unlocked")
	}
	if _, ok := s.Get(a1c2); ok {
		t.Error("agent-1 second book still unlocked")
	}
	if sess, ok := s.Get(a2); !ok {
		t.Error("LockAgent locked another agent's book")
	} else {
		sess.Release()
	}
}

func TestSessions_sweepEvictsExpiredOnly(t *testing.T) {
	s, now := fixedClock(time.Now())
	stale := testKey
	fresh := testKey
	fresh.CollectionID = "coll-fresh"

	unlockTest(t, s, stale)
	*now = now.Add(10 * time.Minute)
	unlockTest(t, s, fresh)
	*now = now.Add(10 * time.Minute) // stale is 20min idle, fresh is 10min

	if n := s.sweep(); n != 1 {
		t.Fatalf("sweep evicted %d, want 1", n)
	}
	if unlocked, _ := s.Status(fresh); !unlocked {
		t.Error("sweep evicted a live session")
	}
}

func TestSessions_concurrentAccess(t *testing.T) {
	s := New(time.Minute)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			k := Key{AgentID: fmt.Sprintf("agent-%d", i%5), TenantID: "t", CollectionID: "c"}
			key, err := newKeyForTest()
			if err != nil {
				t.Error(err)
				return
			}
			s.Unlock(k, map[string]DEK{"dek-1": key}, "dek-1")
			if sess, ok := s.Get(k); ok {
				defer sess.Release()
				dek, exists := sess.Active()
				if !exists {
					t.Error("snapshot lost its active key")
					return
				}
				plain := []byte("synthetic session race canary")
				ct, nonce, err := vaultcrypto.SealField(dek.Bytes(), plain, []byte("race"))
				if err != nil {
					t.Error(err)
					return
				}
				got, err := vaultcrypto.OpenField(dek.Bytes(), ct, nonce, []byte("race"))
				if err != nil || !bytes.Equal(got, plain) {
					t.Error("concurrent revocation corrupted owned snapshot crypto")
				}
				vaultcrypto.Zero(got)
				s.Valid(k, sess.Generation)
			}
			s.Status(k)
			s.sweep()
			if i%3 == 0 {
				s.Lock(k)
			}
			s.LockAgent(fmt.Sprintf("agent-%d", i%5))
		}(i)
	}
	wg.Wait()
}

func TestSessions_SnapshotsOwnKeysAndReleaseZeroes(t *testing.T) {
	s := New(DefaultTTL)
	original := bytes.Repeat([]byte{0x73}, vaultcrypto.KeyLen)
	stored := append(DEK(nil), original...)
	storedMap := map[string]DEK{"active": stored, "older": append(DEK(nil), original...)}
	s.Unlock(testKey, storedMap, "active")
	defer s.Lock(testKey)

	first, ok := s.Get(testKey)
	if !ok {
		t.Fatal("missing first snapshot")
	}
	defer first.Release()
	second, ok := s.Get(testKey)
	if !ok {
		t.Fatal("missing second snapshot")
	}
	defer second.Release()
	firstActive, _ := first.Active()
	firstOlder, _ := first.DEKFor("older")
	secondActive, _ := second.Active()
	firstActive[0] ^= 0xff
	if !bytes.Equal(secondActive, original) || !bytes.Equal(stored, original) {
		t.Fatal("a snapshot aliases the store or another snapshot")
	}
	first.Release()
	first.Zero() // repeated cleanup must be safe
	if !bytes.Equal(firstActive, make([]byte, vaultcrypto.KeyLen)) || !bytes.Equal(firstOlder, make([]byte, vaultcrypto.KeyLen)) {
		t.Fatal("Release did not wipe every owned backing array")
	}
	if len(first.DEKs) != 0 || first.Generation != 0 {
		t.Fatal("released snapshot remains usable")
	}
	if !bytes.Equal(secondActive, original) || !bytes.Equal(stored, original) {
		t.Fatal("Release wiped another owner")
	}
	generation := second.Generation
	s.Lock(testKey)
	if len(storedMap) != 0 || !bytes.Equal(stored, make([]byte, vaultcrypto.KeyLen)) {
		t.Fatal("Lock did not wipe its owned map and backing array")
	}
	if !bytes.Equal(secondActive, original) {
		t.Fatal("Lock mutated an in-flight owned snapshot")
	}
	if s.Valid(testKey, generation) {
		t.Fatal("locked snapshot still authorized")
	}
	second.Release()
	if !bytes.Equal(secondActive, make([]byte, vaultcrypto.KeyLen)) {
		t.Fatal("snapshot survived its owner's Release")
	}
	var absent *Session
	absent.Release()
}

func TestSessions_RevocationDuringRealCrypto(t *testing.T) {
	for _, revoke := range []string{"lock", "replace", "agent", "book", "expiry"} {
		t.Run(revoke, func(t *testing.T) {
			start := time.Now()
			var clock atomic.Int64
			s := New(DefaultTTL)
			s.now = func() time.Time { return start.Add(time.Duration(clock.Load())) }
			original := bytes.Repeat([]byte{0x37}, vaultcrypto.KeyLen)
			s.Unlock(testKey, map[string]DEK{"active": append(DEK(nil), original...)}, "active")
			defer s.Lock(testKey)
			plain := []byte("synthetic encrypted field")
			aad := []byte("active\x00entries/race\x00secret")
			ct, nonce, err := vaultcrypto.SealField(original, plain, aad)
			if err != nil {
				t.Fatal(err)
			}
			const workers = 8
			var acquired, completed sync.WaitGroup
			acquired.Add(workers)
			completed.Add(workers)
			begin := make(chan struct{})
			for i := 0; i < workers; i++ {
				go func() {
					defer completed.Done()
					sess, ok := s.Get(testKey)
					acquired.Done()
					if !ok {
						t.Error("snapshot missing before revocation")
						return
					}
					defer sess.Release()
					dek, _ := sess.Active()
					<-begin
					for j := 0; j < 30; j++ {
						got, err := vaultcrypto.OpenField(dek.Bytes(), ct, nonce, aad)
						if err != nil || !bytes.Equal(got, plain) {
							t.Error("revocation raced or corrupted real field decryption")
							return
						}
						newCT, newNonce, err := vaultcrypto.SealField(dek.Bytes(), got, aad)
						vaultcrypto.Zero(got)
						if err != nil {
							t.Error(err)
							return
						}
						check, err := vaultcrypto.OpenField(original, newCT, newNonce, aad)
						if err != nil || !bytes.Equal(check, plain) {
							t.Error("revocation caused a zero-key write")
						}
						vaultcrypto.Zero(check)
					}
					if s.Valid(testKey, sess.Generation) {
						t.Error("revoked snapshot remained authorized")
					}
					sess.Release()
					if !bytes.Equal(dek, make([]byte, vaultcrypto.KeyLen)) {
						t.Error("released worker key not zero")
					}
				}()
			}
			acquired.Wait()
			switch revoke {
			case "lock":
				s.Lock(testKey)
			case "replace":
				s.Unlock(testKey, map[string]DEK{"new": bytes.Repeat([]byte{0x91}, vaultcrypto.KeyLen)}, "new")
			case "agent":
				s.LockAgent(testKey.AgentID)
			case "book":
				s.LockBook(testKey)
			case "expiry":
				clock.Store(int64(DefaultTTL))
				s.sweep()
			}
			close(begin)
			completed.Wait()
		})
	}
}

func TestSessions_DeadlinesAndValidDoNotSlide(t *testing.T) {
	for _, check := range []string{"get", "status", "valid", "current", "sweep"} {
		t.Run(check, func(t *testing.T) {
			s, now := fixedClock(time.Now())
			stored := unlockTest(t, s, testKey)
			generation := s.Generation(testKey)
			_, deadline := s.Status(testKey)
			*now = now.Add(DefaultTTL - time.Nanosecond)
			if !s.Valid(testKey, generation) || !s.Current(testKey, generation) {
				t.Fatal("expired before the exact deadline")
			}
			_, afterValidation := s.Status(testKey)
			if !afterValidation.Equal(deadline) {
				t.Fatal("generation validation extended idle deadline")
			}
			*now = deadline
			switch check {
			case "get":
				if sess, ok := s.Get(testKey); ok {
					sess.Release()
					t.Fatal("Get accepted exact deadline")
				}
			case "status":
				if ok, _ := s.Status(testKey); ok {
					t.Fatal("Status accepted exact deadline")
				}
			case "valid":
				if s.Valid(testKey, generation) {
					t.Fatal("Valid accepted exact deadline")
				}
			case "current":
				if s.Current(testKey, generation) {
					t.Fatal("Current accepted exact deadline")
				}
			case "sweep":
				if s.sweep() != 1 {
					t.Fatal("sweep missed exact deadline")
				}
			}
			if !bytes.Equal(stored, make([]byte, len(stored))) {
				t.Fatal("expiry did not zero stored key")
			}
		})
	}
	start := time.Now()
	s := New(time.Hour)
	s.now = func() time.Time { return start }
	if expiry := s.Unlock(testKey, map[string]DEK{"k": testDEK(t)}, "k"); !expiry.Equal(start.Add(AbsoluteTTL)) {
		t.Fatal("long configured idle TTL bypassed absolute lifetime")
	}
	s.Lock(testKey)
}

func TestSessions_HumanScopeAndBookRevocation(t *testing.T) {
	s := New(DefaultTTL)
	first := testKey
	first.PrincipalID, first.SessionID = "principal-1", "session-1"
	second := first
	second.SessionID = "session-2"
	third := first
	third.PrincipalID = "principal-2"
	fourth := first
	fourth.AgentID = "agent-2"
	pending := first
	pending.SessionID = "pending"
	otherBook := first
	otherBook.CollectionID = "other-book"
	otherTenant := first
	otherTenant.TenantID = "other-tenant"
	unlockTest(t, s, first)
	for _, k := range []Key{testKey, second, third, fourth} {
		if snap, ok := s.Get(k); ok {
			snap.Release()
			t.Fatal("human unlock escaped its authenticated scope")
		}
	}
	for _, k := range []Key{second, third, fourth, otherBook, otherTenant} {
		unlockTest(t, s, k)
	}
	ticket := s.Generation(pending)
	if n := s.LockBook(first); n != 4 {
		t.Fatalf("LockBook removed %d sessions, want 4", n)
	}
	if s.Current(pending, ticket) {
		t.Fatal("LockBook left a pending attempt valid")
	}
	for _, k := range []Key{first, second, third, fourth} {
		if ok, _ := s.Status(k); ok {
			t.Fatal("LockBook missed an identity scope")
		}
	}
	for _, k := range []Key{otherBook, otherTenant} {
		if ok, _ := s.Status(k); !ok {
			t.Fatal("LockBook revoked a different physical book")
		}
		s.Lock(k)
	}
}

func TestSessions_ConditionalUnlockAndGenerationCleanup(t *testing.T) {
	for _, revoke := range []string{"lock", "book", "agent", "expiry", "replace"} {
		t.Run(revoke, func(t *testing.T) {
			s, now := fixedClock(time.Now())
			ticket := s.Generation(testKey)
			if ticket == 0 || !s.Current(testKey, ticket) || s.Valid(testKey, ticket) {
				t.Fatal("invalid pending generation semantics")
			}
			if s.Generation(testKey) != ticket {
				t.Fatal("Generation changed a current attempt")
			}
			switch revoke {
			case "lock":
				s.Lock(testKey)
			case "book":
				s.LockBook(testKey)
			case "agent":
				s.LockAgent(testKey.AgentID)
			case "expiry":
				*now = now.Add(AbsoluteTTL)
				s.sweep()
			case "replace":
				unlockTest(t, s, testKey)
			}
			stored := testDEK(t)
			deks := map[string]DEK{"late": stored}
			if _, ok := s.UnlockIfCurrent(testKey, ticket, deks, "late"); ok {
				t.Fatal("revoked attempt republished keys")
			}
			if len(deks) != 0 || !bytes.Equal(stored, make([]byte, len(stored))) {
				t.Fatal("failed conditional unlock did not consume and wipe keys")
			}
			newTicket := s.Generation(testKey)
			if newTicket == ticket || s.Current(testKey, ticket) {
				t.Fatal("generation reused after revocation/cleanup")
			}
			if _, ok := s.UnlockIfCurrent(testKey, newTicket, map[string]DEK{"k": testDEK(t)}, "k"); !ok {
				t.Fatal("fresh conditional unlock failed")
			}
			snap, ok := s.Get(testKey)
			if !ok {
				t.Fatal("successful conditional unlock did not publish")
			}
			defer snap.Release()
			if snap.Generation == ticket || snap.Generation == newTicket || !s.Valid(testKey, snap.Generation) {
				t.Fatal("unlock did not issue a distinct live generation")
			}
			s.Lock(testKey)
			if len(s.m) != 0 {
				t.Fatal("revocation left a permanent tombstone")
			}
		})
	}
	s, now := fixedClock(time.Now())
	s.Generation(testKey)
	*now = now.Add(AbsoluteTTL)
	s.sweep()
	if len(s.m) != 0 {
		t.Fatal("janitor retained abandoned no-key generation records")
	}
}

func TestSessions_AtomicBookInvalidation(t *testing.T) {
	s := New(DefaultTTL)
	other := testKey
	other.SessionID = "another-session"
	unlockTest(t, s, testKey)
	unlockTest(t, s, other)
	old := s.Generation(testKey)
	otherGeneration := s.Generation(other)
	current, ok := s.InvalidateBookIfCurrent(testKey, old)
	if !ok || current == old || !s.Current(testKey, current) || s.Valid(testKey, current) {
		t.Fatal("rotation transition did not install a fresh pending epoch")
	}
	if s.Valid(testKey, old) || s.Valid(other, otherGeneration) {
		t.Fatal("rotation transition left stale live scopes")
	}
	s.Lock(testKey)
	if _, ok := s.InvalidateBookIfCurrent(testKey, current); ok {
		t.Fatal("rotation transition undid a concurrent lock")
	}
	if len(s.m) != 0 {
		t.Fatal("rejected rotation transition registered a new attempt")
	}
}

func TestSessions_OperationSerializationAndCancellation(t *testing.T) {
	s := New(DefaultTTL)
	unlockTest(t, s, testKey)
	ticket := s.Generation(testKey)
	release := s.Serialize(testKey)
	defer release()
	otherScope := testKey
	otherScope.AgentID, otherScope.PrincipalID, otherScope.SessionID = "other-agent", "other-human", "other-session"
	ctx, cancel := context.WithCancel(context.Background())
	waiter := make(chan error, 1)
	go func() {
		waiter <- s.WithBookOperation(ctx, otherScope, func() error {
			return errors.New("same physical book ran concurrently")
		})
	}()
	cancel()
	select {
	case err := <-waiter:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waiting operation = %v, want cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled operation remained blocked")
	}

	independent := testKey
	independent.CollectionID = "independent"
	independentDone := make(chan error, 1)
	go func() {
		independentDone <- s.WithBookOperation(context.Background(), independent, func() error { return nil })
	}()
	select {
	case err := <-independentDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("book operation held global mutex while waiting on remote work")
	}
	locked := make(chan bool, 1)
	go func() { locked <- s.Lock(testKey) }()
	select {
	case ok := <-locked:
		if !ok || s.Current(testKey, ticket) {
			t.Fatal("lock failed to revoke operation epoch")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("lock waited for serialized network operation")
	}
	release()
	release() // caller cleanup is idempotent
	if len(s.operations) != 0 {
		t.Fatal("last release left a per-book mutex tombstone")
	}

	var active atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			k := testKey
			k.AgentID = fmt.Sprint(i)
			k.PrincipalID = fmt.Sprint(i)
			k.SessionID = fmt.Sprint(i)
			if err := s.WithBookOperation(context.Background(), k, func() error {
				if active.Add(1) != 1 {
					t.Error("physical-book operations overlapped across scopes")
				}
				active.Add(-1)
				return nil
			}); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if len(s.operations) != 0 {
		t.Fatal("completed concurrent operations left gates in memory")
	}
}

func newKeyForTest() (DEK, error) {
	b := make([]byte, 32)
	for i := range b {
		b[i] = byte(i)
	}
	return DEK(b), nil
}

func TestNew_defaultsTTL(t *testing.T) {
	if got := New(0).TTL(); got != DefaultTTL {
		t.Fatalf("TTL = %v, want %v", got, DefaultTTL)
	}
	if got := New(-time.Hour).TTL(); got != DefaultTTL {
		t.Fatalf("negative TTL = %v, want %v", got, DefaultTTL)
	}
}

// A data key must not be printable. These four paths — fmt, %#v, encoding/json,
// and slog — are how a value normally escapes a Go process, and this key opens
// every secret in the book.
func TestDEK_neverRendersKeyMaterial(t *testing.T) {
	raw := []byte("0123456789abcdef0123456789abcdef")
	dek := DEK(raw)
	secretHex := "30313233" // "0123" — a prefix of the key in %x form

	for name, got := range map[string]string{
		"%v":       fmt.Sprintf("%v", dek),
		"String()": dek.String(),
		"%#v":      fmt.Sprintf("%#v", dek),
		"%+v":      fmt.Sprintf("%+v", dek),
		"Sprint":   fmt.Sprint(dek),
	} {
		if got != "[redacted]" {
			t.Errorf("%s = %q, want [redacted]", name, got)
		}
	}

	blob, err := json.Marshal(dek)
	if err != nil {
		t.Fatal(err)
	}
	if string(blob) != `"[redacted]"` {
		t.Errorf("json.Marshal = %s, want \"[redacted]\"", blob)
	}
	// Also check when nested, which is how it would actually reach a response body.
	blob, err = json.Marshal(map[string]any{"dek": dek})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blob), "0123456789abcdef") {
		t.Errorf("nested json leaked the key: %s", blob)
	}

	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("unlocked", "dek", dek)
	logged := buf.String()
	if strings.Contains(logged, "0123456789abcdef") || strings.Contains(logged, secretHex) {
		t.Errorf("slog leaked the key: %s", logged)
	}
	if !strings.Contains(logged, "[redacted]") {
		t.Errorf("slog output missing redaction marker: %s", logged)
	}

	// Bytes() is the one deliberate escape hatch, for actual cryptography.
	if !bytes.Equal(dek.Bytes(), raw) {
		t.Error("Bytes() must expose the real key")
	}
}
