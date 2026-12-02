// Package passwordbook implements the Ghost side of the password book: a vault
// collection whose entries carry plaintext account metadata but ciphertext
// secrets.
//
// Ghost owns all of the cryptography. GhostVault stores the resulting blobs and
// never receives the passphrase or the data key, which is why unlocking is a
// Ghost-side concept: this package holds the unwrapped data keys in memory for a
// bounded window so approved operations need not re-prompt on every use.
package passwordbook

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

const (
	// DefaultTTL is how long an unlock survives without use.
	DefaultTTL = 15 * time.Minute
	// AbsoluteTTL caps an unlock even when it is continuously used. Only an
	// explicit fresh unlock may start another window.
	AbsoluteTTL = 30 * time.Minute
)

// DEK is an unwrapped data-encryption key.
//
// It exists as a named type purely to make accidental disclosure impossible. A
// []byte would render as a byte array in a log line or a JSON error body, and
// this key decrypts every secret in the book. The four methods below cover every
// path by which a value normally escapes a Go process — fmt, %#v, encoding/json,
// and slog — so a careless `slog.Info("...", "dek", dek)` prints a placeholder
// instead of key material. Reach for Bytes() only where the key is actually used.
type DEK []byte

func (DEK) String() string               { return "[redacted]" }
func (DEK) GoString() string             { return "[redacted]" }
func (DEK) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }
func (DEK) LogValue() slog.Value         { return slog.StringValue("[redacted]") }

// Bytes exposes the raw key for cryptographic use.
func (d DEK) Bytes() []byte { return []byte(d) }

// Key identifies one authenticated session's unlocked book. TenantID prevents a
// vault relink from reusing an old tenant's keys. PrincipalID and SessionID must
// come from trusted authentication context, never caller-selected tool params.
// Empty identity fields are reserved for internal callers, not a human grant.
type Key struct {
	AgentID      string
	TenantID     string
	CollectionID string
	PrincipalID  string
	SessionID    string
}

// Session is an owned snapshot of an unlocked book. Get copies the map and every
// key: lock/replacement can wipe the store without racing a caller's crypto.
// Callers must defer Release, must not share the snapshot across goroutines, and
// must check Sessions.Valid immediately before secret use/return or a remote
// write. Revocation does not recall a request already dispatched to a remote.
type Session struct {
	BookID string
	// DEKs is keyed by data-key id. A book holds more than one mid-rotation.
	DEKs map[string]DEK
	// ActiveDEKID names the key new and re-encrypted entries are sealed under.
	ActiveDEKID string
	// ExpiresAt is the earlier of the idle deadline and AbsoluteExpiresAt.
	ExpiresAt         time.Time
	AbsoluteExpiresAt time.Time
	// Generation binds this snapshot to one unlock, and is never reused.
	Generation uint64
}

// Active returns the data key new writes should use.
func (s *Session) Active() (DEK, bool) {
	d, ok := s.DEKs[s.ActiveDEKID]
	return d, ok
}

// DEKFor returns the data key an existing entry was sealed under. Entries name
// their own key so an interrupted rotation leaves every entry readable.
func (s *Session) DEKFor(dekID string) (DEK, bool) {
	d, ok := s.DEKs[dekID]
	return d, ok
}

// Release wipes this snapshot's keys, including their backing arrays. It is
// idempotent and nil-safe, but must not race a use of the same snapshot.
func (s *Session) Release() {
	if s == nil {
		return
	}
	for id, d := range s.DEKs {
		vaultcrypto.Zero(d)
		delete(s.DEKs, id)
	}
	s.DEKs = nil
	s.ActiveDEKID = ""
	s.Generation = 0
}

// Zero is an alias for Release.
func (s *Session) Zero() { s.Release() }

// A pending generation has no session yet. Its finite lifetime bounds abandoned
// unlock tickets; deleting it is safe because generation numbers are not reused.
type sessionState struct {
	session    *Session
	generation uint64
	expiresAt  time.Time
}

type bookKey struct {
	tenantID     string
	collectionID string
}

func physicalBook(k Key) bookKey {
	return bookKey{tenantID: k.TenantID, collectionID: k.CollectionID}
}

type bookOperation struct {
	ready chan struct{}
	refs  int // holder plus waiters; protected by Sessions.mu
}

// Sessions holds the unwrapped data keys of currently-unlocked books. It must be
// a process-wide singleton owned by the control plane, not a rebuilt per-agent
// tool registry. The map lock is never held during network calls or key use.
type Sessions struct {
	runtimeID  string
	mu         sync.Mutex
	m          map[Key]*sessionState
	operations map[bookKey]*bookOperation
	next       uint64
	ttl        time.Duration
	now        func() time.Time // injected for tests
}

