package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/chanctx"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialog"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialogctx"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/memory"
	ghostotel "github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/otel"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/promptdebug"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/skills"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/usage"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// ModelOverride holds ephemeral model configuration that overrides config.md values.
// Zero-value fields mean "use the base config". The override is not persisted
// and is lost on agent stop or process restart.
type ModelOverride struct {
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model,omitempty"`
	WhisperModel string `json:"whisper_model,omitempty"`
}

// Agent represents a single running agent with its main loop.
type Agent struct {
	ID     string
	Config types.AgentConfig
	Status types.AgentStatus

	configLoader         *config.Loader
	llmProvider          llm.Provider
	llmRegistry          *llm.Registry
	toolRegistry         *tools.Registry
	memory               memory.Provider
	dialogLoader         *dialog.Loader
	tokenTracker         *usage.Tracker
	skillCatalog         *skills.Catalog
	skillState           skills.StateProvider
	emitter              events.Emitter
	worldCtx             WorldContext
	knowledgeFetcher     func() string
	taskSummaryFetcher   func() *TaskSummary
	whisperProvider      llm.Provider
	promptDebugDir       string
	promptCaptureStarted time.Time // guarded by promptCaptureMu
	actionEnvSnapshot    ActionEnvSnapshot

	globalModelOverride func() *ModelOverride

	// modelOverride holds an ephemeral provider/model override (nil = use Config values).
	// Written via ApplyModelOverride; read lock-free from the hot loop.
	modelOverride atomic.Pointer[ModelOverride]
	// modelMu guards Config LLM fields and baseModel after creation.
	// Hot reload of config.md re-resolves tiers into those fields.
	modelMu sync.RWMutex
	// baseModel is the config.md model triple, captured at creation and
	// refreshed when the archetype config reloads.
	baseModel ModelOverride

	inbox                   chan *Envelope
	started                 time.Time
	savesSinceConsolidation int

	// Ghost Whisper deduplication (heartbeat goroutine only).
	lastWhisperFingerprint [32]byte
	lastWhisperOutcome     whisperOutcome
	lastWhisperCallAt      time.Time

	mu          sync.RWMutex
	cancel      context.CancelFunc
	runCtx      context.Context
	activeRun   *activationRun
	queuedRuns  map[string]*queuedRun
	subscribers map[chan *Envelope]struct{}
	observers   map[chan *Envelope]struct{}
	log         *slog.Logger
}

// Envelope wraps a message with routing metadata.
type Envelope struct {
	AgentID            string        `json:"agent_id"`
	RunID              string        `json:"run_id,omitempty"`
	Message            types.Message `json:"message"`
	Done               bool          `json:"done,omitempty"`
	Type               string        `json:"type,omitempty"`
	DisabledToolGroups []string      `json:"-"`
	// DialogMode is "chat" or "note", filled by the transport from the dialog
	// index. Chat turns use a lean assistant prompt and never see vault tools.
	DialogMode string                  `json:"-"`
	ChannelCtx *chanctx.ChannelContext `json:"-"`
	// ControlToken is set when a chat control token (e.g. <<whisper>>) rewrote this
	// turn; used for telemetry only, not serialized to API clients.
	ControlToken string `json:"-"`
	// DialogID, when set on an inbound user turn, binds this activation to a
	// specific dialog thread. The transport layer fills this via dialog.Binder
	// before calling Agent.Send. Outbound assistant envelopes carry the same
	// id so the client can route the reply back into the same thread.
	// See internal/dialog and docs/dialog.md.
	DialogID string `json:"dialog_id,omitempty"`
	// SecretSend is an explicit composer action. The model may read the paste
	// for this activation only. Dialog, briefing, and turn memory store a stub.
	SecretSend bool `json:"secret_send,omitempty"`
}

type queuedRun struct {
	dialogID string
	canceled bool
}

type activationRun struct {
	id        string
	dialogID  string
	cancel    context.CancelCauseFunc
	canceled  bool
	committed bool
}

type runIdentity struct {
	id       string
	dialogID string
}

var errRunCancelled = errors.New("agent run cancelled")

type runContextKey struct{}

type runContextValue struct {
	id       string
	dialogID string
}

// WorldContext carries world-level markdown that is prepended to every agent's
// system prompt. Populated from the world directory's world.md, laws.md, ghost-whisper.md,
// and tools.md.
type WorldContext struct {
	WorldMD               string
	LawsMD                string
	GhostWhisperMD        string
	MemoryConsolidationMD string
	ToolsMD               string
}

// TaskBrief is a lightweight summary of a single task for Ghost Whisper.
type TaskBrief struct {
	ID          string
	Title       string
	Description string
	Template    string
	Priority    int
	Attempts    int
	Created     time.Time
	Updated     time.Time
}

// TaskSummary holds pre-fetched task queue state for Ghost Whisper.
type TaskSummary struct {
	Intake        []TaskBrief // tasks awaiting intake information
	Todo          []TaskBrief
	Wip           []TaskBrief
	Done          []TaskBrief // finished/cancelled tasks — used by Ghost Whisper to avoid re-creating
	FinishedToday int
}

// SkillBrief is a lightweight summary of an active skill for the briefing.
type SkillBrief struct {
	Name        string
	Description string
}

// AgentSnapshot bundles all pre-fetched dynamic state for a single tick evaluation.
// Fetched once per tick and shared between Ghost Whisper and the agent think-act loop.
type AgentSnapshot struct {
	Goal      string
	Calling   string // calling.md content for Ghost Whisper
	Tasks     *TaskSummary
	Skills    []SkillBrief
	Knowledge string
	Memory    string
	// ActiveDialog is the rendered <active_dialog>...</active_dialog> block
	// for the dialog bound to this activation (empty when no dialog or when
	// the loader returned no turns). Injected by handleMessageWithSnapshot
	// via a Loader.Recent call when env.DialogID is set.
	ActiveDialog string
}

func (s *AgentSnapshot) needsEvaluation() bool {
	if s.Tasks != nil && (len(s.Tasks.Todo) > 0 || len(s.Tasks.Intake) > 0 || len(s.Tasks.Wip) > 0) {
		return true
	}
	return false
}

// Deps bundles all dependencies needed to construct an agent.
type Deps struct {
	ConfigLoader *config.Loader
	LLMProvider  llm.Provider
	LLMRegistry  *llm.Registry // for dynamic provider resolution on model override
	// GlobalModelOverride returns the control-plane global patch (nil if unset).
	// Empty fields in the patch mean "use config.md" for that field. Per-agent
	// overrides take precedence over global when both apply.
	GlobalModelOverride func() *ModelOverride
	ToolRegistry        *tools.Registry
	Memory              memory.Provider
	DialogLoader        *dialog.Loader
	TokenTracker        *usage.Tracker
	SkillCatalog        *skills.Catalog
	SkillState          skills.StateProvider
	EventEmitter        events.Emitter
	World               WorldContext
	KnowledgeFetcher    func() string
	TaskSummaryFetcher  func() *TaskSummary
	WhisperProvider     llm.Provider
	PromptDebugDir      string
	ActionEnvSnapshot   ActionEnvSnapshot
}

func New(cfg types.AgentConfig, deps Deps) *Agent {
	return &Agent{
		ID:     cfg.ID,
		Config: cfg,
		Status: types.AgentStatusStopped,
		baseModel: ModelOverride{
			Provider:     cfg.LLMProvider,
			Model:        cfg.LLMModel,
			WhisperModel: cfg.WhisperModel,
		},
		configLoader:         deps.ConfigLoader,
		llmProvider:          deps.LLMProvider,
		llmRegistry:          deps.LLMRegistry,
		toolRegistry:         deps.ToolRegistry,
		memory:               deps.Memory,
		dialogLoader:         deps.DialogLoader,
		tokenTracker:         deps.TokenTracker,
		skillCatalog:         deps.SkillCatalog,
		skillState:           deps.SkillState,
		emitter:              deps.EventEmitter,
		worldCtx:             deps.World,
		knowledgeFetcher:     deps.KnowledgeFetcher,
		taskSummaryFetcher:   deps.TaskSummaryFetcher,
		whisperProvider:      deps.WhisperProvider,
		promptDebugDir:       deps.PromptDebugDir,
		promptCaptureStarted: time.Now(),
		actionEnvSnapshot:    deps.ActionEnvSnapshot,
		globalModelOverride:  deps.GlobalModelOverride,
		inbox:                make(chan *Envelope, 64),
		started:              time.Now(),
		queuedRuns:           make(map[string]*queuedRun),
		subscribers:          make(map[chan *Envelope]struct{}),
		observers:            make(map[chan *Envelope]struct{}),
		log:                  slog.With("agent_id", cfg.ID),
	}
}

// SetToolRegistry replaces the agent's tool registry (e.g. after config.md hot-reload).
// Caller must ensure the registry is not in use concurrently during the swap.
func (a *Agent) SetToolRegistry(reg *tools.Registry) {
	a.mu.Lock()
	a.toolRegistry = reg
	a.mu.Unlock()
}

// SetDialogLoader attaches dialog transcript loading after CreateAgent skipped
// wiring because config.md had dialog_context off (or was empty).
func (a *Agent) SetDialogLoader(l *dialog.Loader) {
	a.mu.Lock()
	a.dialogLoader = l
	a.mu.Unlock()
}

// ToolSpecs returns the current tool specifications (for tests and observability).
func (a *Agent) ToolSpecs() []types.ToolSpec {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.toolRegistry.Specs()
}

func (a *Agent) effectiveGlobal() *ModelOverride {
	if a.globalModelOverride == nil {
		return nil
	}
	return a.globalModelOverride()
}

