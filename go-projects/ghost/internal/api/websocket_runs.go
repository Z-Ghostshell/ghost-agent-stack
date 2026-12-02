package api

import (
	"sync"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

const (
	websocketRunRetention       = 10 * time.Minute
	websocketActiveRunRetention = 24 * time.Hour
)

type websocketRunState struct {
	dialogID       string
	ownerSessionID string
	userContent    string
	secretSend     bool
	createdAt      time.Time
	terminal       *agent.Envelope
	terminalAt     time.Time
	persisted      bool
}

type websocketRunKey struct {
	agentID string
	runID   string
}

type websocketRunRegistry struct {
	mu              sync.RWMutex
	byRun           map[websocketRunKey]*websocketRunState
	retention       time.Duration
	activeRetention time.Duration
}

func (r *websocketRunRegistry) Register(runID, agentID, dialogID, ownerSessionID, userContent string, now time.Time) bool {
	if runID == "" || agentID == "" || ownerSessionID == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	if r.byRun == nil {
		r.byRun = make(map[websocketRunKey]*websocketRunState)
	}
	key := websocketRunKey{agentID: agentID, runID: runID}
	if _, exists := r.byRun[key]; exists {
		return false
	}
	r.byRun[key] = &websocketRunState{
		dialogID: dialogID, ownerSessionID: ownerSessionID,
		userContent: userContent, createdAt: now,
	}
	return true
}

func (r *websocketRunRegistry) Rollback(runID, agentID, dialogID, ownerSessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := websocketRunKey{agentID: agentID, runID: runID}
	run := r.byRun[key]
	if run != nil && run.dialogID == dialogID && run.ownerSessionID == ownerSessionID && run.terminal == nil {
		delete(r.byRun, key)
	}
}

func (r *websocketRunRegistry) Belongs(runID, agentID, dialogID, ownerSessionID string) bool {
	if runID == "" || agentID == "" || dialogID == "" || ownerSessionID == "" {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	run := r.byRun[websocketRunKey{agentID: agentID, runID: runID}]
	return run != nil && run.dialogID == dialogID && run.ownerSessionID == ownerSessionID
}

func (r *websocketRunRegistry) UpdateContent(runID, agentID, dialogID, content string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run := r.byRun[websocketRunKey{agentID: agentID, runID: runID}]
	if run != nil && run.dialogID == dialogID && run.terminal == nil && !run.secretSend {
		run.userContent = content
	}
}

// MarkSecret replaces the stored user text with a stub so dialog persist cannot
// keep the paste. Later transcript updates are ignored.
func (r *websocketRunRegistry) MarkSecret(runID, agentID, dialogID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run := r.byRun[websocketRunKey{agentID: agentID, runID: runID}]
	if run == nil || run.dialogID != dialogID {
		return
	}
	run.secretSend = true
	run.userContent = tools.SecretSendUserStub
}

func (r *websocketRunRegistry) Finalize(env *agent.Envelope, now time.Time) (*websocketRunState, bool) {
	if env == nil || env.RunID == "" || env.AgentID == "" || !isRunTerminal(env) {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	run := r.byRun[websocketRunKey{agentID: env.AgentID, runID: env.RunID}]
	if run == nil || run.dialogID != env.DialogID || run.terminal != nil {
		return nil, false
	}
	terminal := *env
	run.terminal = &terminal
	run.terminalAt = now
	copy := *run
	return &copy, true
}

func (r *websocketRunRegistry) MarkPersisted(runID, agentID, dialogID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run := r.byRun[websocketRunKey{agentID: agentID, runID: runID}]
	if run != nil && run.dialogID == dialogID {
		run.persisted = true
	}
}

func (r *websocketRunRegistry) Terminal(runID, agentID, dialogID, ownerSessionID string, now time.Time) *agent.Envelope {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	run := r.byRun[websocketRunKey{agentID: agentID, runID: runID}]
	if run == nil || run.dialogID != dialogID || run.ownerSessionID != ownerSessionID || run.terminal == nil {
		return nil
	}
	terminal := *run.terminal
	return &terminal
}

func (r *websocketRunRegistry) pruneLocked(now time.Time) {
	retention := r.retention
	if retention <= 0 {
		retention = websocketRunRetention
	}
	activeRetention := r.activeRetention
	if activeRetention <= 0 {
		activeRetention = websocketActiveRunRetention
	}
	for key, run := range r.byRun {
		if run.terminal != nil {
			if now.Sub(run.terminalAt) >= retention {
				delete(r.byRun, key)
			}
			continue
		}
		if now.Sub(run.createdAt) >= activeRetention {
			delete(r.byRun, key)
		}
	}
}

func isRunTerminal(env *agent.Envelope) bool {
	return env.Done && (env.Type == "cancelled" || env.Type == "error" || (env.Type == "" && env.Message.Role == "assistant"))
}
