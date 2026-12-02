package api

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialog"
)

// dialogTurn buffers an inbound user turn until its matching assistant terminal
// envelope arrives. runID distinguishes overlapping turns in the same dialog;
// an empty runID retains the legacy single-pending-turn behavior.
type dialogTurn struct {
	runID    string
	dialogID string
	content  string
	secret   bool
	at       time.Time
}

type dialogRunKey struct {
	agentID string
	runID   string
}

type pendingDialogTurns struct {
	mu     sync.Mutex
	byRun  map[dialogRunKey]*dialogTurn
	legacy map[string]*dialogTurn
}

// dialogPersistenceLock serializes persistence per dialog without allowing a
// stalled Vault request to block unrelated conversations.
type dialogPersistenceLock struct {
	mu       sync.Mutex
	byDialog map[string]*dialogPersistenceEntry
}

type dialogPersistenceEntry struct {
	mu   sync.Mutex
	refs int
}

func (l *dialogPersistenceLock) Lock() func() {
	return l.LockDialog("")
}

func (l *dialogPersistenceLock) LockDialog(dialogID string) func() {
	l.mu.Lock()
	if l.byDialog == nil {
		l.byDialog = make(map[string]*dialogPersistenceEntry)
	}
	entry := l.byDialog[dialogID]
	if entry == nil {
		entry = &dialogPersistenceEntry{}
		l.byDialog[dialogID] = entry
	}
	entry.refs++
	l.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		l.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(l.byDialog, dialogID)
		}
		l.mu.Unlock()
	}
}

func (p *pendingDialogTurns) Store(agentID string, t *dialogTurn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if t.runID == "" {
		if p.legacy == nil {
			p.legacy = make(map[string]*dialogTurn)
		}
		p.legacy[agentID] = t
		return
	}
	if p.byRun == nil {
		p.byRun = make(map[dialogRunKey]*dialogTurn)
	}
	p.byRun[dialogRunKey{agentID: agentID, runID: t.runID}] = t
}

func (p *pendingDialogTurns) UpdateContent(agentID, runID, dialogID, content string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	turn := p.legacy[agentID]
	if runID != "" {
		turn = p.byRun[dialogRunKey{agentID: agentID, runID: runID}]
	}
	if turn != nil && turn.dialogID == dialogID && !turn.secret {
		turn.content = content
	}
}

func (p *pendingDialogTurns) Take(agentID, runID, dialogID string) *dialogTurn {
	p.mu.Lock()
	defer p.mu.Unlock()
	if runID == "" {
		out := p.legacy[agentID]
		if out == nil || out.dialogID != dialogID {
			return nil
		}
		delete(p.legacy, agentID)
		return out
	}
	key := dialogRunKey{agentID: agentID, runID: runID}
	out := p.byRun[key]
	if out == nil || out.dialogID != dialogID {
		return nil
	}
	delete(p.byRun, key)
	return out
}

func (p *pendingDialogTurns) Discard(agentID, runID, dialogID string) {
	_ = p.Take(agentID, runID, dialogID)
}

// resolveDialog wraps binder.Resolve with a graceful fallback: if no binder
// is configured for this agent (dialogs disabled), or if Resolve fails,
// returns "" so the activation proceeds without a dialog id. Explicit
// dialog_id from the client is forwarded as-is.
func resolveDialog(binder *dialog.Binder, source, sessionKey, explicitID string, log *slog.Logger) string {
	if binder == nil {
		return ""
	}
	entry, err := binder.Resolve(source, sessionKey, explicitID)
	if err != nil {
		log.Warn("dialog: resolve failed", "source", source, "session_key", sessionKey, "explicit_id", explicitID, "error", err)
		return ""
	}
	return entry.ID
}

// persistDialogTurn bumps the index turn counter and upserts the turn body to
// the vault. All errors are logged but never bubble up — the user already saw
// the assistant reply over the transport. Operators can recover via the next
// turn's write or via syscall.dialog.read once the vault is back.
//
// When the vault upsert fails (or the writer is not configured), the index bump
// is reverted so turn_count stays aligned with persisted bodies. Leaving a
// bump without a body makes the next briefing inject read-error placeholders
// and drops prior dialog context.
func persistDialogTurn(ctx context.Context, ix *dialog.Index, writer *dialog.VaultWriter, dialogID, user, assistant string, log *slog.Logger) bool {
	if ix == nil {
		return false
	}
	now := time.Now()
	turnN, err := ix.BumpTurn(dialogID, user, now)
	if err != nil {
		log.Warn("dialog: bump turn", "dialog_id", dialogID, "error", err)
		return false
	}
	revert := func(reason string, upsertErr error) {
		if rerr := ix.RevertTurn(dialogID); rerr != nil {
			log.Warn("dialog: revert turn after failed persist", "dialog_id", dialogID, "turn", turnN, "reason", reason, "revert_error", rerr, "error", upsertErr)
			return
		}
		if upsertErr != nil {
			log.Warn("dialog: vault upsert", "dialog_id", dialogID, "turn", turnN, "error", upsertErr)
			return
		}
		log.Warn("dialog: skip vault persist", "dialog_id", dialogID, "turn", turnN, "reason", reason)
	}
	if writer == nil || !writer.Configured() {
		revert("vault writer not configured", nil)
		return false
	}
	entry, err := ix.FindByID(dialogID)
	if err != nil {
		revert("re-read entry failed", err)
		return false
	}
	if err := writer.UpsertTurn(ctx, dialogID, turnN, now, user, assistant, entry.ExpiresAt); err != nil {
		revert("vault upsert failed", err)
		return false
	}
	// Slide older turn documents to the new ExpiresAt. Skip on the first
	// turn (nothing prior to renew). Failures are logged only — the new
	// turn already has the sliding expiry; forget-policy TTL is the floor.
	if turnN > 1 {
		if err := writer.RefreshDialogExpiry(ctx, dialogID, entry.ExpiresAt); err != nil {
			log.Warn("dialog: vault refresh expiry", "dialog_id", dialogID, "error", err)
		}
	}
	return true
}