// effectiveBaseWithoutPerAgent is config.md merged with the global patch (when set),
// used as the base for per-agent ApplyModelOverride merges.
func (a *Agent) effectiveBaseWithoutPerAgent() ModelOverride {
	g := a.effectiveGlobal()
	prov, mod, whisper := a.configLLM()
	if g != nil {
		if g.Provider != "" {
			prov = g.Provider
		}
		if g.Model != "" {
			mod = g.Model
		}
	}
	var wh string
	if g != nil && g.WhisperModel != "" {
		wh = g.WhisperModel
	} else if s := strings.TrimSpace(whisper); s != "" {
		wh = s
	} else {
		wh = mod
	}
	return ModelOverride{Provider: prov, Model: mod, WhisperModel: wh}
}

// ApplyConfigModel stores a freshly resolved config.md model triple.
// A per-agent override, when set, still wins over these values.
func (a *Agent) ApplyConfigModel(provider, model, whisper string) {
	a.modelMu.Lock()
	defer a.modelMu.Unlock()
	if provider != "" {
		a.Config.LLMProvider = provider
	}
	a.Config.LLMModel = model
	a.Config.WhisperModel = whisper
	a.baseModel = ModelOverride{
		Provider:     a.Config.LLMProvider,
		Model:        model,
		WhisperModel: whisper,
	}
}

func (a *Agent) configLLM() (provider, model, whisper string) {
	a.modelMu.RLock()
	defer a.modelMu.RUnlock()
	return a.Config.LLMProvider, a.Config.LLMModel, a.Config.WhisperModel
}

// ApplyModelOverride stores an ephemeral model override. Fields with non-empty
// values replace the base config; empty fields are filled from the current
// effective values so the full triple (provider, model, whisper_model) is always set.
func (a *Agent) ApplyModelOverride(o ModelOverride) {
	cur := a.modelOverride.Load()
	merged := a.effectiveBaseWithoutPerAgent()
	if cur != nil {
		if cur.Provider != "" {
			merged.Provider = cur.Provider
		}
		if cur.Model != "" {
			merged.Model = cur.Model
		}
		if cur.WhisperModel != "" {
			merged.WhisperModel = cur.WhisperModel
		}
	}
	if o.Provider != "" {
		merged.Provider = o.Provider
	}
	if o.Model != "" {
		merged.Model = o.Model
	}
	if o.WhisperModel != "" {
		merged.WhisperModel = o.WhisperModel
	}
	a.modelOverride.Store(&merged)
	a.log.Info("model override applied",
		"provider", merged.Provider, "model", merged.Model, "whisper_model", merged.WhisperModel)
}

// ResetModelOverride clears any ephemeral model override, reverting to config.md values.
func (a *Agent) ResetModelOverride() {
	a.modelOverride.Store(nil)
	a.log.Info("model override reset to base config")
}

// ModelOverrideSnapshot returns the current override (nil if none is active).
func (a *Agent) ModelOverrideSnapshot() *ModelOverride {
	return a.modelOverride.Load()
}

// BaseModelConfig returns the config.md model values (creation, then reload).
func (a *Agent) BaseModelConfig() ModelOverride {
	a.modelMu.RLock()
	defer a.modelMu.RUnlock()
	return a.baseModel
}

// EffectiveLLMProvider returns the active provider name (per-agent > global > config).
func (a *Agent) EffectiveLLMProvider() string {
	if per := a.modelOverride.Load(); per != nil {
		return per.Provider
	}
	if g := a.effectiveGlobal(); g != nil && g.Provider != "" {
		return g.Provider
	}
	provider, _, _ := a.configLLM()
	return provider
}

// EffectiveLLMModel returns the active model ID (per-agent > global > config).
func (a *Agent) EffectiveLLMModel() string {
	if per := a.modelOverride.Load(); per != nil {
		return per.Model
	}
	if g := a.effectiveGlobal(); g != nil && g.Model != "" {
		return g.Model
	}
	_, model, _ := a.configLLM()
	return model
}

// EffectiveWhisperModel returns the whisper model: per-agent > global >
// config whisper_model, else effective main model.
func (a *Agent) EffectiveWhisperModel() string {
	if per := a.modelOverride.Load(); per != nil && per.WhisperModel != "" {
		return per.WhisperModel
	}
	if g := a.effectiveGlobal(); g != nil && g.WhisperModel != "" {
		return g.WhisperModel
	}
	_, _, whisper := a.configLLM()
	if s := strings.TrimSpace(whisper); s != "" {
		return s
	}
	return a.EffectiveLLMModel()
}

// effectiveProvider resolves the llm.Provider for the main think-act loop.
// When an override changes the provider name, it resolves from the registry.
func (a *Agent) effectiveProvider() (llm.Provider, error) {
	baseProvider, _, _ := a.configLLM()
	if a.EffectiveLLMProvider() == baseProvider {
		return a.llmProvider, nil
	}
	if a.llmRegistry == nil {
		return a.llmProvider, nil
	}
	return a.llmRegistry.Get(a.EffectiveLLMProvider())
}

// effectiveWhisperProvider resolves the llm.Provider for Ghost Whisper / consolidation.
// Whisper follows the main provider override (matching default behavior where
// whisperProvider == llmProvider).
func (a *Agent) effectiveWhisperProvider() (llm.Provider, error) {
	baseProvider, _, _ := a.configLLM()
	if a.EffectiveLLMProvider() == baseProvider {
		return a.whisperProvider, nil
	}
	if a.llmRegistry == nil {
		return a.whisperProvider, nil
	}
	return a.llmRegistry.Get(a.EffectiveLLMProvider())
}

// GreetingText returns the expanded greeting.md content (empty if not configured).
func (a *Agent) GreetingText() string {
	return a.configLoader.Get().Greeting
}

// ConfigMD returns the expanded config.md content (provider, limits, tool access, etc.).
func (a *Agent) ConfigMD() string {
	if a.configLoader == nil {
		return ""
	}
	return a.configLoader.Get().Config
}

// Send delivers a message to the agent's inbox. It returns false when the
// agent is not running or a correlated run ID is already queued or active, so
// callers never wait forever and client-controlled IDs cannot alias another
// activation's cancellation state.
func (a *Agent) Send(env *Envelope) bool {
	if env == nil {
		return false
	}

	a.mu.Lock()
	ctx := a.runCtx
	status := a.Status
	if ctx == nil {
		if status == types.AgentStatusStopped && a.cancel != nil {
			a.mu.Unlock()
			return false
		}
		ctx = context.Background()
	} else if ctx.Err() != nil {
		a.mu.Unlock()
		return false
	}
	if env.RunID != "" {
		_, queued := a.queuedRuns[env.RunID]
		active := a.activeRun != nil && a.activeRun.id == env.RunID
		if queued || active {
			a.mu.Unlock()
			return false
		}
		a.queuedRuns[env.RunID] = &queuedRun{dialogID: env.DialogID}
	}
	a.mu.Unlock()

	select {
	case a.inbox <- env:
		return true
	case <-ctx.Done():
		if env.RunID != "" {
			a.mu.Lock()
			delete(a.queuedRuns, env.RunID)
			a.mu.Unlock()
		}
		return false
	}
}

// CancelRun cancels the active activation only when both identities match.
// It is safe to call repeatedly; only the first matching call returns true.
func (a *Agent) CancelRun(runID, dialogID string) bool {
	if runID == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	run := a.activeRun
	if run != nil && run.id == runID && run.dialogID == dialogID && !run.canceled && !run.committed {
		run.canceled = true
		run.cancel(errRunCancelled)
		return true
	}
	queued := a.queuedRuns[runID]
	if queued == nil || queued.dialogID != dialogID || queued.canceled {
		return false
	}
	queued.canceled = true
	return true
}

func (a *Agent) commitRun(run *activationRun) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if run == nil || a.activeRun != run || run.canceled {
		return false
	}
	run.committed = true
	return true
}

