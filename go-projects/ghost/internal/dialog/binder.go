package dialog

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Source values for Entry.Source. Kept as strings to stay open to future
// transports (e.g. cron-triggered conversations) without a typed enum.
const (
	SourceWS          = "ws"
	SourceSSE         = "sse"
	SourceSlack       = "slack"
	SourceRemoteAdmin = "remote_admin"
)

// Binder is the single resolution point for the WS, SSE, and Slack entry
// points. It either reuses an existing live dialog matching (source,
// sessionKey) — or, when none is found, lazy-creates one with the configured
// TTL. The same instance is shared across all transports of a single agent.
type Binder struct {
	ix         *Index
	ttlSeconds int
	now        func() time.Time // injected for tests; defaults to time.Now.
	makeID     func() string    // injected for tests; defaults to UUIDv4.
}

// NewBinder returns a Binder writing into ix. ttlSeconds must be > 0; pass
// the agent's DialogTTLSeconds.
func NewBinder(ix *Index, ttlSeconds int) *Binder {
	if ttlSeconds <= 0 {
		ttlSeconds = DefaultDialogTTLSeconds
	}
	return &Binder{
		ix:         ix,
		ttlSeconds: ttlSeconds,
		now:        time.Now,
		makeID:     func() string { return uuid.NewString() },
	}
}

// Resolve returns the Entry that should be associated with the next inbound
// turn. The lookup order is:
//
//  1. explicit dialogID (when non-empty): must exist and not be expired,
//     otherwise the call returns an error so the transport can surface a
//     404 to the client (per docs/dialog-api.md).
//  2. (source, sessionKey): the most recently updated live entry.
//  3. lazy-create a new entry with TTL = ttlSeconds.
//
// The Binder itself does not touch GhostVault; the transport calls
// VaultWriter after the assistant turn completes.
func (b *Binder) Resolve(source, sessionKey, explicitDialogID string) (*Entry, error) {
	if source == "" {
		return nil, errors.New("dialog: binder: source is required")
	}
	now := b.now()
	if explicitDialogID != "" {
		e, err := b.ix.FindByIDAndKind(explicitDialogID, KindUser)
		if err != nil {
			return nil, fmt.Errorf("dialog: explicit id %q: %w", explicitDialogID, err)
		}
		if e.Expired(now) {
			return nil, fmt.Errorf("dialog: %q expired at %s", explicitDialogID, e.ExpiresAt.UTC())
		}
		return e, nil
	}
	if sessionKey != "" {
		if e, err := b.ix.FindBySessionKey(source, sessionKey, now); err == nil {
			return e, nil
		}
	}
	entry := Entry{
		ID:         b.makeID(),
		Kind:       KindUser,
		Source:     source,
		SessionKey: sessionKey,
		CreatedAt:  now,
		UpdatedAt:  now,
		ExpiresAt:  now.Add(time.Duration(b.ttlSeconds) * time.Second),
	}
	return b.ix.Create(entry)
}

// CreateExplicit forces a new dialog regardless of session_key reuse. The
// REST POST /api/agents/{id}/dialogs endpoint goes through this so a "New
// dialog" click is always honored even when an old dialog still matches.
func (b *Binder) CreateExplicit(source, sessionKey, title, mode string) (*Entry, error) {
	return b.CreateExplicitKind(KindUser, source, sessionKey, title, mode)
}

// CreateExplicitKind forces a new dialog of the requested kind. Callers must
// enforce authorization before selecting a non-user kind. mode is stored as
// note unless it is exactly chat; remote-admin dialogs pass "".
func (b *Binder) CreateExplicitKind(kind Kind, source, sessionKey, title, mode string) (*Entry, error) {
	now := b.now()
	entry := Entry{
		ID:         b.makeID(),
		Kind:       kind,
		Source:     source,
		SessionKey: sessionKey,
		Title:      title,
		Mode:       EffectiveMode(mode),
		CreatedAt:  now,
		UpdatedAt:  now,
		ExpiresAt:  now.Add(time.Duration(b.ttlSeconds) * time.Second),
	}
	return b.ix.Create(entry)
}

// Index returns the underlying index for callers (REST handlers, syscalls)
// that need read access without going through the binder.
func (b *Binder) Index() *Index { return b.ix }