// New returns a Sessions with the given idle TTL (DefaultTTL when <= 0).
func New(ttl time.Duration) *Sessions {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Sessions{
		runtimeID: uuid.NewString(),
		m:         map[Key]*sessionState{}, operations: map[bookKey]*bookOperation{},
		ttl: ttl, now: time.Now,
	}
}

// TTL returns the configured idle timeout.
func (s *Sessions) TTL() time.Duration { return s.ttl }

// nextGeneration is called under mu. Do not wrap to a formerly valid token.
func (s *Sessions) nextGeneration() uint64 {
	if s.next == ^uint64(0) {
		panic("passwordbook: generation exhausted")
	}
	s.next++
	return s.next
}

func (s *Sessions) remove(k Key) bool {
	state, ok := s.m[k]
	if !ok {
		return false
	}
	unlocked := state.session != nil
	state.session.Release()
	delete(s.m, k)
	return unlocked
}

// Sole returns the only live unlock for this agent, tenant, and collection.
// Zero or several matches refuse, so a secret send cannot borrow another human's book.
func (s *Sessions) Sole(agentID, tenantID, collectionID string) (Key, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	var found Key
	n := 0
	for k := range s.m {
		if k.AgentID != agentID || k.TenantID != tenantID || k.CollectionID != collectionID {
			continue
		}
		if s.current(k, now) == nil {
			continue
		}
		n++
		found = k
	}
	if n != 1 {
		return Key{}, false
	}
	return found, true
}

func (s *Sessions) current(k Key, now time.Time) *sessionState {
	state := s.m[k]
	if state != nil && !now.Before(state.expiresAt) {
		s.remove(k)
		return nil
	}
	return state
}

// Generation returns an epoch for an unlock/mutation attempt, even when locked.
// Capture before waiting on a book operation or starting KDF/network work, then
// use Current and UnlockIfCurrent. Lock, replacement and expiry revoke it.
// Pending epochs expire after AbsoluteTTL and are removed by the janitor.
func (s *Sessions) Generation(k Key) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if state := s.current(k, now); state != nil {
		return state.generation
	}
	generation := s.nextGeneration()
	s.m[k] = &sessionState{generation: generation, expiresAt: now.Add(AbsoluteTTL)}
	return generation
}

// Current checks an attempt epoch without extending it or requiring an unlock.
// Unlike Generation, this never creates a pending record.
func (s *Sessions) Current(k Key, generation uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.current(k, s.now())
	return state != nil && generation != 0 && state.generation == generation
}

// Unlock takes ownership of deks, including the map and backing arrays. Callers
// must not retain, reuse, mutate or wipe them afterwards. Replaced keys are
// wiped and old snapshots revoked. Request handlers should use UnlockIfCurrent
// instead so a lock during KDF/network work cannot be undone by a late unlock.
func (s *Sessions) Unlock(k Key, deks map[string]DEK, activeDEKID string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unlock(k, deks, activeDEKID)
}

func (s *Sessions) unlock(k Key, deks map[string]DEK, activeDEKID string) time.Time {
	s.remove(k)
	now := s.now()
	absolute := now.Add(AbsoluteTTL)
	expires := minTime(now.Add(s.ttl), absolute)
	generation := s.nextGeneration()
	s.m[k] = &sessionState{
		generation: generation, expiresAt: expires,
		session: &Session{
			DEKs: deks, ActiveDEKID: activeDEKID, ExpiresAt: expires,
			AbsoluteExpiresAt: absolute, Generation: generation,
		},
	}
	return expires
}

// UnlockIfCurrent publishes keys only if the attempt epoch is still current.
// It takes ownership on BOTH success and failure; rejected keys are wiped.
func (s *Sessions) UnlockIfCurrent(k Key, expected uint64, deks map[string]DEK, activeDEKID string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.current(k, s.now())
	if state == nil || expected == 0 || state.generation != expected {
		(&Session{DEKs: deks}).Release()
		return time.Time{}, false
	}
	return s.unlock(k, deks, activeDEKID), true
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// Get returns an independently owned key snapshot and slides the idle deadline,
// never beyond the absolute unlock deadline. Callers must defer Release. Status
// and grant validation must not call Get merely to keep an unlock alive.
func (s *Sessions) Get(k Key) (*Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	state := s.current(k, now)
	if state == nil || state.session == nil {
		return nil, false
	}
	sess := state.session
	sess.ExpiresAt = minTime(now.Add(s.ttl), sess.AbsoluteExpiresAt)
	state.expiresAt = sess.ExpiresAt
	owned := *sess
	owned.DEKs = make(map[string]DEK, len(sess.DEKs))
	for id, dek := range sess.DEKs {
		owned.DEKs[id] = append(DEK(nil), dek...)
	}
	return &owned, true
}

// Valid checks a snapshot/grant's unlock generation and deadlines without
// sliding them. Lock/replacement revokes immediately, but cannot interrupt an
// already-dispatched remote operation using an owned key copy.
func (s *Sessions) Valid(k Key, generation uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.current(k, s.now())
	return state != nil && state.session != nil && generation != 0 && state.generation == generation
}

// Status reports unlock state and expiry without extending the window.
func (s *Sessions) Status(k Key) (unlocked bool, expiresAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.current(k, s.now())
	if state == nil || state.session == nil {
		return false, time.Time{}
	}
	return true, state.expiresAt
}

// Lock revokes both unlock attempts and live snapshots immediately. Stored keys
// are wiped; callers own and must release their snapshots. Reports whether an
// unlocked session was present, not whether a pending attempt was revoked.
func (s *Sessions) Lock(k Key) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.remove(k)
}