func (a *Agent) startRun(ctx context.Context, runID, dialogID string) (context.Context, *activationRun, bool) {
	if runID == "" {
		return ctx, nil, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	queued := a.queuedRuns[runID]
	if queued == nil || queued.dialogID != dialogID {
		return ctx, nil, false
	}
	delete(a.queuedRuns, runID)
	if queued.canceled {
		return ctx, nil, true
	}
	runCtx, cancel := context.WithCancelCause(ctx)
	runCtx = context.WithValue(runCtx, runContextKey{}, runContextValue{id: runID, dialogID: dialogID})
	run := &activationRun{id: runID, dialogID: dialogID, cancel: cancel}
	a.activeRun = run
	return runCtx, run, false
}

func (a *Agent) broadcastCancellation(runID, dialogID string) {
	ctx := context.WithValue(context.Background(), runContextKey{}, runContextValue{id: runID, dialogID: dialogID})
	a.emitEvent(ctx, types.EventKindRunCancelled, types.ImportanceNormal,
		map[string]any{"run_id": runID, "dialog_id": dialogID}, "")
	a.broadcast(&Envelope{
		AgentID:  a.ID,
		RunID:    runID,
		DialogID: dialogID,
		Type:     "cancelled",
		Done:     true,
		Message:  types.Message{Role: "assistant", Timestamp: time.Now()},
	})
}

func (a *Agent) finishRun(run *activationRun) {
	a.mu.Lock()
	if run == nil || a.activeRun != run {
		a.mu.Unlock()
		return
	}
	a.activeRun = nil
	cancelled := run.canceled
	committed := run.committed
	a.mu.Unlock()
	if cancelled && !committed {
		a.broadcastCancellation(run.id, run.dialogID)
	}
}

func (a *Agent) stopRuns() []runIdentity {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stopRunsLocked()
}

func (a *Agent) stopRunsLocked() []runIdentity {
	runs := make([]runIdentity, 0, len(a.queuedRuns)+1)
	if run := a.activeRun; run != nil && !run.committed {
		run.committed = true
		run.cancel(context.Canceled)
		runs = append(runs, runIdentity{id: run.id, dialogID: run.dialogID})
	}
	for id, run := range a.queuedRuns {
		runs = append(runs, runIdentity{id: id, dialogID: run.dialogID})
		delete(a.queuedRuns, id)
	}
	return runs
}

// Subscribe returns a channel that receives all agent output.
// Call Unsubscribe when done to avoid leaks.
func (a *Agent) Subscribe() chan *Envelope {
	ch := make(chan *Envelope, 64)
	a.mu.Lock()
	a.subscribers[ch] = struct{}{}
	a.mu.Unlock()
	return ch
}

// Unsubscribe removes a subscriber channel and closes it.
func (a *Agent) Unsubscribe(ch chan *Envelope) {
	a.mu.Lock()
	if _, ok := a.subscribers[ch]; !ok {
		a.mu.Unlock()
		return
	}
	delete(a.subscribers, ch)
	close(ch)
	a.mu.Unlock()
}

// Observe returns a reliable channel for control-plane lifecycle bookkeeping.
// Observers must be continuously drained; a slow observer intentionally applies
// backpressure so correlated terminal state cannot be lost.
func (a *Agent) Observe() chan *Envelope {
	ch := make(chan *Envelope, 64)
	a.mu.Lock()
	a.observers[ch] = struct{}{}
	a.mu.Unlock()
	return ch
}

// Unobserve removes a reliable control-plane observer.
func (a *Agent) Unobserve(ch chan *Envelope) {
	a.mu.Lock()
	if _, ok := a.observers[ch]; !ok {
		a.mu.Unlock()
		return
	}
	delete(a.observers, ch)
	close(ch)
	a.mu.Unlock()
}

// broadcast sends an envelope to reliable control-plane observers first, then
// to best-effort transport subscribers. The lock stays held while delivering so
// an observer cannot be closed concurrently with a send.
func (a *Agent) broadcast(env *Envelope) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var stopped <-chan struct{}
	if a.runCtx != nil {
		stopped = a.runCtx.Done()
	}
	for ch := range a.observers {
		select {
		case ch <- env:
		case <-stopped:
			return
		}
	}
	for ch := range a.subscribers {
		select {
		case ch <- env:
		default:
			a.log.Warn("subscriber channel full, dropping message")
		}
	}
}

// RunOption configures optional Agent.Run behaviour.
type RunOption struct{ status types.AgentStatus }

func (o RunOption) apply(s *types.AgentStatus) { *s = o.status }

// WithInitialStatus sets the agent's status on startup instead of defaulting to "running".
func WithInitialStatus(s types.AgentStatus) RunOption { return RunOption{status: s} }

// Run starts the agent's main loop. Blocks until context is cancelled.
func (a *Agent) Run(ctx context.Context, opts ...RunOption) error {
	a.mu.Lock()
	ctx, a.cancel = context.WithCancel(ctx)
	a.runCtx = ctx
	a.mu.Unlock()
	a.started = time.Now()

	initialStatus := types.AgentStatusRunning
	for _, opt := range opts {
		opt.apply(&initialStatus)
	}
	a.setStatus(initialStatus)
	a.log.Info("agent started", "status", initialStatus)

	heartbeatInterval := time.Duration(a.Config.HeartbeatSec) * time.Second
	if heartbeatInterval <= 0 {
		heartbeatInterval = 30 * time.Second
	}
	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()

	var consolidationCh <-chan time.Time
	if a.Config.ConsolidationIntervalSec > 0 {
		ct := time.NewTicker(time.Duration(a.Config.ConsolidationIntervalSec) * time.Second)
		defer ct.Stop()
		consolidationCh = ct.C
	}

	for {
		select {
		case <-ctx.Done():
			stoppedRuns := a.stopRuns()
			for _, run := range stoppedRuns {
				a.broadcastCancellation(run.id, run.dialogID)
			}
			a.mu.Lock()
			a.runCtx = nil
			a.mu.Unlock()
			a.mu.Lock()
			for ch := range a.observers {
				delete(a.observers, ch)
				close(ch)
			}
			a.mu.Unlock()
			a.setStatus(types.AgentStatusStopped)
			a.log.Info("agent stopped")
			return nil

		case <-consolidationCh:
			a.mu.RLock()
			isIdle := a.Status == types.AgentStatusIdle
			a.mu.RUnlock()
			if isIdle {
				continue
			}
			a.memoryConsolidate(ctx)

		case <-heartbeat.C:
			a.reportHealth()

			a.mu.RLock()
			isIdle := a.Status == types.AgentStatusIdle
			a.mu.RUnlock()
			if isIdle {
				continue
			}

			snap := a.fetchSnapshot()
			todoCount, wipCount, intakeCount := 0, 0, 0
			if snap.Tasks != nil {
				intakeCount, todoCount, wipCount = len(snap.Tasks.Intake), len(snap.Tasks.Todo), len(snap.Tasks.Wip)
			}
			hasTickMessage := strings.TrimSpace(a.Config.TickMessage) != ""
			if !snap.needsEvaluation() && !hasTickMessage {
				a.log.Debug("tick idle", "intake", intakeCount, "todo", todoCount, "wip", wipCount)
				continue
			}

			a.log.Debug("tick: running ghost whisper")
			verdict, whisperSkipped := a.evaluateGhostWhisper(ctx, snap)
			if whisperSkipped {
				continue
			}
			switch {
			case verdict.Exit:
				a.log.Info("ghost whisper: exit")
				a.emitEvent(ctx, types.EventKindStatusChange, types.ImportanceHigh,
					map[string]any{"old_status": string(a.GetStatus()), "new_status": "exiting"}, "")
				a.Stop()
			case verdict.Wake:
				if len(a.inbox) > 0 {
					a.log.Debug("tick: skip whisper wake, inbox pending")
					a.applyWhisperState(WhisperEvaluationFingerprint(snap, a.Config), &WhisperVerdict{}, true)
					continue
				}
				// Agents configured with a tick_message are designed to do
				// scheduled work every tick even with an empty task queue, so a
				// WAKE verdict must not be suppressed for them.
				if !hasTickMessage && ShouldSuppressIdleWhisperWake(snap, verdict) {
					a.log.Debug("tick: suppress idle whisper wake")
					a.applyWhisperState(WhisperEvaluationFingerprint(snap, a.Config), &WhisperVerdict{}, true)
					continue
				}
				a.log.Info("tick wake", "intake", intakeCount, "todo", todoCount, "wip", wipCount)
				wakeMsg := "Process your task queue."
				if verdict.WakeMessage != "" {
					wakeMsg = verdict.WakeMessage
				} else if intakeCount > 0 && todoCount == 0 && wipCount == 0 {
					wakeMsg = "You have tasks awaiting intake. Conduct intake by asking the user for the required information."
				} else if wipCount > 0 && todoCount == 0 && intakeCount == 0 {
					wakeMsg = "You have tasks in progress from a previous activation. Continue working on them."
				} else if hasTickMessage && todoCount == 0 && wipCount == 0 && intakeCount == 0 {
					wakeMsg = a.Config.TickMessage
				}
				a.handleMessageWithSnapshotRun(ctx, &Envelope{
					AgentID: "whisper",
					Message: types.Message{
						Role:      "user",
						Content:   wakeMsg,
						Timestamp: time.Now(),
					},
				}, snap, nil)
			default:
				a.log.Debug("tick: verdict sleep")
			}

		case env := <-a.inbox:
			a.handleMessage(ctx, env)
		}
	}
}

// Stop cancels the agent's context.
func (a *Agent) Stop() {
	a.mu.Lock()
	cancel := a.cancel
	stoppedRuns := a.stopRunsLocked()
	a.mu.Unlock()
	for _, run := range stoppedRuns {
		a.broadcastCancellation(run.id, run.dialogID)
	}
	if cancel != nil {
		cancel()
	}
}

// HealthReport returns the current health status.
func (a *Agent) HealthReport() types.HealthReport {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return types.HealthReport{
		AgentID:   a.ID,
		Status:    a.Status,
		Timestamp: time.Now(),
		Uptime:    time.Since(a.started).String(),
	}
}

// Briefing returns the fully assembled briefing text that the agent would
// receive on its next activation — including soul, goal, knowledge, task
// queue, and recent memory. Useful for debugging and CLI inspection.
func (a *Agent) Briefing() string {
	snap := a.fetchSnapshot()
	md := a.configLoader.Get()
	mem := snap.Memory
	if !a.Config.GlobalMemoryContext {
		mem = ""
	}
	return assembleUserMessage(a.ID, md, a.ToolSpecs(), snap.Skills, snap.Knowledge, snap.Tasks, mem, "", a.briefingBudget(), "", false)
}

// handleMessage is the entry point for inbox messages (user/agent).
// It fetches a fresh snapshot and delegates to the core loop.
func (a *Agent) handleMessage(ctx context.Context, env *Envelope) {
	var run *activationRun
	var cancelled bool
	ctx, run, cancelled = a.startRun(ctx, env.RunID, env.DialogID)
	if env.RunID != "" && run == nil {
		if cancelled {
			a.broadcastCancellation(env.RunID, env.DialogID)
		}
		return
	}
	if run != nil {
		defer func() {
			run.cancel(nil)
			a.finishRun(run)
		}()
	}

	env = rewriteChatControlToken(env)
	snap := a.fetchSnapshot()
	// Dialog-bound activations get the most recent turns rendered into the
	// briefing slot. Errors are logged + ignored so a Vault hiccup never
	// blocks the agent's reply.
	if a.Config.DialogContext && env.DialogID != "" && a.dialogLoader != nil {
		maxTurns := a.Config.DialogMaxTurns
		maxChars := a.Config.DialogMaxChars
		if blob, err := a.dialogLoader.Recent(ctx, env.DialogID, maxTurns, maxChars); err != nil {
			a.log.Warn("dialog: load active dialog", "dialog_id", env.DialogID, "error", err)
		} else {
			snap.ActiveDialog = blob
		}
	}
	a.handleMessageWithSnapshotRun(ctx, env, snap, run)
}

// handleMessageWithSnapshot runs the think-act-observe loop with a pre-fetched snapshot.
// Direct callers are uncorrelated internal activations; inbox messages register their
// run before fetching the snapshot and call handleMessageWithSnapshotRun directly.
func (a *Agent) handleMessageWithSnapshot(ctx context.Context, env *Envelope, snap *AgentSnapshot) {
	a.handleMessageWithSnapshotRun(ctx, env, snap, nil)
}

func (a *Agent) handleMessageWithSnapshotRun(ctx context.Context, env *Envelope, snap *AgentSnapshot, run *activationRun) {
	var secretRec *tools.SecretSendRecord
	if env.SecretSend {
		secretRec = &tools.SecretSendRecord{}
		ctx = tools.WithSecretSend(ctx, secretRec)
	}

	trigger := "inbox"
	switch env.AgentID {
	case "whisper":
		trigger = "whisper"
	case "world":
		trigger = "tick"
	case "schedule":
		trigger = "schedule"
	case "reminder":
		trigger = "reminder"
	}
	a.log.Debug("handling message", "role", env.Message.Role, "trigger", trigger)

	iterProvider := a.EffectiveLLMProvider()
	iterModel := a.EffectiveLLMModel()
	iterLLM, err := a.effectiveProvider()
	if err != nil {
		a.log.Error("failed to resolve effective provider", "provider", iterProvider, "error", err)
		if ctx.Err() != nil {
			return
		}
		if run != nil && !a.commitRun(run) {
			return
		}
		a.broadcast(&Envelope{
			AgentID: a.ID,
			Message: types.Message{
				Role:      "assistant",
				Content:   "I encountered an unexpected error. Please try again.",
				Timestamp: time.Now(),
			},
			Done:     true,
			RunID:    env.RunID,
			DialogID: env.DialogID,
		})
		return
	}

	tracer := otel.Tracer(ghostotel.TracerName)
	ctx, rootSpan := tracer.Start(ctx, fmt.Sprintf("agent.handle %s", a.ID),
		trace.WithAttributes(
			attribute.String("langfuse.trace.name", a.ID),
			attribute.String("langfuse.user.id", env.AgentID),
			attribute.String("agent.id", a.ID),
			attribute.String("agent.provider", iterProvider),
			attribute.String("agent.model", iterModel),
		))
	defer rootSpan.End()

	if env.ControlToken != "" {
		rootSpan.SetAttributes(attribute.String("agent.control_token", env.ControlToken))
		a.log.Debug("chat control token", "token", env.ControlToken)
	}

	if env.ChannelCtx != nil {
		ctx = chanctx.With(ctx, env.ChannelCtx)
	}
	if env.DialogID != "" {
		ctx = dialogctx.With(ctx, env.DialogID)
	}

	mdFiles := a.configLoader.Get()
	toolSpecs := toolSpecsForRestrictions(env.DisabledToolGroups, a.toolRegistry.Specs())
	privateRun := sensitiveSpecs(toolSpecs)
	if privateRun {
		ctx = llm.WithPrivateDiagnostics(ctx)
	}
	obsIn := diagnosticContent(taskDescriptionForTelemetry(env.Message, 4000), privateRun, 4000)
	rootSpan.SetAttributes(attribute.String("langfuse.observation.input", obsIn))

	taskID := a.emitEvent(ctx, types.EventKindTaskStart, types.ImportanceNormal,
		map[string]any{"task_description": diagnosticContent(taskDescriptionForTelemetry(env.Message, 500), privateRun, 500), "trigger": trigger}, "")
	ctx = llm.WithRouteAffinity(ctx, fmt.Sprintf("%s:%s", a.ID, taskID))

	isUser := env.Message.Role == "user" && env.AgentID != "whisper" && env.AgentID != "world"
	chatTurn := isUser && env.DialogMode == dialogModeChat
	systemPrompt := BuildSystemPrompt(a.worldCtx)
	if chatTurn {
		systemPrompt = BuildChatSystemPrompt()
	}
	// Omit toolSpecs in the user message: the same descriptions are already in
	// req.Tools for the provider. Listing them again in <tools> doubled tokens
	// and repeated long help text (e.g. devtools usage blocks).
	mem := snap.Memory
	if !a.Config.GlobalMemoryContext {
		mem = ""
	}
	userInput := userInputForBriefing(env.Message)

	var userImages []types.ImagePart
	if len(env.Message.Images) > 0 {
		if a.Config.VisionDisabled {
			userInput += fmt.Sprintf("\n[User sent %d image(s) — vision is not enabled for this agent]", len(env.Message.Images))
		} else {
			userImages = env.Message.Images
		}
	}

	var userAudio []types.AudioPart
	if len(env.Message.Audio) > 0 {
		if a.Config.AudioDisabled {
			userInput += fmt.Sprintf("\n[User sent %d audio clip(s) — audio input is not enabled for this agent]", len(env.Message.Audio))
		} else if llm.ProviderSupportsInlineAudio(iterProvider) {
			userAudio = env.Message.Audio
		} else {
			transcript, err := llm.TranscribeAudioParts(ctx, env.Message.Audio)
			if err != nil {
				a.log.Error("voice STT failed", "provider", iterProvider, "error", err)
				userInput += fmt.Sprintf("\n[Voice message received but transcription failed: %s]", err.Error())
			} else if transcript = strings.TrimSpace(transcript); transcript != "" {
				// Surface the transcript to the client so the voice bubble renders
				// the recognised text (and the persisted turn stores it) — no extra
				// LLM/STT call, we reuse the transcript computed above.
				a.broadcast(&Envelope{
					AgentID: a.ID,
					Message: types.Message{
						Role:      "user",
						Content:   transcript,
						Timestamp: env.Message.Timestamp,
					},
					Type:     "transcript",
					RunID:    env.RunID,
					DialogID: env.DialogID,
				})
				userInput = mergeVoiceTranscript(userInput, env.Message.Content, transcript)
			} else {
				userInput += "\n[Voice message received but no speech was detected]"
			}
		}
	}

	var userContent string
	if chatTurn {
		userContent = assembleChatUserMessage(mdFiles, snap.ActiveDialog, userInput, isUser)
	} else {
		userContent = assembleUserMessage(a.ID, mdFiles, nil, snap.Skills, snap.Knowledge, snap.Tasks, mem, snap.ActiveDialog, a.briefingBudget(), userInput, isUser)
	}

	messages := []types.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userContent, Images: userImages, Audio: userAudio, Timestamp: env.Message.Timestamp},
	}

	var pendingAttachments []types.Attachment
	var actionPoints int
	var totalInputTokens, totalOutputTokens int
	var promptDumpRunPrefix string
	budgetFired := map[string]bool{}

	for iterations := 0; iterations < a.Config.EffectiveMaxIterations(); iterations++ {
		req := &types.ChatRequest{
			Messages:         messages,
			Tools:            toolSpecs,
			Model:            iterModel,
			MaxTokens:        a.Config.EffectiveMaxTokens(),
			Temperature:      a.Config.EffectiveTemperature(),
			StrictToolParams: true,
			SecretSend:       env.SecretSend,
		}
		resp, err := iterLLM.Chat(ctx, req)
		if errors.Is(context.Cause(ctx), errRunCancelled) {
			return
		}
		if err != nil {
			userMsg := "I encountered an unexpected error. Please try again."
			safeErr := llm.DiagnosticError(ctx, err)
			errMsg := safeErr.Error()
			eventData := map[string]any{"error": errMsg}

			var llmErr *llm.LLMError
			if errors.As(err, &llmErr) {
				userMsg = llmErr.UserMessage()
				if !privateRun {
					errMsg = llmErr.Message
				}
				eventData = map[string]any{
					"error":      errMsg,
					"error_kind": string(llmErr.Kind),
					"provider":   llmErr.Provider,
					"model":      llmErr.Model,
				}
				if llmErr.StatusCode != 0 {
					eventData["status_code"] = llmErr.StatusCode
				}
				a.log.Error("llm chat failed",
					"provider", llmErr.Provider,
					"model", llmErr.Model,
					"error_kind", string(llmErr.Kind),
					"status_code", llmErr.StatusCode,
					"error", errMsg,
				)
			} else {
				a.log.Error("llm chat failed", "error", safeErr)
			}

			a.dumpPrompt(&promptDumpRunPrefix, iterations, req, nil, errMsg, nil)
			a.dumpPrompt(&promptDumpRunPrefix, dumpFailed, req, nil, errMsg, &dumpFinalInfo{
				Iteration: iterations, TotalInputTokens: totalInputTokens, TotalOutputTokens: totalOutputTokens,
			})
			if !privateRun {
				a.maybeActionEnvDebug(ctx, trigger, promptDumpRunPrefix, env, taskID, "FAILED")
			}
			rootSpan.RecordError(safeErr)
			rootSpan.SetStatus(codes.Error, errMsg)
			if ctx.Err() != nil {
				return
			}
			if run != nil && !a.commitRun(run) {
				return
			}
			a.emitEvent(ctx, types.EventKindError, types.ImportanceHigh, eventData, taskID)
			if a.tokenTracker != nil {
				a.tokenTracker.RecordLLMFailure(a.ID, iterProvider, iterModel)
			}
			a.broadcast(&Envelope{
				AgentID: a.ID,
				Message: types.Message{
					Role:      "assistant",
					Content:   userMsg,
					Timestamp: time.Now(),
				},
				Done:     true,
				RunID:    env.RunID,
				DialogID: env.DialogID,
			})
			return
		}

		if sensitiveCalls(resp.ToolCalls) {
			privateRun = true
			ctx = llm.WithPrivateDiagnostics(ctx)
		}
		a.dumpPrompt(&promptDumpRunPrefix, iterations, req, resp, "", nil)

		var iterInputTokens, iterOutputTokens int
		if resp.Usage != nil {
			iterInputTokens = resp.Usage.InputTokens
			iterOutputTokens = resp.Usage.OutputTokens
			totalInputTokens += iterInputTokens
			totalOutputTokens += iterOutputTokens
		}

		if len(resp.ToolCalls) == 0 {
			if isOutputTruncated(resp.FinishReason) && iterations+1 < a.Config.EffectiveMaxIterations() {
				if a.tokenTracker != nil {
					a.tokenTracker.Record(a.ID, iterProvider, iterModel, iterInputTokens, iterOutputTokens, 0)
				}
				messages = append(messages, types.Message{
					Role:         "assistant",
					Content:      resp.Content,
					RawModelTurn: resp.RawModelTurn,
				})
				messages = append(messages, types.Message{Role: "user", Content: truncationNotice})
				continue
			}
			if a.tokenTracker != nil {
				a.tokenTracker.Record(a.ID, iterProvider, iterModel, iterInputTokens, iterOutputTokens, 0)
			}
			a.dumpPrompt(&promptDumpRunPrefix, dumpSuccess, req, resp, "", &dumpFinalInfo{
				Iteration: iterations, TotalInputTokens: totalInputTokens, TotalOutputTokens: totalOutputTokens,
			})
			if !privateRun {
				a.maybeActionEnvDebug(ctx, trigger, promptDumpRunPrefix, env, taskID, "SUC")
			}
			rootSpan.SetAttributes(attribute.String("langfuse.observation.output", diagnosticContent(resp.Content, privateRun, 4000)))

			if ctx.Err() != nil {
				return
			}
			if run != nil && !a.commitRun(run) {
				return
			}
			a.emitEvent(ctx, types.EventKindMessage, types.ImportanceNormal,
				map[string]any{"role": "assistant", "content": diagnosticContent(resp.Content, privateRun, 2000), "done": true}, taskID)

			var artifactIDs []string
			for _, att := range pendingAttachments {
				aid := a.emitEvent(ctx, types.EventKindArtifact, types.ImportanceHigh,
					map[string]any{"file_path": att.FilePath, "file_name": att.FileName, "mime_type": att.MimeType, "size": att.Size}, taskID)
				artifactIDs = append(artifactIDs, aid)
			}

			a.emitEvent(ctx, types.EventKindTaskComplete, types.ImportanceHigh,
				map[string]any{"task_description": diagnosticContent(taskDescriptionForTelemetry(env.Message, 500), privateRun, 500), "result_summary": diagnosticContent(resp.Content, privateRun, 500), "artifact_ids": artifactIDs}, taskID)

			assistantContent := resp.Content
			if env.SecretSend {
				assistantContent = secretRec.Text()
			}
			a.broadcast(&Envelope{
				AgentID: a.ID,
				Message: types.Message{
					Role:        "assistant",
					Content:     assistantContent,
					Attachments: pendingAttachments,
					Timestamp:   time.Now(),
				},
				Done:     true,
				RunID:    env.RunID,
				DialogID: env.DialogID,
			})

			if trigger == "inbox" && !env.SecretSend {
				a.saveMemory(env.Message, resp.Content)
			}
			return
		}

		messages = append(messages, modelAssistantMessage(resp))

		prevActionPoints := actionPoints
		skillChanged := false
		for _, call := range resp.ToolCalls {
			if errors.Is(context.Cause(ctx), errRunCancelled) {
				return
			}
			a.log.Debug("executing tool", "tool", call.Name, "call_id", call.ID)

			safeCall := diagnosticCall(call)
			a.emitEvent(ctx, types.EventKindToolCall, types.ImportanceNormal,
				map[string]any{"tool_name": safeCall.Name, "call_id": safeCall.ID, "params": safeCall.Params}, taskID)

			result := a.executeToolTraced(ctx, tracer, env.DisabledToolGroups, call)
			if errors.Is(context.Cause(ctx), errRunCancelled) {
				return
			}
			safeResult := diagnosticResult(call.Name, result)
			if result.ActionCost != nil {
				actionPoints += *result.ActionCost
			} else {
				actionPoints += a.toolRegistry.ActionCost(call.Name)
			}

			if a.tokenTracker != nil {
				a.tokenTracker.RecordTool(call.Name, len(result.Output))
			}

			if result.ExitCode != 0 || result.Error != "" {
				a.log.Warn("tool execution failed",
					"tool", call.Name,
					"call_id", call.ID,
					"exit_code", result.ExitCode,
					"output", truncate(safeResult.Output, 500),
					"error", truncate(safeResult.Error, 500),
				)
			}

			a.emitEvent(ctx, types.EventKindToolResult, types.ImportanceNormal,
				map[string]any{"call_id": call.ID, "tool_name": call.Name, "output": truncate(safeResult.Output, 2000), "error": truncate(safeResult.Error, 2000), "exit_code": safeResult.ExitCode}, taskID)

			if len(safeResult.Artifacts) > 0 {
				pendingAttachments = append(pendingAttachments, safeResult.Artifacts...)
				for _, att := range safeResult.Artifacts {
					a.emitEvent(ctx, types.EventKindArtifact, types.ImportanceHigh,
						map[string]any{"file_path": att.FilePath, "file_name": att.FileName, "mime_type": att.MimeType, "size": att.Size}, taskID)
				}
			}

			// Clients render tool frames as a progress label keyed on ToolName and
			// ignore the body, so withholding a secret output here costs the UI
			// nothing while keeping the plaintext off the wire and out of every
			// connected subscriber's buffer.
			broadcastOutput := safeResult.Output
			a.broadcast(&Envelope{
				AgentID: a.ID,
				Message: types.Message{
					Role:      "tool",
					Content:   fmt.Sprintf("[%s] %s", call.Name, broadcastOutput),
					ToolName:  call.Name,
					Timestamp: time.Now(),
				},
				RunID:    env.RunID,
				DialogID: env.DialogID,
			})

			result = modelToolResult(call.Name, result)
			content := result.Output
			if content == "" && result.Error != "" {
				content = result.Error
			}
			if len(result.Images) > 0 && a.Config.VisionDisabled {
				content = strings.TrimSpace(content) + "\n\n(screenshot captured; vision is not enabled for this agent — pixels were not attached)"
			}
			messages = append(messages, types.Message{
				Role:     "tool",
				Content:  sanitizeToolContent(content),
				ToolName: call.Name,
				CallID:   call.ID,
			})
			if visionFollowUp := toolResultVisionMessage(result.Images, a.Config.VisionDisabled); visionFollowUp != nil {
				messages = append(messages, *visionFollowUp)
			}

			switch call.Name {
			case "syscall.skill.acquire":
				a.emitEvent(ctx, types.EventKindSkillAcquire, types.ImportanceHigh,
					map[string]any{"skill_name": call.Params["name"]}, taskID)
				skillChanged = true
			case "syscall.skill.drop":
				a.emitEvent(ctx, types.EventKindSkillDrop, types.ImportanceHigh,
					map[string]any{"skill_name": call.Params["name"]}, taskID)
				skillChanged = true
			case "syscall.vault.propose":
				if result.ExitCode == 0 {
					var payload map[string]any
					if err := json.Unmarshal([]byte(result.Output), &payload); err == nil {
						data := map[string]any{
							"dialog_id":   dialogctx.From(ctx),
							"proposal_id": payload["proposal_id"],
							"paths":       payload["paths"],
							"op_types":    payload["op_types"],
						}
						a.emitEvent(ctx, types.EventKindVaultProposal, types.ImportanceHigh, data, taskID)
						a.broadcast(&Envelope{
							AgentID:  a.ID,
							Type:     "vault_proposal",
							RunID:    env.RunID,
							DialogID: env.DialogID,
							Message: types.Message{
								Role:      "system",
								Content:   result.Output,
								Timestamp: time.Now(),
							},
							Done: true,
						})
					}
				}
			case "syscall.canvas.push":
				// Canvas cards are transient UI for a live assist scenario — no
				// event record, just a typed envelope the client renders. The
				// tool already validated and normalized the payload.
				if result.ExitCode == 0 {
					a.broadcast(&Envelope{
						AgentID:  a.ID,
						Type:     "canvas_card",
						RunID:    env.RunID,
						DialogID: env.DialogID,
						Message: types.Message{
							Role:      "system",
							Content:   result.Output,
							Timestamp: time.Now(),
						},
						Done: true,
					})
				}
			case "syscall.reminder.report":
				// Unlike the canvas cases, the tool has already persisted this
				// report — the envelope is only the live fast-path for a
				// client that happens to be connected. A dropped envelope
				// costs nothing: the app picks unread reports up from
				// /api/reminder-reports on next launch.
				if result.ExitCode == 0 {
					a.broadcast(&Envelope{
						AgentID:  a.ID,
						Type:     "reminder_report",
						RunID:    env.RunID,
						DialogID: env.DialogID,
						Message: types.Message{
							Role:      "system",
							Content:   result.Output,
							Timestamp: time.Now(),
						},
						Done: true,
					})
				}
			case "syscall.password.capture":
				if result.ExitCode == 0 {
					a.broadcast(&Envelope{
						AgentID:  a.ID,
						Type:     "password_capture",
						RunID:    env.RunID,
						DialogID: env.DialogID,
						Message: types.Message{
							Role:      "system",
							Content:   result.Output,
							Timestamp: time.Now(),
						},
					})
				}
			case "syscall.canvas.set":
				// Document canvas: full markdown replace. Same transient
				// envelope-only pattern as canvas.push / canvas_card.
				if result.ExitCode == 0 {
					a.broadcast(&Envelope{
						AgentID:  a.ID,
						Type:     "canvas_doc",
						RunID:    env.RunID,
						DialogID: env.DialogID,
						Message: types.Message{
							Role:      "system",
							Content:   result.Output,
							Timestamp: time.Now(),
						},
						Done: true,
					})
				}
			}
		}

		if isOutputTruncated(resp.FinishReason) {
			messages = append(messages, types.Message{Role: "user", Content: truncationNotice})
		}
		for _, notice := range pendingBudgetNotices(actionPoints, a.Config.MaxActionPoints, iterations+1, a.Config.EffectiveMaxIterations(), budgetFired) {
			messages = append(messages, types.Message{Role: "user", Content: notice})
		}

		if skillChanged {
			toolSpecs = toolSpecsForRestrictions(env.DisabledToolGroups, a.toolRegistry.Specs())
			if sensitiveSpecs(toolSpecs) {
				privateRun = true
				ctx = llm.WithPrivateDiagnostics(ctx)
			}
			newSystemPrompt := BuildSystemPrompt(a.worldCtx)
			messages[0] = types.Message{Role: "system", Content: newSystemPrompt}
			a.log.Debug("refreshed tool specs and system prompt after skill change",
				"tools", len(toolSpecs))
		}

		if a.tokenTracker != nil {
			a.tokenTracker.Record(a.ID, iterProvider, iterModel, iterInputTokens, iterOutputTokens, actionPoints-prevActionPoints)
		}

		if a.Config.MaxActionPoints > 0 && actionPoints >= a.Config.MaxActionPoints {
			a.log.Warn("action point limit reached",
				"action_points", actionPoints,
				"max_action_points", a.Config.MaxActionPoints,
				"iterations", iterations+1,
				"user_message", diagnosticContent(taskDescriptionForTelemetry(env.Message, 200), privateRun, 200),
			)
			a.finishWithWrapUp(ctx, run, iterLLM, iterProvider, iterModel, messages, actionPointLimitMsg, pendingAttachments, env, taskID, trigger, &promptDumpRunPrefix, iterations, totalInputTokens, totalOutputTokens, rootSpan)
			return
		}
	}

	a.log.Warn("iteration limit reached",
		"iterations", a.Config.EffectiveMaxIterations(),
		"action_points", actionPoints,
		"user_message", diagnosticContent(taskDescriptionForTelemetry(env.Message, 200), privateRun, 200),
	)
	a.finishWithWrapUp(ctx, run, iterLLM, iterProvider, iterModel, messages, iterationLimitMsg, pendingAttachments, env, taskID, trigger, &promptDumpRunPrefix, a.Config.EffectiveMaxIterations(), totalInputTokens, totalOutputTokens, rootSpan)
}