// LockBook revokes every scope (including other agents) for the physical book.
// Use when keys/credentials change so another session cannot write with a stale
// key after rotation. It never waits for a serialized network operation.
func (s *Sessions) LockBook(k Key) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	book := physicalBook(k)
	n := 0
	for other := range s.m {
		if physicalBook(other) == book && s.remove(other) {
			n++
		}
	}
	return n
}

// InvalidateBookIfCurrent begins a rotation without losing a concurrent lock.
// It atomically checks the caller's epoch, revokes every physical-book scope,
// and returns a fresh pending epoch for the caller's final UnlockIfCurrent.
// Call only while holding the book operation gate, before changing storage.
func (s *Sessions) InvalidateBookIfCurrent(k Key, expected uint64) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	state := s.current(k, now)
	if state == nil || expected == 0 || state.generation != expected {
		return 0, false
	}
	book := physicalBook(k)
	for other := range s.m {
		if physicalBook(other) == book {
			s.remove(other)
		}
	}
	generation := s.nextGeneration()
	s.m[k] = &sessionState{generation: generation, expiresAt: now.Add(AbsoluteTTL)}
	return generation, true
}

// LockAgent revokes an agent's unlocks and pending attempts on stop/relink.
func (s *Sessions) LockAgent(agentID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for k := range s.m {
		if k.AgentID == agentID && s.remove(k) {
			n++
		}
	}
	return n
}

// acquireOperation serializes physical-book changes across agents and human
// scopes, while allowing unrelated books and revocations to proceed. Holders
// and waiters keep the gate alive; the last release deletes it, not a tombstone.
func (s *Sessions) acquireOperation(ctx context.Context, k Key) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	book := physicalBook(k)
	s.mu.Lock()
	op := s.operations[book]
	if op == nil {
		op = &bookOperation{ready: make(chan struct{}, 1)}
		op.ready <- struct{}{}
		s.operations[book] = op
	}
	op.refs++
	s.mu.Unlock()

	dropRef := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		op.refs--
		if op.refs == 0 {
			delete(s.operations, book)
		}
	}
	select {
	case <-ctx.Done():
		dropRef()
		return nil, ctx.Err()
	case <-op.ready:
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			op.ready <- struct{}{}
			dropRef()
		})
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// Serialize acquires the physical-book operation gate. Defer the returned
// release immediately. This is NOT reentrant; use WithBookOperation when a
// canceled request must be able to stop waiting. Neither API pins an unlock:
// obtain/check the generation separately before decrypting or committing.
func (s *Sessions) Serialize(k Key) func() {
	release, _ := s.acquireOperation(context.Background(), k)
	return release
}

// WithBookOperation runs fn under the physical-book operation gate. The global
// map lock is not held during fn. The callback must not acquire this gate again.
func (s *Sessions) WithBookOperation(ctx context.Context, k Key, fn func() error) error {
	release, err := s.acquireOperation(ctx, k)
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

// sweep evicts expired sessions and abandoned pending epochs. Get, Current,
// Valid and Status also evict lazily. Reports unlocked sessions removed.
func (s *Sessions) sweep() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	n := 0
	for k, state := range s.m {
		if !now.Before(state.expiresAt) && s.remove(k) {
			n++
		}
	}
	return n
}

// RunJanitor sweeps expired sessions until done closes. Start once per process.
func (s *Sessions) RunJanitor(done <-chan struct{}) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			if n := s.sweep(); n > 0 {
				slog.Debug("passwordbook: swept expired unlock sessions", "count", n)
			}
		}
	}
}

// compile-time proof that DEK cannot leak through the usual escape hatches.
var (
	_ slog.LogValuer = DEK(nil)
	_ json.Marshaler = DEK(nil)
)