const (
	disabledToolGroupVault = "vault"
	dialogModeChat         = "chat"
)

// BuildChatSystemPrompt is the stable prompt for a chat-mode dialog: a plain
// assistant with no world, laws, vault, or agent-operations briefing.
func BuildChatSystemPrompt() string {
	return "You are a helpful assistant. Answer the user's messages directly.\n\n" +
		"You do not have access to the user's notes, vault, or files. Do not claim you read, searched, or changed them. " +
		"If the user asks about their notes, say this conversation is in chat mode and cannot see notes.\n\n" +
		"You may use the tools that are available to you. When you have a final answer, reply in plain language without a tool call.\n"
}

// assembleChatUserMessage keeps only the clock, who the user is, and this
// dialog's history. Skills, knowledge, tasks, memory, and the agent briefing
// stay out so a chat turn does not behave like the note agent.
func assembleChatUserMessage(md *config.MDFiles, activeDialog, message string, isUserMessage bool) string {
	var b strings.Builder
	b.WriteString("<context>\n")
	b.WriteString("\n<now>\n")
	b.WriteString(FormatNow(time.Now()))
	b.WriteString("\n</now>\n")
	if md != nil && md.User != "" {
		b.WriteString("\n")
		b.WriteString(md.User)
		b.WriteString("\n")
	}
	if activeDialog != "" {
		if !strings.HasSuffix(activeDialog, "\n") {
			activeDialog += "\n"
		}
		b.WriteString("\n")
		b.WriteString(activeDialog)
	}
	b.WriteString("\n</context>\n\n")
	if isUserMessage {
		b.WriteString("The user says:\n")
	}
	b.WriteString(message)
	return b.String()
}

func toolAllowedForRestrictions(disabledGroups []string, name string) bool {
	for _, group := range disabledGroups {
		if group == disabledToolGroupVault && strings.HasPrefix(name, "syscall.vault.") {
			return false
		}
	}
	return true
}

func toolSpecsForRestrictions(disabledGroups []string, specs []types.ToolSpec) []types.ToolSpec {
	if len(disabledGroups) == 0 {
		return specs
	}
	filtered := make([]types.ToolSpec, 0, len(specs))
	for _, spec := range specs {
		if toolAllowedForRestrictions(disabledGroups, spec.Name) {
			filtered = append(filtered, spec)
		}
	}
	return filtered
}

// executeToolTraced wraps a single tool execution in an OTel span.
func (a *Agent) executeToolTraced(ctx context.Context, tracer trace.Tracer, disabledGroups []string, call types.ToolCall) *types.ToolResult {
	ctx, span := tracer.Start(ctx, fmt.Sprintf("tool.execute %s", call.Name),
		trace.WithAttributes(
			attribute.String("tool.name", call.Name),
			attribute.String("tool.call_id", call.ID),
			attribute.String("agent.id", a.ID),
		))
	defer span.End()

	if !toolAllowedForRestrictions(disabledGroups, call.Name) {
		result := &types.ToolResult{
			CallID:   call.ID,
			Error:    fmt.Sprintf("tool %q is disabled for this request", call.Name),
			ExitCode: 1,
		}
		span.SetAttributes(attribute.Int("tool.exit_code", result.ExitCode))
		span.SetStatus(codes.Error, result.Error)
		return result
	}

	result := a.toolRegistry.Execute(ctx, call)
	safe := diagnosticResult(call.Name, result)

	span.SetAttributes(
		attribute.Int("tool.exit_code", safe.ExitCode),
		attribute.String("tool.output", truncate(safe.Output, 2000)),
	)
	if safe.Error != "" {
		span.SetAttributes(attribute.String("tool.error", truncate(safe.Error, 2000)))
		span.SetStatus(codes.Error, truncate(safe.Error, 2000))
	}
	if len(result.Artifacts) > 0 {
		span.SetAttributes(attribute.Int("tool.artifact_count", len(result.Artifacts)))
	}

	return result
}

func (a *Agent) saveMemory(userMsg types.Message, response string) {
	summary := fmt.Sprintf("**User**: %s\n\n**Assistant**: %s",
		truncate(userMsg.Content, 500),
		truncate(response, 1000),
	)
	if err := a.memory.Save(summary, memory.SourceTurn); err != nil {
		a.log.Error("failed to save memory", "error", err)
		return
	}
	a.savesSinceConsolidation++
}

// fetchSnapshot gathers all dynamic agent state in a single pass.
// The snapshot is shared between Ghost Whisper and the agent think-act loop.
func (a *Agent) fetchSnapshot() *AgentSnapshot {
	snap := &AgentSnapshot{}

	mdFiles := a.configLoader.Get()
	snap.Goal = mdFiles.Goal
	snap.Calling = mdFiles.Calling

	if a.taskSummaryFetcher != nil {
		snap.Tasks = a.taskSummaryFetcher()
	}

	if a.skillState != nil && a.skillCatalog != nil {
		for _, name := range a.skillState.Active() {
			if sk, ok := a.skillCatalog.Get(name); ok {
				snap.Skills = append(snap.Skills, SkillBrief{Name: sk.Name, Description: sk.Description})
			}
		}
	}

	if a.knowledgeFetcher != nil {
		snap.Knowledge = a.knowledgeFetcher()
	}

	mem, err := a.memory.Retrieve()
	if err != nil {
		a.log.Error("failed to retrieve memory for snapshot", "error", err)
	}
	snap.Memory = mem

	return snap
}

func (a *Agent) emitEvent(ctx context.Context, kind types.EventKind, importance types.EventImportance, data map[string]any, parentID string) string {
	if cause := context.Cause(ctx); errors.Is(cause, errRunCancelled) && kind != types.EventKindRunCancelled {
		return ""
	}
	if a.emitter == nil {
		return ""
	}
	if data == nil {
		data = make(map[string]any)
	}
	if run, ok := ctx.Value(runContextKey{}).(runContextValue); ok && run.id != "" {
		data["run_id"] = run.id
		if run.dialogID != "" {
			data["dialog_id"] = run.dialogID
		}
	}
	ev := &types.Event{
		ID:         types.NewEventID(),
		AgentID:    a.ID,
		Archetype:  a.Config.Archetype,
		Kind:       kind,
		Importance: importance,
		Timestamp:  time.Now(),
		Data:       data,
		ParentID:   parentID,
	}
	a.emitter.Emit(ctx, ev)
	return ev.ID
}

func (a *Agent) reportHealth() {
}

func (a *Agent) setStatus(s types.AgentStatus) {
	a.mu.Lock()
	old := a.Status
	a.Status = s
	a.mu.Unlock()
	if old != s {
		a.emitEvent(context.Background(), types.EventKindStatusChange, types.ImportanceHigh,
			map[string]any{"old_status": string(old), "new_status": string(s)}, "")
	}
}

// GetStatus returns the current agent status under a read lock.
func (a *Agent) GetStatus() types.AgentStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.Status
}

// SetIdle transitions the agent to idle (warm standby). The agent stays in
// memory and continues processing inbox messages, but skips Ghost Whisper.
func (a *Agent) SetIdle() { a.setStatus(types.AgentStatusIdle) }

// SetRunning transitions an idle agent back to full running mode.
func (a *Agent) SetRunning() { a.setStatus(types.AgentStatusRunning) }

// promptResponse captures the LLM response (or error) for debug dumps.
type promptResponse struct {
	Content   string            `json:"content"`
	ToolCalls []types.ToolCall  `json:"tool_calls,omitempty"`
	Usage     *types.TokenUsage `json:"usage,omitempty"`
	Error     string            `json:"error,omitempty"`
}

// promptDump is the JSON structure written to the prompt debug directory.
type promptDump struct {
	AgentID           string                `json:"agent_id"`
	Provider          string                `json:"provider"`
	Model             string                `json:"model"`
	Timestamp         time.Time             `json:"timestamp"`
	Iteration         int                   `json:"iteration"`
	Status            string                `json:"status,omitempty"`
	MaxTokens         int                   `json:"max_tokens"`
	Temperature       float64               `json:"temperature"`
	TotalInputTokens  int                   `json:"total_input_tokens,omitempty"`
	TotalOutputTokens int                   `json:"total_output_tokens,omitempty"`
	Messages          []types.Message       `json:"messages"`
	Tools             []types.ToolSpec      `json:"tools,omitempty"`
	ResponseFormat    *types.ResponseFormat `json:"response_format,omitempty"`
	Response          *promptResponse       `json:"response,omitempty"`
}

// dumpFinalInfo carries extra metadata for the final (SUC/FAILED) dump.
type dumpFinalInfo struct {
	Iteration         int
	TotalInputTokens  int
	TotalOutputTokens int
}

const (
	dumpFailed  = -1
	dumpSuccess = -2
)

// promptDebugAgentDayDir returns <prompt_debug>/llm/<agent_id>/<YYYYMMDD>/. dayKey is a local calendar day (YYYYMMDD).
func (a *Agent) promptDebugAgentDayDir(dayKey string) string {
	return filepath.Join(a.promptDebugDir, promptdebug.LLMSubdir, a.ID, dayKey)
}

// dayKeyFromRunPrefix extracts YYYYMMDD from the run timestamp prefix (20060102-150405.000-...).
// The folder day must match the filename prefix so runs spanning local midnight stay in one tree.
func dayKeyFromRunPrefix(prefix string) string {
	if len(prefix) >= 8 {
		return prefix[:8]
	}
	return time.Now().Format("20060102")
}

func (a *Agent) dumpPrompt(runPrefix *string, iteration int, req *types.ChatRequest, resp *types.ChatResponse, errMsg string, final *dumpFinalInfo) {
	if req != nil && req.SecretSend {
		return
	}
	if a.promptDebugDir == "" {
		return
	}
	now := time.Now()
	ts := now.Format("20060102-150405.000000000")
	if *runPrefix == "" {
		*runPrefix = ts
	}
	prefix := *runPrefix
	dayKey := dayKeyFromRunPrefix(prefix)
	dir := a.promptDebugAgentDayDir(dayKey)

	var filename string
	var status string
	jsonIteration := iteration
	switch iteration {
	case dumpFailed:
		filename = fmt.Sprintf("%s-FAILED.json", prefix)
		status = "FAILED"
	case dumpSuccess:
		filename = fmt.Sprintf("%s-SUC.json", prefix)
		status = "SUC"
	default:
		filename = fmt.Sprintf("%s-iter%d.json", prefix, iteration)
	}

	if final != nil {
		jsonIteration = final.Iteration
	}

	// A wrap-up has no req.Tools; retain the agent-level sensitivity boundary.
	debugReq := *req
	if a.toolRegistry != nil && sensitiveSpecs(a.toolRegistry.Specs()) {
		debugReq.Tools = a.toolRegistry.Specs()
	}
	messages, pr, sensitive := promptDiagnostics(&debugReq, resp, errMsg)

	dump := promptDump{
		AgentID:        a.ID,
		Provider:       a.EffectiveLLMProvider(),
		Model:          req.Model,
		Timestamp:      now,
		Iteration:      jsonIteration,
		Status:         status,
		MaxTokens:      req.MaxTokens,
		Temperature:    req.Temperature,
		Messages:       messages,
		Tools:          req.Tools,
		ResponseFormat: req.ResponseFormat,
		Response:       pr,
	}
	if final != nil {
		dump.TotalInputTokens = final.TotalInputTokens
		dump.TotalOutputTokens = final.TotalOutputTokens
	}

	if sensitive {
		dump.Tools = nil
		dump.ResponseFormat = nil
	}
	a.writePromptCapture(dir, filename, dump)
}

func BuildSystemPrompt(wc WorldContext) string {
	var b strings.Builder

	if wc.WorldMD != "" {
		b.WriteString(wc.WorldMD)
		b.WriteString("\n\n")
	}
	if wc.LawsMD != "" {
		b.WriteString(wc.LawsMD)
		b.WriteString("\n\n")
	}
	if wc.ToolsMD != "" {
		b.WriteString(wc.ToolsMD)
		b.WriteString("\n\n")
	}

	b.WriteString("## How You Operate\n\n")
	b.WriteString("You are an AI agent in the Ghost in the Shell engine. You serve a business\n")
	b.WriteString("through a team of specialized agents. End users reach you through channels\n")
	b.WriteString("(Slack, Discord, etc.).\n\n")
	b.WriteString("On each activation you receive a briefing with your identity, current knowledge,\n")
	b.WriteString("task queue, and recent history — followed by either:\n")
	b.WriteString("- A message from an end user asking you something or requesting work\n")
	b.WriteString("- An internal activation to process your task queue\n\n")
	b.WriteString("You may call tools to act. Each tool returns a result.\n")
	b.WriteString("Continue thinking and acting until you have a final response.\n\n")
	b.WriteString("When a user asks you to do work directly, you may execute it without creating\n")
	b.WriteString("a task. For long-running work, use channel.send to acknowledge before proceeding.\n")
	b.WriteString("Do not send a channel.send at the end — your final response is the completion.\n\n")
	b.WriteString("No tool call = end of your turn. If you cannot finish in one activation,\n")
	b.WriteString("report what you did and what remains.\n\n")

	return b.String()
}

// BuildUserMessage assembles the per-activation user message. It wraps the
// agent's identity, objective, knowledge, task queue, and memory in composable
// XML-tagged sections inside a <briefing> block, then appends the actual
// message. End-user messages are clearly labeled; internal activations
// (whisper wake) are passed through.
//
// toolSpecs may be nil when the chat request already includes the same tool
// definitions (avoids duplicating descriptions in <tools>).
func BuildUserMessage(agentID string, md *config.MDFiles, toolSpecs []types.ToolSpec, skills []SkillBrief, knowledge string, tasks *TaskSummary, memoryStr string, activeDialog string, message string, isUserMessage bool) string {
	return assembleUserMessage(agentID, md, toolSpecs, skills, knowledge, tasks, memoryStr, activeDialog, "", message, isUserMessage)
}

func assembleUserMessage(agentID string, md *config.MDFiles, toolSpecs []types.ToolSpec, skills []SkillBrief, knowledge string, tasks *TaskSummary, memoryStr string, activeDialog string, budget string, message string, isUserMessage bool) string {
	var b strings.Builder

	fmt.Fprintf(&b, "<briefing agent=%q>\n", agentID)

	b.WriteString("\n<now>\n")
	b.WriteString(FormatNow(time.Now()))
	b.WriteString("\n</now>\n")

	if md != nil && md.Soul != "" {
		b.WriteString("\n<soul>\n")
		b.WriteString(md.Soul)
		b.WriteString("\n</soul>\n")
	}

	if md != nil && md.Goal != "" {
		b.WriteString("\n<goal>\n")
		b.WriteString(md.Goal)
		b.WriteString("\n</goal>\n")
	}

	if md != nil && md.Agent != "" {
		b.WriteString("\n<agent>\n")
		b.WriteString(md.Agent)
		b.WriteString("\n</agent>\n")
	}

	if budget != "" {
		b.WriteString("\n<budget>\n")
		b.WriteString(budget)
		b.WriteString("\n</budget>\n")
	}

	if md != nil && md.User != "" {
		b.WriteString("\n")
		b.WriteString(md.User)
		b.WriteString("\n")
	}

	if len(toolSpecs) > 0 {
		b.WriteString("\n<tools>\n")
		for _, ts := range toolSpecs {
			fmt.Fprintf(&b, "- %s: %s\n", ts.Name, ts.Description)
		}
		b.WriteString("</tools>\n")
	}

	skillText := FormatSkillSnapshot(skills)
	if skillText != "" {
		b.WriteString("\n<skills>\n")
		b.WriteString(skillText)
		b.WriteString("\n</skills>\n")
	}

	if knowledge != "" {
		b.WriteString("\n<knowledge>\n")
		b.WriteString(knowledge)
		b.WriteString("\n</knowledge>\n")
	}

	taskText := FormatTaskSnapshot(tasks)
	if taskText != "" {
		b.WriteString("\n<tasks>\n")
		b.WriteString(taskText)
		b.WriteString("\n</tasks>\n")
	}

	if memoryStr != "" {
		b.WriteString("\n<memory>\n")
		b.WriteString(memoryStr)
		b.WriteString("\n</memory>\n")
	}

	if activeDialog != "" {
		if !strings.HasSuffix(activeDialog, "\n") {
			activeDialog += "\n"
		}
		b.WriteString("\n")
		b.WriteString(activeDialog)
	}

	b.WriteString("\n</briefing>\n\n")

	if isUserMessage {
		b.WriteString("The user says:\n")
	}
	b.WriteString(message)
	return b.String()
}

// BuildUserMessageWithDialog is an alias for BuildUserMessage with activeDialog set.
func BuildUserMessageWithDialog(agentID string, md *config.MDFiles, toolSpecs []types.ToolSpec, skills []SkillBrief, knowledge string, tasks *TaskSummary, memoryStr string, activeDialog string, message string, isUserMessage bool) string {
	return assembleUserMessage(agentID, md, toolSpecs, skills, knowledge, tasks, memoryStr, activeDialog, "", message, isUserMessage)
}

func (a *Agent) briefingBudget() string {
	var lines []string
	if a.toolRegistry != nil {
		lines = a.toolRegistry.ActionCostLines()
	}
	return FormatBudget(a.Config, lines)
}

func (a *Agent) finishWithWrapUp(
	ctx context.Context,
	run *activationRun,
	iterLLM llm.Provider,
	iterProvider, iterModel string,
	messages []types.Message,
	reason string,
	pendingAttachments []types.Attachment,
	env *Envelope,
	taskID, trigger string,
	promptDumpRunPrefix *string,
	iteration, totalInputTokens, totalOutputTokens int,
	rootSpan trace.Span,
) {
	privateRun := sensitiveMessages(messages) || sensitiveSpecs(a.toolRegistry.Specs())
	if privateRun {
		ctx = llm.WithPrivateDiagnostics(ctx)
	}
	req := newWrapUpRequest(messages, iterModel, a.Config.EffectiveMaxTokens(), a.Config.EffectiveTemperature(), reason)
	resp, err := iterLLM.Chat(ctx, req)
	if errors.Is(context.Cause(ctx), errRunCancelled) {
		return
	}
	content := wrapUpContent(resp, err, reason)
	if err != nil {
		safeErr := llm.DiagnosticError(ctx, err)
		a.log.Warn("wrap-up chat failed; using fallback", "reason", reason, "error", safeErr)
		a.dumpPrompt(promptDumpRunPrefix, dumpFailed, req, nil, safeErr.Error(), &dumpFinalInfo{
			Iteration: iteration, TotalInputTokens: totalInputTokens, TotalOutputTokens: totalOutputTokens,
		})
	} else {
		if resp != nil && resp.Usage != nil {
			totalInputTokens += resp.Usage.InputTokens
			totalOutputTokens += resp.Usage.OutputTokens
			if a.tokenTracker != nil {
				a.tokenTracker.Record(a.ID, iterProvider, iterModel, resp.Usage.InputTokens, resp.Usage.OutputTokens, 0)
			}
		}
		a.dumpPrompt(promptDumpRunPrefix, dumpFailed, req, resp, reason, &dumpFinalInfo{
			Iteration: iteration, TotalInputTokens: totalInputTokens, TotalOutputTokens: totalOutputTokens,
		})
	}
	if !privateRun {
		a.maybeActionEnvDebug(ctx, trigger, *promptDumpRunPrefix, env, taskID, "FAILED")
	}
	rootSpan.SetAttributes(attribute.String("langfuse.observation.output", diagnosticContent(content, privateRun, 4000)))
	if ctx.Err() != nil {
		return
	}
	if run != nil && !a.commitRun(run) {
		return
	}
	a.emitEvent(ctx, types.EventKindTaskComplete, types.ImportanceHigh,
		map[string]any{"task_description": diagnosticContent(taskDescriptionForTelemetry(env.Message, 500), privateRun, 500), "result_summary": diagnosticContent(content, privateRun, 500)}, taskID)
	a.broadcast(&Envelope{
		AgentID: a.ID,
		Message: types.Message{
			Role:        "assistant",
			Content:     content,
			Attachments: pendingAttachments,
			Timestamp:   time.Now(),
		},
		Done:     true,
		RunID:    env.RunID,
		DialogID: env.DialogID,
	})
}

// FormatNow renders the current instant for the briefing.
//
// Models have no clock. Without this an agent asked to "remind me next
// Tuesday" either refuses or, worse, guesses a date from its training cutoff
// and arms a reminder in the past. Weekday and zone are spelled out because
// both are needed to turn a phrase like "Tuesday at 9" into a timestamp.
func FormatNow(now time.Time) string {
	return now.Format("Monday, 2 January 2006, 15:04 MST (-0700)")
}

// FormatKnowledgeBriefing wraps raw knowledge entries in a <knowledge> tag.
// Returns empty string when knowledge is empty.
func FormatKnowledgeBriefing(knowledge string) string {
	if knowledge == "" {
		return ""
	}
	return "<knowledge>\n" + knowledge + "\n</knowledge>\n"
}

// FormatTaskBriefing wraps a TaskSummary in a <tasks> tag.
// Returns empty string when there is no task data.
func FormatTaskBriefing(ts *TaskSummary) string {
	text := FormatTaskSnapshot(ts)
	if text == "" {
		return ""
	}
	return "<tasks>\n" + text + "\n</tasks>\n"
}

// FormatSkillSnapshot renders a list of active skills into human-readable text.
// Returns empty string when there are no skills.
func FormatSkillSnapshot(skills []SkillBrief) string {
	if len(skills) == 0 {
		return ""
	}
	var b strings.Builder
	for _, sk := range skills {
		fmt.Fprintf(&b, "- **%s** — %s\n", sk.Name, sk.Description)
	}
	return strings.TrimRight(b.String(), "\n")
}

// FormatTaskSnapshot renders a TaskSummary into human-readable text for the
// agent's briefing. Returns empty string when there is no task data.
func FormatTaskSnapshot(ts *TaskSummary) string {
	if ts == nil {
		return ""
	}
	var b strings.Builder

	if len(ts.Intake) > 0 {
		fmt.Fprintf(&b, "### Intake (%d)\n", len(ts.Intake))
		b.WriteString("These tasks need information collected before they can proceed.\n")
		for _, t := range ts.Intake {
			fmt.Fprintf(&b, "- [P%d] %s (%s)\n", t.Priority, t.Title, t.ID)
			if t.Description != "" {
				fmt.Fprintf(&b, "  %s\n", t.Description)
			}
		}
		b.WriteString("\n")
	}

	if len(ts.Todo) > 0 {
		fmt.Fprintf(&b, "### TODO (%d)\n", len(ts.Todo))
		for _, t := range ts.Todo {
			fmt.Fprintf(&b, "- [P%d] %s (%s)\n", t.Priority, t.Title, t.ID)
			if t.Description != "" {
				fmt.Fprintf(&b, "  %s\n", t.Description)
			}
		}
	} else {
		b.WriteString("### TODO (0)\n")
		b.WriteString("No pending tasks.\n")
	}

	if len(ts.Wip) > 0 {
		fmt.Fprintf(&b, "\n### In Progress (%d)\n", len(ts.Wip))
		for _, t := range ts.Wip {
			fmt.Fprintf(&b, "- %s (%s)\n", t.Title, t.ID)
			if t.Description != "" {
				fmt.Fprintf(&b, "  %s\n", t.Description)
			}
		}
	}

	if ts.FinishedToday > 0 {
		fmt.Fprintf(&b, "\nFinished today: %d\n", ts.FinishedToday)
	}

	return strings.TrimRight(b.String(), "\n")
}

// mergeVoiceTranscript replaces voice placeholders with STT text or appends transcript.
func mergeVoiceTranscript(briefingInput, rawContent, transcript string) string {
	if strings.TrimSpace(rawContent) != "" {
		return strings.TrimSpace(rawContent) + "\n\n" + transcript
	}
	placeholders := []string{
		"The user sent a voice message (audio attached).",
		"The user sent images and voice audio (attached).",
	}
	for _, ph := range placeholders {
		if strings.Contains(briefingInput, ph) {
			return strings.Replace(briefingInput, ph, transcript, 1)
		}
	}
	return transcript
}

// userInputForBriefing fills BuildUserMessage when the client sends media without a text caption.
func userInputForBriefing(m types.Message) string {
	if strings.TrimSpace(m.Content) != "" {
		return m.Content
	}
	if len(m.Images) > 0 && len(m.Audio) > 0 {
		return "The user sent images and voice audio (attached)."
	}
	if len(m.Images) > 0 {
		return "The user sent one or more images (attached)."
	}
	if len(m.Audio) > 0 {
		return "The user sent a voice message (audio attached)."
	}
	return m.Content
}

// taskDescriptionForTelemetry summarizes user turns for events/spans without raw audio payloads.
func taskDescriptionForTelemetry(m types.Message, max int) string {
	if len(m.Audio) == 0 {
		return truncate(m.Content, max)
	}
	if strings.TrimSpace(m.Content) == "" {
		return truncate("[voice input]", max)
	}
	return truncate("[voice input] "+m.Content, max)
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// toolResultVisionMessage turns tool-captured images into a user-role follow-up
// so providers that drop images on role=tool still see the pixels. Returns nil
// when there are no images or vision is disabled for this agent.
func toolResultVisionMessage(images []types.ImagePart, visionDisabled bool) *types.Message {
	if len(images) == 0 || visionDisabled {
		return nil
	}
	return &types.Message{
		Role:    "user",
		Content: "[browser_live screenshot of the current tab]",
		Images:  images,
	}
}

// sanitizeToolContent makes a tool result safe to send back to an LLM provider
// as a message. Tool outputs can contain bytes that a provider's JSON API
// rejects — invalid UTF-8 (e.g. a binary blob a tool surfaced raw) or NUL
// bytes — and a single rejected tool message fails the entire conversation.
// This is a last-resort backstop: tools should avoid emitting binary in the
// first place (see syscall.vault.read), but this guarantees no tool can poison
// the request regardless. Valid text is returned unchanged.
func sanitizeToolContent(s string) string {
	if utf8.ValidString(s) && !strings.ContainsRune(s, 0) {
		return s
	}
	// Replace invalid UTF-8 sequences with the replacement rune, then strip
	// NUL bytes which remain invalid to some providers even within valid UTF-8.
	cleaned := strings.ToValidUTF8(s, "�")
	cleaned = strings.ReplaceAll(cleaned, "\x00", "�")
	return cleaned
}
