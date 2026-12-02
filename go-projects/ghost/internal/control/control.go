package control

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/chat"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialog"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/memory"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/reminder"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/skills"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store/pgstore"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tasks"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/toolbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/usage"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/world"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

// Config holds control plane configuration.
type Config struct {
	DataDir       string // Ghost internal data root (/mnt/data or ./data)
	WorkspaceDir  string // Agent workspace root (/mnt/workspace or ""); empty = use DataDir
	AgentsDir     string
	SkillsDir     string
	SkillsInclude []string // optional allowlist: only these subdirectory names from SkillsDir
	SkillsExclude []string // optional denylist: skip these subdirectory names from SkillsDir
	SkillsExtra   []string // optional extra catalog roots from paths.skills_extra
	TasksDir      string   // Global task templates (architect/tasks)
	WorldsDir     string
	SnippetsDir   string // DSL shared snippet templates (architect/snippets)
	BasesDir      string // DSL base archetypes for extends (architect/bases)
	World         string
	// WorldID is the YAML world_id path segment (e.g. world0) for shared Docker volumes; empty if unset.
	WorldID        string
	Agents         []config.WorldCfgAgent            // explicit agent manifest from world-config.yaml
	Toolboxes      map[string]config.WorldCfgToolbox // world-level toolbox allow-list; nil = allow all
	WorldState     map[string]string                 // initial world state KV pairs from config
	Syscalls       *config.WorldCfgSyscalls          // syscall config (action cost, etc.); nil = default cost 0
	ToolCosts      *config.WorldCfgToolCosts         // unified tool cost overrides; nil = use legacy Syscalls + hardcoded
	ToolPrivileges map[string][]string               // privilege group definitions from world-config.yaml
	CLIPolicy      *config.CLIPolicy                 // tiered CLI command policy; nil = flat cost + legacy denylist
	SharedChat     *config.WorldCfgSharedChat        // optional shared_chat.startup channels from world-config.yaml (deprecated; prefer ChatPolicy)
	ChatPolicy     *config.WorldCfgChatPolicy        // send-side chat permissions + startup channels; nil = unrestricted

	// Vault binds the world to a GhostVault tenant. When nil, syscall.vault.* tools
	// are not registered even if listed in tools.md.
	Vault *config.WorldCfgVault

	// ArtifactReposDir is the base directory for bare Git artifact repos
	// (e.g. /mnt/repos). Each business repo lives at {ArtifactReposDir}/{repoID}/
	// where repoID = business_slug. Multiple agents share one repo.
	// When set, the control plane initializes a GitOps helper that agents
	// use to clone/commit artifact repos. When empty, artifact repo integration is disabled.
	ArtifactReposDir string

	// ReminderTZ is the IANA zone reminders are interpreted in when the agent
	// does not name one, e.g. "America/Los_Angeles". Ghost runs in UTC in
	// Docker, so without this "9am every Tuesday" would arm at 9am UTC — the
	// middle of the night for the user who asked for it. Empty = server local.
	ReminderTZ string

	// PGStore is an optional PostgreSQL-backed store for agent data.
	// When non-nil, agent records, memories, and skills are persisted to Postgres.
	// When nil, the file-based backends are used (backward compatible).
	PGStore *pgstore.Store

	// AgentStore overrides PGStore.Agents for lifecycle lookup, stop, and
	// restore. Production leaves this nil. Tests use it to avoid Postgres.
	AgentStore store.AgentStore

	// PromptDebugDir, when non-empty, enables prompt dumps under this root:
	// LLM JSON under {PromptDebugDir}/llm/{agentID}/{YYYYMMDD}/, cursor-agent (and
	// claude-agent) tool runs under {PromptDebugDir}/cursor-cli/{agentID}/{YYYYMMDD}/.
	PromptDebugDir string

	// SharedDirs maps virtual workspace prefixes to physical directories
	// that all agents can read (but not write) via workspace.read.
	// Example: {"sites-template": "/mnt/shared/sites-template"}
	SharedDirs map[string]string

	// RequireRemoteDevtools, when true, prevents silent fallback to local
	// mode for cli/workspace tools. If the devtools sidecar is unreachable,
	// tools return an explicit error instead of using broken local paths.
	RequireRemoteDevtools bool

	// SecretsMasterKey enables encrypted per-agent secret storage (AES-GCM).
	// When empty, POST/GET /api/agents/{id}/secrets is unavailable. Typically
	// the same value as SESSION_SECRET on the API server.
	SecretsMasterKey string
	// SecretsMasterKeyPrevious holds prior SESSION_SECRET values (from SESSION_SECRET_PREVIOUS)
	// so rows encrypted under an old key can be decrypted and lazily re-encrypted.
	SecretsMasterKeyPrevious []string
}

// Plane is the central control plane managing all agents.
type Plane struct {
	cfg            Config
	llmRegistry    *llm.Registry
	tokenTracker   *usage.Tracker
	skillCatalog   *skills.Catalog
	taskCatalog    *tasks.Catalog
	worldState     *world.State
	worldConfig    *config.WorldConfig
	templateEngine *config.TemplateEngine
	eventStore     events.Store
	eventEmitter   events.Emitter
	chatHub        *chat.Hub
	ctx            context.Context

	outputObserversMu sync.RWMutex
	outputObservers   map[chan *agent.Envelope]struct{}
	outputCtx         context.Context

	mu     sync.RWMutex
	agents map[string]*managedAgent

	worldMu         sync.RWMutex
	worldLoaded     bool
	loadedConfigRel string
	loadedWorldName string

	schedCancel context.CancelFunc
	schedWG     sync.WaitGroup

	// reminderFires hands the true due time from the scheduler to
	// syscall.reminder.report. AgentSender carries only a string, so without
	// this the report would have to trust the model to copy a timestamp back.
	reminderFires *reminder.Log

	// globalModelOverride is an in-memory patch applied to all agents unless a
	// per-agent override is active. Lost on process restart.
	globalModelOverride atomic.Pointer[agent.ModelOverride]

	// passwordSessions holds unwrapped password-book data keys for their unlock
	// window. It lives on the Plane, not on any per-agent object, because agent
	// tool registries are rebuilt whenever secrets or config change — a map held
	// there would silently relock every book as a side effect of an unrelated
	// update. Never persisted: a process restart relocks, which is correct.
	passwordSessions *passwordbook.Sessions
	passwordBroker   *passwordbook.Broker
}

type managedAgent struct {
	agent       *agent.Agent
	executor    *sandbox.Executor
	wsExecutors []sandbox.Runner
	cancel      context.CancelFunc
	done        chan struct{}

	// toolAccess is the resolved tool-access policy for this agent.
	// nil when the agent does not use the tool access system (backward compat).
	toolAccess *config.ToolAccess

	// skillTools tracks workspace tools and executors loaded for each skill,
	// keyed by skill name. Protected by Plane.mu.
	skillTools map[string]*skillToolSet

	// Devtools sidecar executor (nil when using local sandbox for CLI).
	devtoolsRemote *toolbox.RemoteExecutor
	// baseDevtoolsEnv is AGENT_ID + AGENT_WORKSPACE for the sidecar.
	baseDevtoolsEnv map[string]string
	// persistentDevtoolsEnv is merged from PG-scoped secrets + optional legacy .enc file (see resolvePersistentDevtoolsSecrets).
	persistentDevtoolsEnv map[string]string
	// runtimePatchDevtoolsEnv is PATCH /api/agents/{id}/env only; wins over persisted layers.
	runtimePatchDevtoolsEnv map[string]string
	devtoolsEnvMu           sync.Mutex

	// rebuildTools rebuilds the built-in tool registry for this agent in
	// place. Used when per-agent state changes (e.g. GHOST_VAULT_KEY merged
	// via /api/agents/{id}/secrets) and we need vault syscalls to pick up
	// the new key without restarting the agent.
	rebuildTools func()

	// Dialog wiring. All three are created together in CreateAgent and
	// shared across transports (WS / SSE / Slack). nil only when the agent
	// was created without a DataDir or when the vault binding is missing
	// (in which case dialog writes are skipped, but the binder/index still
	// runs locally so a dialog id can be allocated for UI consistency).
	dialogIndex  *dialog.Index
	dialogBinder *dialog.Binder
	dialogWriter *dialog.VaultWriter
}

// DialogBinder returns the per-agent dialog binder (or nil if dialogs are
// disabled for this agent). Transports use this to resolve session keys
// into dialog ids before calling Agent.Send.
func (p *Plane) DialogBinder(agentID string) *dialog.Binder {
	p.mu.RLock()
	defer p.mu.RUnlock()
	ma, ok := p.agents[agentID]
	if !ok {
		return nil
	}
	return ma.dialogBinder
}

// DialogIndex returns the per-agent dialog index for REST handlers and
// syscall.dialog.* tools. Returns nil when dialogs are disabled.
func (p *Plane) DialogIndex(agentID string) *dialog.Index {
	p.mu.RLock()
	defer p.mu.RUnlock()
	ma, ok := p.agents[agentID]
	if !ok {
		return nil
	}
	return ma.dialogIndex
}

// DialogWriter returns the per-agent Vault writer; nil when no vault binding.
// Transports use this after broadcasting a final assistant turn to persist
// the (user, assistant) pair to GhostVault under user_dialog/.
func (p *Plane) DialogWriter(agentID string) *dialog.VaultWriter {
	p.mu.RLock()
	defer p.mu.RUnlock()
	ma, ok := p.agents[agentID]
	if !ok {
		return nil
	}
	return ma.dialogWriter
}

type skillToolSet struct {
	toolNames []string
	executor  sandbox.Runner
}

// toolCostResolver implements tools.CostConfigurer from WorldCfgToolCosts.
type toolCostResolver struct {
	cfg *config.WorldCfgToolCosts
}

func (r *toolCostResolver) ToolActionCost(name string) (int, bool) {
	if r.cfg == nil || r.cfg.Tools == nil {
		return 0, false
	}
	cost, ok := r.cfg.Tools[name]
	return cost, ok
}

func (r *toolCostResolver) DefaultActionCost() (int, bool) {
	if r.cfg == nil {
		return 0, false
	}
	return r.cfg.Default, true
}

// syscallConfigResolver implements tools.SyscallConfigurer from WorldCfgSyscalls.
// Deprecated: kept for backward compat when tool_costs is absent.
type syscallConfigResolver struct {
	cfg *config.WorldCfgSyscalls
}

func (r *syscallConfigResolver) SyscallActionCost(name string) int {
	if r.cfg == nil {
		return 0
	}
	var cost *int
	if entry, ok := r.cfg.Calls[name]; ok && entry.ActionCost != nil {
		cost = entry.ActionCost
	} else if r.cfg.Default.ActionCost != nil {
		cost = r.cfg.Default.ActionCost
	}
	if cost != nil {
		return *cost
	}
	return 0
}

func New(ctx context.Context, cfg Config) (*Plane, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, fmt.Errorf("control: create data dir: %w", err)
	}

	llmReg := llm.NewRegistry()
	llmReg.Register(llm.NewTracedProvider(llm.NewAnthropicProvider(config.DefaultModels["anthropic"])))
	llmReg.Register(llm.NewTracedProvider(llm.NewOpenAIProvider(config.DefaultModels["openai"])))
	llmReg.Register(llm.NewTracedProvider(llm.NewGeminiProvider(config.DefaultModels["gemini"])))

	skillRoots := make([]skills.CatalogRoot, 0, 2+len(cfg.SkillsExtra))
	if strings.TrimSpace(cfg.SkillsDir) != "" {
		skillRoots = append(skillRoots, skills.CatalogRoot{
			Path:    cfg.SkillsDir,
			Include: cfg.SkillsInclude,
			Exclude: cfg.SkillsExclude,
		})
	}
	for _, extra := range cfg.SkillsExtra {
		if strings.TrimSpace(extra) != "" {
			skillRoots = append(skillRoots, skills.CatalogRoot{Path: extra})
		}
	}
	if cfg.WorldsDir != "" && cfg.World != "" {
		skillRoots = append(skillRoots, skills.CatalogRoot{Path: filepath.Join(cfg.WorldsDir, cfg.World, "skills")})
	}
	catalog, err := skills.LoadCatalog(skillRoots...)
	if err != nil {
		return nil, fmt.Errorf("control: load skill catalog: %w", err)
	}
	slog.Info("skill catalog loaded", "roots", skillRoots, "skills", len(catalog.List()))

	taskDirs := []string{cfg.TasksDir}
	if cfg.WorldsDir != "" && cfg.World != "" {
		taskDirs = append(taskDirs, filepath.Join(cfg.WorldsDir, cfg.World, "tasks"))
	}
	taskCat, err := tasks.LoadCatalog(taskDirs...)
	if err != nil {
		return nil, fmt.Errorf("control: load task catalog: %w", err)
	}
	slog.Info("task catalog loaded", "templates", len(taskCat.List()))

	te := config.NewTemplateEngine(cfg.SnippetsDir, cfg.BasesDir)
	if err := taskCat.ExpandBodies(te.ExpandText); err != nil {
		return nil, fmt.Errorf("control: expand task templates: %w", err)
	}

	walDir := filepath.Join(cfg.DataDir, "events")
	evStore := events.NewMemoryStore(events.WithWAL(walDir))
	evEmitter := events.NewStoreEmitter(evStore, nil)

	pacificTZ, _ := time.LoadLocation("America/Los_Angeles")
	tracker := usage.NewTracker(pacificTZ)
	if cfg.PGStore != nil {
		tracker.SetPersistentStore(cfg.PGStore.Usage)
		tracker.SetToolPersistentStore(cfg.PGStore.ToolUsage)
	}

	p := &Plane{
		cfg:              cfg,
		llmRegistry:      llmReg,
		tokenTracker:     tracker,
		skillCatalog:     catalog,
		taskCatalog:      taskCat,
		templateEngine:   te,
		eventStore:       evStore,
		eventEmitter:     evEmitter,
		ctx:              ctx,
		outputCtx:        ctx,
		reminderFires:    reminder.NewLog(),
		agents:           make(map[string]*managedAgent),
		outputObservers:  make(map[chan *agent.Envelope]struct{}),
		passwordSessions: passwordbook.New(passwordbook.DefaultTTL),
		passwordBroker:   passwordbook.NewBroker(),
	}
	go p.passwordSessions.RunJanitor(ctx.Done())

	p.chatHub = chat.NewHub(
		func(agentID, senderID, senderName, channelName, content string) {
			a, ok := p.GetAgent(agentID)
			if !ok {
				return
			}
			a.Send(&agent.Envelope{
				AgentID: senderID,
				Message: types.Message{
					Role:      "user",
					Content:   fmt.Sprintf("[#%s from %s] %s", channelName, senderName, content),
					Timestamp: time.Now(),
				},
			})
		},
		func(teamID string) []string {
			if p.cfg.PGStore == nil || p.cfg.PGStore.Agents == nil {
				return nil
			}
			recs, err := p.cfg.PGStore.Agents.List(context.Background(), store.AgentFilter{})
			if err != nil {
				return nil
			}
			var ids []string
			for _, r := range recs {
				if r.TeamID == teamID {
					ids = append(ids, r.ID)
				}
			}
			return ids
		},
		func(agentID string) string {
			a, ok := p.GetAgent(agentID)
			if !ok {
				return agentID
			}
			return a.Config.Name
		},
	)

	p.loadGlobalLLMFromDB(ctx)

	p.SweepReencryptSecretsAtBoot(ctx)

	return p, nil
}

// BootWorld loads world metadata and starts all agents declared in the config.
// All agents are instantiated from archetypes in the agents directory.
func (p *Plane) BootWorld() error {
	if p.cfg.WorldsDir == "" || p.cfg.World == "" {
		slog.Info("no world configured, skipping world boot")
		return nil
	}

	worldDir := filepath.Join(p.cfg.WorldsDir, p.cfg.World)
	wc, err := config.LoadWorld(worldDir)
	if err != nil {
		return fmt.Errorf("control: load world: %w", err)
	}
	p.worldConfig = wc

	stateDir := filepath.Join(p.cfg.DataDir, "world")
	ws, err := world.NewState(stateDir)
	if err != nil {
		return fmt.Errorf("control: init world state: %w", err)
	}
	if len(p.cfg.WorldState) > 0 {
		if err := ws.Populate(p.cfg.WorldState); err != nil {
			return fmt.Errorf("control: populate world state: %w", err)
		}
		slog.Info("world state populated", "keys", len(p.cfg.WorldState))
	}
	p.worldState = ws

	slog.Info("booting world", "world", wc.Name, "agents", len(p.cfg.Agents))

	for _, entry := range p.cfg.Agents {
		name := entry.Name
		if name == "" {
			name = entry.ID
		}
		archetype := entry.Archetype
		if archetype == "" {
			archetype = entry.ID
		}

		cfg := types.AgentConfig{
			ID:        entry.ID,
			Name:      name,
			Archetype: archetype,
			TeamID:    entry.TeamID,
			Kind:      types.AgentKindPersistent,
			ConfigDir: p.resolveArchetypeDir(archetype),
		}

		if _, err := p.CreateAgent(p.ctx, cfg); err != nil {
			slog.Error("failed to start agent", "agent", entry.ID, "archetype", archetype, "error", err)
		}
	}

	p.ensureStartupSharedChannels()
	return nil
}

func (p *Plane) ensureStartupSharedChannels() {
	// Prefer chat_policy.startup_channels; fall back to legacy shared_chat.startup.
	var entries []config.WorldCfgStartupChannel
	if cp := p.cfg.ChatPolicy; cp != nil && len(cp.StartupChannels) > 0 {
		entries = cp.StartupChannels
	} else if sc := p.cfg.SharedChat; sc != nil {
		entries = sc.Startup
	}
	if len(entries) == 0 {
		return
	}
	ctx := context.Background()
	for _, entry := range entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			slog.Warn("startup_channels: empty name, skipping")
			continue
		}
		creator := strings.TrimSpace(entry.CreatorID)
		if creator == "" {
			slog.Warn("startup_channels: missing creator_id, skipping", "channel", name)
			continue
		}
		var members []string
		for _, m := range entry.Members {
			m = strings.TrimSpace(m)
			if m != "" {
				members = append(members, m)
			}
		}
		opts := chat.CreateOpts{
			TeamID:  strings.TrimSpace(entry.TeamID),
			Members: members,
			Gated:   entry.Gated,
		}
		if err := p.chatHub.CreateChannel(ctx, name, creator, opts); err != nil {
			slog.Warn("startup_channels: create channel failed", "channel", name, "error", err)
			continue
		}
		slog.Info("startup_channels: channel ready", "channel", name, "creator", creator, "extra_members", len(members))
	}
}

// BootFromStore restores dynamic agents persisted in the database that were
// running or idle before the last shutdown. Persistent agents are skipped
// (managed exclusively by BootWorld). Stopped agents are not restored.
func (p *Plane) BootFromStore(ctx context.Context) error {
	if p.cfg.PGStore == nil {
		return nil
	}

	running, err := p.cfg.PGStore.Agents.List(ctx, store.AgentFilter{Status: "running"})
	if err != nil {
		return fmt.Errorf("control: list running agents from store: %w", err)
	}

	idle, err := p.cfg.PGStore.Agents.List(ctx, store.AgentFilter{Status: "idle"})
	if err != nil {
		return fmt.Errorf("control: list idle agents from store: %w", err)
	}

	restored := 0
	for _, rec := range running {
		if rec.Kind == string(types.AgentKindPersistent) {
			continue
		}
		if _, exists := p.GetAgent(rec.ID); exists {
			continue
		}

		cfg := types.AgentConfig{
			ID:        rec.ID,
			Name:      rec.Name,
			Archetype: rec.Archetype,
			TeamID:    rec.TeamID,
			Kind:      types.AgentKind(rec.Kind),
		}
		if cfg.Archetype != "" {
			cfg.ConfigDir = p.resolveArchetypeDir(cfg.Archetype)
		}

		if _, err := p.CreateAgent(ctx, cfg); err != nil {
			slog.Error("failed to restore agent from store", "agent_id", rec.ID, "archetype", rec.Archetype, "error", err)
			continue
		}
		restored++
	}

	for _, rec := range idle {
		if rec.Kind == string(types.AgentKindPersistent) {
			continue
		}
		if _, exists := p.GetAgent(rec.ID); exists {
			continue
		}

		cfg := types.AgentConfig{
			ID:            rec.ID,
			Name:          rec.Name,
			Archetype:     rec.Archetype,
			TeamID:        rec.TeamID,
			Kind:          types.AgentKind(rec.Kind),
			InitialStatus: types.AgentStatusIdle,
		}
		if cfg.Archetype != "" {
			cfg.ConfigDir = p.resolveArchetypeDir(cfg.Archetype)
		}

		if _, err := p.CreateAgent(ctx, cfg); err != nil {
			slog.Error("failed to restore idle agent from store", "agent_id", rec.ID, "archetype", rec.Archetype, "error", err)
			continue
		}
		restored++
	}

	if restored > 0 {
		slog.Info("agents restored from store", "count", restored)
	}
	return nil
}

func (p *Plane) agentRecords() store.AgentStore {
	if p.cfg.AgentStore != nil {
		return p.cfg.AgentStore
	}
	if p.cfg.PGStore != nil {
		return p.cfg.PGStore.Agents
	}
	return nil
}

// LookupStoredAgent returns the persisted agent record, or nil if none exists.
func (p *Plane) LookupStoredAgent(ctx context.Context, id string) *store.Agent {
	st := p.agentRecords()
	if st == nil {
		return nil
	}
	rec, err := st.Get(ctx, id)
	if err != nil || rec == nil {
		return nil
	}
	return rec
}

// RestoreAgent looks up an agent by ID in the persistent store and creates it
// in the control plane if found. Returns true if the agent is now running
// (either freshly restored or already present). Returns false if the agent
// cannot be found, is stored as stopped, or restoration fails.
//
// Stopped agents must not be lazy-started. GET/chat/secrets callers would
// otherwise revive a retired team.
func (p *Plane) RestoreAgent(ctx context.Context, id string) bool {
	if _, exists := p.GetAgent(id); exists {
		return true
	}
	st := p.agentRecords()
	if st == nil {
		return false
	}

	rec, err := st.Get(ctx, id)
	if err != nil || rec == nil {
		return false
	}
	if rec.Status == string(types.AgentStatusStopped) {
		slog.Info("skip lazy-restore of stopped agent", "agent_id", id)
		return false
	}

	cfg := types.AgentConfig{
		ID:        rec.ID,
		Name:      rec.Name,
		Archetype: rec.Archetype,
		TeamID:    rec.TeamID,
		Kind:      types.AgentKind(rec.Kind),
		Metadata:  rec.Metadata,
	}
	if rec.Status == "idle" {
		cfg.InitialStatus = types.AgentStatusIdle
	}
	if cfg.Archetype != "" {
		cfg.ConfigDir = p.resolveArchetypeDir(cfg.Archetype)
	}

	if _, err := p.CreateAgent(ctx, cfg); err != nil {
		slog.Error("failed to lazy-restore agent", "agent_id", id, "error", err)
		return false
	}
	slog.Info("agent lazy-restored from store", "agent_id", id, "archetype", rec.Archetype)
	return true
}

// StartAgent resumes a stopped agent or creates a new dynamic agent.
// If the agent is already running, it returns the existing instance.
// If the agent is idle, it transitions to running.
// If the agent exists in the store as stopped, it restores it.
func (p *Plane) StartAgent(ctx context.Context, id string) (*agent.Agent, error) {
	if a, exists := p.GetAgent(id); exists {
		if a.GetStatus() == types.AgentStatusIdle {
			a.SetRunning()
			if p.cfg.PGStore != nil {
				_ = p.cfg.PGStore.Agents.UpdateStatus(ctx, id, "running")
			}
			slog.Info("agent activated from idle", "agent_id", id)
		}
		return a, nil
	}

	if p.cfg.PGStore != nil {
		rec, err := p.cfg.PGStore.Agents.Get(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("control: lookup agent %q: %w", id, err)
		}
		if rec != nil {
			cfg := types.AgentConfig{
				ID:        rec.ID,
				Name:      rec.Name,
				Archetype: rec.Archetype,
				Kind:      types.AgentKind(rec.Kind),
			}
			if cfg.Archetype != "" {
				cfg.ConfigDir = p.resolveArchetypeDir(cfg.Archetype)
			}
			a, err := p.CreateAgent(ctx, cfg)
			if err != nil {
				return nil, err
			}
			slog.Info("agent started from store", "agent_id", id)
			return a, nil
		}
	}

	return nil, fmt.Errorf("control: agent %q not found", id)
}

// IdleAgent transitions a running or idle agent to idle (warm standby).
// The agent remains in memory and continues processing inbox messages, but
// the heartbeat/ghost-whisper loop is paused. The idle status is persisted to
// the database so it survives GIS restarts.
func (p *Plane) IdleAgent(id string) error {
	p.mu.RLock()
	ma, ok := p.agents[id]
	p.mu.RUnlock()
	if !ok {
		return fmt.Errorf("control: agent %q not found (must be running or idle)", id)
	}
	ma.agent.SetIdle()
	if p.cfg.PGStore != nil {
		if err := p.cfg.PGStore.Agents.UpdateStatus(context.Background(), id, "idle"); err != nil {
			slog.Warn("failed to persist idle status", "agent_id", id, "error", err)
		}
	}
	slog.Info("agent set to idle", "agent_id", id)
	return nil
}

// CleanAgent wipes all runtime data (memory, skills) for an agent while
// keeping its record. If the agent is running, it is stopped first.
func (p *Plane) CleanAgent(ctx context.Context, id string) error {
	if _, exists := p.GetAgent(id); exists {
		if err := p.StopAgent(id); err != nil {
			return fmt.Errorf("control: stop before clean: %w", err)
		}
	}

	if p.cfg.PGStore != nil {
		rec, err := p.cfg.PGStore.Agents.Get(ctx, id)
		if err != nil || rec == nil {
			return fmt.Errorf("control: agent %q not found in store", id)
		}
		if err := p.cfg.PGStore.Agents.CleanData(ctx, id); err != nil {
			return fmt.Errorf("control: clean agent data: %w", err)
		}
	}

	// Wipe the per-agent dialog volume index. Vault bodies are reclaimed by
	// the forget worker on TTL; we just drop the local index so the UI does
	// not show stale dialog metadata after a reset.
	if p.cfg.DataDir != "" {
		dialogDir := filepath.Join(p.cfg.DataDir, "agents", id, "dialogs")
		if err := os.RemoveAll(dialogDir); err != nil {
			slog.Warn("control: remove dialog dir", "agent_id", id, "error", err)
		}
	}

	slog.Info("agent data cleaned", "agent_id", id)
	return nil
}

// CreateAgent creates and starts a new agent from an archetype.
// The archetype provides static config (soul, dharma, goal, tools, agent.md).
// The agent instance owns its own data directory for memory and skills.
// If the agent was previously active, existing data is preserved (re-login).
func (p *Plane) CreateAgent(ctx context.Context, cfg types.AgentConfig) (*agent.Agent, error) {
	p.mu.Lock()
	if ma, exists := p.agents[cfg.ID]; exists {
		agentInst := ma.agent
		rebuild := ma.rebuildTools
		p.mu.Unlock()
		p.applyCreateAgentMetadata(ctx, cfg.ID, cfg.Metadata, rebuild)
		p.syncInMemoryAgentMetadata(cfg.ID, cfg.Metadata)
		return agentInst, nil
	}
	p.mu.Unlock()

	if cfg.Kind == "" {
		cfg.Kind = types.AgentKindDynamic
	}

	if cfg.Kind == types.AgentKindSystem {
		if p.cfg.PGStore != nil {
			rec := &store.Agent{
				ID:        cfg.ID,
				Archetype: cfg.Archetype,
				Name:      cfg.Name,
				WorldID:   p.cfg.World,
				TeamID:    cfg.TeamID,
				Kind:      string(cfg.Kind),
				Status:    "stopped",
			}
			if existing, _ := p.cfg.PGStore.Agents.Get(ctx, cfg.ID); existing != nil {
				return nil, nil
			}
			if err := p.cfg.PGStore.Agents.Create(ctx, rec); err != nil {
				return nil, fmt.Errorf("control: create system agent record: %w", err)
			}
		}
		slog.Info("system agent registered", "agent_id", cfg.ID)
		return nil, nil
	}

	// Resolve archetype config directory: archetype -> id -> default
	if cfg.ConfigDir == "" {
		if cfg.Archetype != "" {
			cfg.ConfigDir = p.resolveArchetypeDir(cfg.Archetype)
		} else {
			cfg.ConfigDir = p.resolveArchetypeDir(cfg.ID)
			if info, err := os.Stat(cfg.ConfigDir); err != nil || !info.IsDir() {
				cfg.ConfigDir = filepath.Join(p.cfg.AgentsDir, "default")
			}
		}
	}
	if cfg.Archetype == "" {
		cfg.Archetype = filepath.Base(cfg.ConfigDir)
	}
	if cfg.DataDir == "" {
		cfg.DataDir = filepath.Join(p.cfg.DataDir, "agents", cfg.ID)
	}
	if p.cfg.WorkspaceDir != "" {
		cfg.WorkspaceDir = filepath.Join(p.cfg.WorkspaceDir, cfg.ID)
	} else {
		cfg.WorkspaceDir = cfg.DataDir
	}
	if cfg.MaxMemoryBytes == 0 {
		cfg.MaxMemoryBytes = 10 * 1024 * 1024
	}
	// Dialog defaults. See pkg/types/types.go AgentConfig and docs/dialog.md.
	if cfg.DialogMaxTurns == 0 {
		cfg.DialogMaxTurns = 20
	}
	if cfg.DialogMaxChars == 0 {
		cfg.DialogMaxChars = 16 * 1024
	}
	if cfg.DialogTTLSeconds == 0 {
		cfg.DialogTTLSeconds = dialog.DefaultDialogTTLSeconds
	}

	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("control: create agent data dir: %w", err)
	}
	if err := os.Chmod(cfg.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("control: set agent data dir permissions: %w", err)
	}
	if cfg.WorkspaceDir != cfg.DataDir {
		if err := os.MkdirAll(cfg.WorkspaceDir, 0o755); err != nil {
			return nil, fmt.Errorf("control: create agent workspace dir: %w", err)
		}
	}

	configLoader, err := config.NewLoader(cfg.ConfigDir, config.WithTemplateEngine(p.templateEngine))
	if err != nil {
		return nil, fmt.Errorf("control: load config for %q: %w", cfg.ID, err)
	}

	mdFiles := configLoader.Get()
	if err := p.applyAgentMD(mdFiles, &cfg); err != nil {
		return nil, fmt.Errorf("control: agent %q: %w", cfg.ID, err)
	}
	applyDefaultSandboxLimits(&cfg)

	provider, err := p.llmRegistry.Get(cfg.LLMProvider)
	if err != nil {
		return nil, fmt.Errorf("control: get llm provider: %w", err)
	}

	var mem memory.Provider
	if p.cfg.PGStore != nil {
		tokenBudget := int(cfg.MaxMemoryBytes / 4)
		mem = memory.NewPGProvider(cfg.ID, p.cfg.PGStore.Memory, tokenBudget)
	} else {
		memDir := filepath.Join(cfg.DataDir, "memory")
		fileMem, memErr := memory.NewStore(memDir, cfg.MaxMemoryBytes)
		if memErr != nil {
			return nil, fmt.Errorf("control: create memory store: %w", memErr)
		}
		mem = fileMem
	}

	sandboxCfg := sandbox.DefaultConfig(cfg.WorkspaceDir)
	sandboxCfg.AgentID = cfg.ID
	sandboxCfg.DenyCommands = cfg.Sandbox.DenyCommands
	// Cgroup limits are NOT set on the ghost-side executor. Ghost is a pure
	// control plane without cgroup write access; resource limits are enforced
	// by the toolbox-server container instead.
	if cfg.Privileged {
		sandboxCfg.Env = []string{
			"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
			"HOME=" + cfg.WorkspaceDir,
			"AGENT_WORKSPACE=" + cfg.WorkspaceDir,
			"AGENT_ID=" + cfg.ID,
		}
	}
	if len(cfg.Env) > 0 {
		env := make([]string, 0, len(cfg.Env)+2)
		for k, v := range cfg.Env {
			env = append(env, k+"="+v)
		}
		env = append(env, "AGENT_WORKSPACE="+cfg.WorkspaceDir, "AGENT_ID="+cfg.ID)
		sandboxCfg.Env = env
	}
	executor := sandbox.NewExecutor(sandboxCfg)

	// Persist agent row first so that FK-dependent tables (agent_skills, etc.) can reference it.
	var pgExisting *store.Agent
	if p.cfg.PGStore != nil {
		desiredStatus := "running"
		if cfg.InitialStatus == types.AgentStatusIdle {
			desiredStatus = "idle"
		}
		rec := &store.Agent{
			ID:        cfg.ID,
			Archetype: cfg.Archetype,
			Name:      cfg.Name,
			WorldID:   p.cfg.World,
			TeamID:    cfg.TeamID,
			Kind:      string(cfg.Kind),
			Status:    desiredStatus,
			Metadata:  cfg.Metadata,
		}
		if existing, _ := p.cfg.PGStore.Agents.Get(ctx, cfg.ID); existing != nil {
			pgExisting = existing
			_ = p.cfg.PGStore.Agents.UpdateStatus(ctx, cfg.ID, desiredStatus)
			if len(cfg.Metadata) > 0 {
				if _, err := p.mergeAgentMetadata(ctx, cfg.ID, cfg.Metadata); err != nil {
					slog.Warn("failed to merge agent metadata", "agent_id", cfg.ID, "error", err)
				}
			}
		} else {
			if err := p.cfg.PGStore.Agents.Create(ctx, rec); err != nil {
				slog.Warn("failed to persist agent record", "agent_id", cfg.ID, "error", err)
			}
		}
	}

	agentMD := config.ParseAgentMD(mdFiles.Config)
	coreSkills := agentMD.CoreSkills
	if len(coreSkills) == 0 {
		coreSkills = agentMD.DefaultSkills
	}

	var skillState skills.StateProvider
	if p.cfg.PGStore != nil {
		pgSS, ssErr := skills.LoadPGState(cfg.ID, p.cfg.PGStore.Skills, coreSkills)
		if ssErr != nil {
			return nil, fmt.Errorf("control: load pg skill state for %q: %w", cfg.ID, ssErr)
		}
		skillState = pgSS
	} else {
		fileSS, ssErr := skills.LoadState(cfg.DataDir)
		if ssErr != nil {
			return nil, fmt.Errorf("control: load skill state for %q: %w", cfg.ID, ssErr)
		}
		skillState = fileSS
	}

	if len(coreSkills) > 0 {
		for _, name := range coreSkills {
			if err := skillState.EnsureCore(name); err != nil {
				slog.Warn("skill bootstrap failed", "agent_id", cfg.ID, "skill", name, "error", err)
			}
		}
		slog.Info("bootstrapped core skills", "agent_id", cfg.ID, "skills", coreSkills)
	}

	toolReg, wsExecutors, toolAccess, wsClient, devtoolsRunner := p.buildToolRegistry(mdFiles, executor, cfg, skillState)

	var devRX *toolbox.RemoteExecutor
	if dr, ok := devtoolsRunner.(*toolbox.RemoteExecutor); ok {
		devRX = dr
	}
	baseDevtools := map[string]string{
		"AGENT_ID":        devtoolsRemoteAgentID(p.cfg.WorldID, cfg.ID),
		"AGENT_WORKSPACE": cfg.WorkspaceDir,
	}

	if p.cfg.PGStore != nil && p.cfg.PGStore.Knowledge != nil {
		p.provisionOwnedKnowledge(ctx, cfg)
	}

	var knowledgeFetcher func() string
	if p.cfg.PGStore != nil && p.cfg.PGStore.Knowledge != nil {
		ks := p.cfg.PGStore.Knowledge
		fetchAgentID := cfg.ID
		knowledgeFetcher = func() string {
			body, err := buildKnowledgeBriefingBody(context.Background(), ks, fetchAgentID)
			if err != nil || body == "" {
				return ""
			}
			return body
		}
	}

	var taskSummaryFetcher func() *agent.TaskSummary
	if p.cfg.PGStore != nil && p.cfg.PGStore.Tasks != nil {
		ts := p.cfg.PGStore.Tasks
		fetchAgentID := cfg.ID
		taskSummaryFetcher = func() *agent.TaskSummary {
			intakes, _ := ts.List(context.Background(), fetchAgentID, []string{"intake"})
			todos, _ := ts.List(context.Background(), fetchAgentID, []string{"todo"})
			wips, _ := ts.List(context.Background(), fetchAgentID, []string{"wip"})
			finished, _ := ts.List(context.Background(), fetchAgentID, []string{"finished"})
			cancelled, _ := ts.List(context.Background(), fetchAgentID, []string{"cancelled"})

			now := time.Now()
			startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

			toBriefs := func(tasks []*store.Task) []agent.TaskBrief {
				briefs := make([]agent.TaskBrief, 0, len(tasks))
				for _, t := range tasks {
					briefs = append(briefs, agent.TaskBrief{
						ID:          t.ID,
						Title:       t.Title,
						Description: t.Description,
						Template:    t.Template,
						Priority:    t.Priority,
						Attempts:    t.Attempts,
						Created:     t.CreatedAt,
						Updated:     t.UpdatedAt,
					})
				}
				return briefs
			}

			finishedToday := 0
			for _, t := range finished {
				if t.UpdatedAt.After(startOfDay) {
					finishedToday++
				}
			}

			done := toBriefs(finished)
			done = append(done, toBriefs(cancelled)...)
			const maxDoneTasks = 20
			if len(done) > maxDoneTasks {
				done = done[len(done)-maxDoneTasks:]
			}

			return &agent.TaskSummary{
				Intake:        toBriefs(intakes),
				Todo:          toBriefs(todos),
				Wip:           toBriefs(wips),
				Done:          done,
				FinishedToday: finishedToday,
			}
		}
	}

	wctx := p.worldContext()
	var whisperProvider llm.Provider
	if wctx.GhostWhisperMD != "" {
		whisperProvider = provider
	}

	dialogIx, dialogWriter, dialogLoader, dialogBinder := p.buildDialogWiring(cfg)
	if dialogBinder == nil {
		cfgInfo, _ := os.Stat(cfg.ConfigDir)
		slog.Warn("dialog wiring skipped (dialog_context off or empty config.md)",
			"agent_id", cfg.ID,
			"archetype", cfg.Archetype,
			"config_dir", cfg.ConfigDir,
			"config_dir_exists", cfgInfo != nil && cfgInfo.IsDir(),
			"dialog_context", cfg.DialogContext,
			"config_md_bytes", len(mdFiles.Config),
		)
	}

	a := agent.New(cfg, agent.Deps{
		ConfigLoader:        configLoader,
		LLMProvider:         provider,
		LLMRegistry:         p.llmRegistry,
		GlobalModelOverride: func() *agent.ModelOverride { return p.globalModelOverride.Load() },
		ToolRegistry:        toolReg,
		Memory:              mem,
		DialogLoader:        dialogLoader,
		TokenTracker:        p.tokenTracker,
		SkillCatalog:        p.skillCatalog,
		SkillState:          skillState,
		EventEmitter:        p.eventEmitter,
		World:               wctx,
		KnowledgeFetcher:    knowledgeFetcher,
		TaskSummaryFetcher:  taskSummaryFetcher,
		WhisperProvider:     whisperProvider,
		PromptDebugDir:      p.cfg.PromptDebugDir,
		ActionEnvSnapshot:   p.newActionEnvSnapshot(cfg),
	})

	agentCtx, agentCancel := context.WithCancel(p.ctx)

	ma := &managedAgent{
		agent:                   a,
		executor:                executor,
		wsExecutors:             wsExecutors,
		cancel:                  agentCancel,
		done:                    make(chan struct{}),
		toolAccess:              toolAccess,
		devtoolsRemote:          devRX,
		baseDevtoolsEnv:         maps.Clone(baseDevtools),
		persistentDevtoolsEnv:   make(map[string]string),
		runtimePatchDevtoolsEnv: make(map[string]string),
		dialogIndex:             dialogIx,
		dialogBinder:            dialogBinder,
		dialogWriter:            dialogWriter,
	}
	p.mu.Lock()
	if ma2, exists := p.agents[cfg.ID]; exists {
		p.mu.Unlock()
		abortUnregisteredCreateAgent(ma)
		return ma2.agent, nil
	}
	p.agents[cfg.ID] = ma
	p.mu.Unlock()

	observer := a.Observe()
	go func() {
		defer a.Unobserve(observer)
		for env := range observer {
			p.publishAgentOutput(env)
		}
	}()

	if err := p.applyStoredSecretsToManagedAgent(ma, cfg.ID); err != nil {
		slog.Warn("agent stored secrets load failed", "agent_id", cfg.ID, "error", err)
	}
	ma.rebuildDevtoolsEnv()

	if pgExisting != nil {
		p.applyStoredLLMOverrideFromDB(ctx, ma, pgExisting)
	}

	// rebuildTools recreates the agent tool registry in place. Used by config
	// hot-reload, metadata upserts (vault_tenant_id), and secrets merges
	// (GHOST_VAULT_KEY).
	rebuildTools := func(md *config.MDFiles) {
		newReg := p.newAgentToolRegistry()
		p.populateAgentToolRegistry(newReg, md, executor, cfg, skillState, wsClient, devtoolsRunner)
		a.SetToolRegistry(newReg)
	}
	configLoader.OnChange(func(md *config.MDFiles) {
		rebuildTools(md)
		if err := p.refreshAgentModelFromMD(a, md); err != nil {
			slog.Error("model defaults reload failed", "agent_id", cfg.ID, "error", err)
		}
		p.EnsureDialogWiring(cfg.ID)
		slog.Info("tools hot-reloaded from config", "agent_id", cfg.ID)
	})
	ma.rebuildTools = func() {
		rebuildTools(configLoader.Get())
	}

	go func() {
		defer close(ma.done)
		done := agentCtx.Done()
		go func() { _ = configLoader.Watch(done) }()

		var opts []agent.RunOption
		if cfg.InitialStatus == types.AgentStatusIdle {
			opts = append(opts, agent.WithInitialStatus(types.AgentStatusIdle))
		}
		if err := a.Run(agentCtx, opts...); err != nil {
			slog.Error("agent exited with error", "agent_id", cfg.ID, "error", err)
		}
	}()

	slog.Info("agent created",
		"agent_id", cfg.ID,
		"archetype", cfg.Archetype,
		"provider", cfg.LLMProvider,
		"model", cfg.LLMModel,
		"privileged", cfg.Privileged,
		"memory_mb", cfg.Sandbox.MemoryMB,
		"cpu_pct", cfg.Sandbox.CPUQuotaPercent,
		"max_pids", cfg.Sandbox.MaxPIDs,
	)
	return a, nil
}

// worldContext returns the world-level markdown to inject into agent prompts.
func (p *Plane) worldContext() agent.WorldContext {
	if p.worldConfig == nil {
		return agent.WorldContext{}
	}
	return agent.WorldContext{
		WorldMD:               p.worldConfig.WorldMD,
		LawsMD:                p.worldConfig.LawsMD,
		GhostWhisperMD:        p.worldConfig.GhostWhisperMD,
		MemoryConsolidationMD: p.worldConfig.MemoryConsolidationMD,
		ToolsMD:               p.worldConfig.ToolsMD,
	}
}

// dirExists reports whether path is an existing directory.
func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (p *Plane) resolveArchetypeDir(archetype string) string {
	direct := filepath.Join(p.cfg.AgentsDir, archetype)
	if dirExists(direct) {
		return direct
	}
	if p.cfg.WorldsDir != "" && p.cfg.World != "" {
		candidate := filepath.Join(p.cfg.WorldsDir, p.cfg.World, "archetype", archetype)
		if dirExists(candidate) {
			return candidate
		}
	}
	// World YAML `world:` is the folder name (world5-Ghostline). A mismatch
	// with world_id (world5) or a swapped world-config file used to resolve
	// to a missing dir, empty config.md, and POST /dialogs → 404.
	if p.cfg.WorldsDir != "" && archetype != "" {
		matches, _ := filepath.Glob(filepath.Join(p.cfg.WorldsDir, "*", "archetype", archetype))
		chosen := pickArchetypeMatch(matches, p.cfg.WorldID)
		if chosen != "" {
			slog.Warn("archetype dir resolved via worlds glob; cfg.World folder did not contain it",
				"archetype", archetype, "world", p.cfg.World, "world_id", p.cfg.WorldID, "config_dir", chosen)
			return chosen
		}
	}
	return direct
}

func pickArchetypeMatch(matches []string, worldID string) string {
	var dirs []string
	for _, m := range matches {
		if dirExists(m) {
			dirs = append(dirs, m)
		}
	}
	if len(dirs) == 1 {
		return dirs[0]
	}
	if worldID == "" || len(dirs) == 0 {
		return ""
	}
	for _, m := range dirs {
		worldFolder := filepath.Base(filepath.Dir(filepath.Dir(m)))
		if strings.HasPrefix(worldFolder, worldID) {
			return m
		}
	}
	return ""
}

// applyDefaultSandboxLimits sets sandbox resource limits for agents that
// don't already have explicit limits. Privileged agents get elevated defaults.
func applyDefaultSandboxLimits(cfg *types.AgentConfig) {
	if cfg.Sandbox.MemoryMB == 0 {
		if cfg.Privileged {
			cfg.Sandbox.MemoryMB = 512
		} else {
			cfg.Sandbox.MemoryMB = 256
		}
	}
	if cfg.Sandbox.CPUQuotaPercent == 0 {
		if cfg.Privileged {
			cfg.Sandbox.CPUQuotaPercent = 100
		} else {
			cfg.Sandbox.CPUQuotaPercent = 50
		}
	}
	if cfg.Sandbox.MaxPIDs == 0 {
		if cfg.Privileged {
			cfg.Sandbox.MaxPIDs = 128
		} else {
			cfg.Sandbox.MaxPIDs = 64
		}
	}
	if len(cfg.Sandbox.DenyCommands) == 0 {
		cfg.Sandbox.DenyCommands = sandbox.DefaultDenyCommands
	}
}

// applyAgentMD extracts structured fields from config.md and applies them
// to the AgentConfig as defaults (caller-provided values take precedence).
// model and whisper_model tiers are resolved to concrete ids for the provider.
func (p *Plane) applyAgentMD(md *config.MDFiles, cfg *types.AgentConfig) error {
	parsed := config.ParseAgentMD(md.Config)

	if cfg.LLMProvider == "" {
		cfg.LLMProvider = parsed.Provider
	}
	if cfg.LLMProvider == "" {
		cfg.LLMProvider = "gemini"
	}
	if cfg.LLMModel == "" && parsed.Model != "" {
		resolved, err := p.resolveModelTier(cfg.LLMProvider, parsed.Model)
		if err != nil {
			return err
		}
		cfg.LLMModel = resolved
	}
	if cfg.WhisperModel == "" && parsed.WhisperModel != "" {
		resolved, err := p.resolveModelTier(cfg.LLMProvider, parsed.WhisperModel)
		if err != nil {
			return err
		}
		cfg.WhisperModel = resolved
	}
	if cfg.WhisperContext == "" && parsed.WhisperContext != "" {
		cfg.WhisperContext = parsed.WhisperContext
	}
	if parsed.WhisperFingerprintSkipDisabled {
		cfg.WhisperFingerprintSkipDisabled = true
	}
	if cfg.WhisperMinIntervalSec == 0 && parsed.WhisperMinIntervalSec > 0 {
		cfg.WhisperMinIntervalSec = parsed.WhisperMinIntervalSec
	}
	if cfg.MaxTokens == 0 && parsed.MaxTokens > 0 {
		cfg.MaxTokens = parsed.MaxTokens
	}
	if cfg.MaxIterations == 0 && parsed.MaxIterations > 0 {
		cfg.MaxIterations = parsed.MaxIterations
	}
	if cfg.MaxActionPoints == 0 && parsed.MaxActionPoints > 0 {
		cfg.MaxActionPoints = parsed.MaxActionPoints
	}
	if cfg.Temperature == 0 && parsed.Temperature > 0 {
		cfg.Temperature = parsed.Temperature
	}
	if cfg.HeartbeatSec == 0 && parsed.Tick > 0 {
		cfg.HeartbeatSec = int(parsed.Tick.Seconds())
	}
	if cfg.TickMessage == "" && parsed.TickMessage != "" {
		cfg.TickMessage = parsed.TickMessage
	}
	if parsed.Privileged {
		cfg.Privileged = true
	}
	if parsed.Vision != nil && !*parsed.Vision {
		cfg.VisionDisabled = true
	}
	if cfg.Sandbox.MemoryMB == 0 && parsed.MemoryMB > 0 {
		cfg.Sandbox.MemoryMB = parsed.MemoryMB
	}
	if cfg.Sandbox.CPUQuotaPercent == 0 && parsed.CPUPercent > 0 {
		cfg.Sandbox.CPUQuotaPercent = parsed.CPUPercent
	}
	if cfg.Sandbox.MaxPIDs == 0 && parsed.MaxPIDs > 0 {
		cfg.Sandbox.MaxPIDs = parsed.MaxPIDs
	}
	if cfg.ConsolidationIntervalSec == 0 && parsed.ConsolidationInterval > 0 {
		cfg.ConsolidationIntervalSec = int(parsed.ConsolidationInterval.Seconds())
	}
	if parsed.DialogContext {
		cfg.DialogContext = true
	} else {
		cfg.DialogContext = false
	}
	if parsed.GlobalMemoryContext != nil {
		cfg.GlobalMemoryContext = *parsed.GlobalMemoryContext
	} else {
		cfg.GlobalMemoryContext = true
	}
	return nil
}

// resolveModelTier maps default_lite, default_standard, and default_high
// through architect/model-defaults.yaml. Any other value is a pin.
func (p *Plane) resolveModelTier(provider, model string) (string, error) {
	if !config.IsModelTier(model) {
		return model, nil
	}
	defaults, err := p.loadModelDefaults()
	if err != nil {
		return "", err
	}
	return defaults.Resolve(provider, model)
}

// loadModelDefaults re-reads architect/model-defaults.yaml next to the bases dir.
// A missing file yields an empty map; tier names then fail in Resolve.
func (p *Plane) loadModelDefaults() (config.ModelDefaults, error) {
	path := p.modelDefaultsPath()
	if path == "" {
		return nil, nil
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat model defaults: %w", err)
	}
	return config.LoadModelDefaults(path)
}

func (p *Plane) modelDefaultsPath() string {
	if p.cfg.BasesDir == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(p.cfg.BasesDir), "model-defaults.yaml")
}

// refreshAgentModelFromMD re-resolves model tiers onto a running agent.
// A saved per-agent override is left in place; the base config follows the map.
func (p *Plane) refreshAgentModelFromMD(a *agent.Agent, md *config.MDFiles) error {
	provider := a.BaseModelConfig().Provider
	scratch := types.AgentConfig{LLMProvider: provider}
	if err := p.applyAgentMD(md, &scratch); err != nil {
		return err
	}
	if scratch.LLMModel == "" {
		return nil
	}
	a.ApplyConfigModel(scratch.LLMProvider, scratch.LLMModel, scratch.WhisperModel)
	return nil
}

// provisionOwnedKnowledge reads the soul.md frontmatter for a knowledge_owned
// param and ensures each declared knowledge entry exists in the store with
// owner_id and team_id set. Owner gets implicit write+read via owner_id, and
// team gets implicit read via team_id on the knowledge row. Explicit ACL grants
// are only added for team-write when configured. Idempotency is checked by
// matching owner_id + title against the agent's existing entries.
func (p *Plane) provisionOwnedKnowledge(ctx context.Context, cfg types.AgentConfig) {
	raw, err := os.ReadFile(filepath.Join(cfg.ConfigDir, "soul.md"))
	if err != nil {
		return
	}
	fm, _ := config.ParseFrontMatter(string(raw))
	owned := fm.Params["knowledge_owned"]
	if owned == "" {
		return
	}

	ks := p.cfg.PGStore.Knowledge

	// Resolve the agent's team_id from the agents table.
	var agentTeamID string
	if p.cfg.PGStore.Agents != nil {
		if rec, getErr := p.cfg.PGStore.Agents.Get(ctx, cfg.ID); getErr == nil && rec != nil {
			agentTeamID = rec.TeamID
		}
	}

	existing, _ := ks.ForAgent(ctx, cfg.ID)
	ownedByMe := make(map[string]string) // title (lowercase) -> knowledge ID
	for _, k := range existing {
		if k.OwnerID == cfg.ID {
			ownedByMe[strings.ToLower(k.Title)] = k.ID
		}
	}

	for _, entry := range strings.Split(owned, ",") {
		slug := strings.TrimSpace(entry)
		if slug == "" {
			continue
		}

		title := strings.ReplaceAll(slug, "-", " ")
		title = strings.ToUpper(title[:1]) + title[1:]

		if knowledgeID, found := ownedByMe[strings.ToLower(title)]; found {
			// Already provisioned. Only add explicit team-write grant if configured.
			if init, ok := cfg.InitialKnowledge[slug]; ok && init.TeamID != "" {
				if err := ks.GrantAccess(ctx, knowledgeID, "", init.TeamID, "write"); err != nil {
					slog.Warn("knowledge auto-provision: team write grant failed", "id", knowledgeID, "team_id", init.TeamID, "error", err)
				}
			}
			continue
		}

		content := ""
		if init, ok := cfg.InitialKnowledge[slug]; ok && init.Content != "" {
			content = init.Content
		}
		displayTitle := title
		if init, ok := cfg.InitialKnowledge[slug]; ok && init.Title != "" {
			displayTitle = init.Title
		}

		// Resolve team_id: prefer InitialKnowledge[slug].TeamID, fall back to agent's team_id.
		teamID := agentTeamID
		if init, ok := cfg.InitialKnowledge[slug]; ok && init.TeamID != "" {
			teamID = init.TeamID
		}

		knowledgeID := types.NewEventID()
		k := &store.Knowledge{
			ID:        knowledgeID,
			OwnerID:   cfg.ID,
			TeamID:    teamID,
			CreatedBy: cfg.ID,
			Title:     displayTitle,
			Content:   content,
		}
		if createErr := ks.Create(ctx, k); createErr != nil {
			slog.Debug("knowledge auto-provision: create skipped", "id", knowledgeID, "agent_id", cfg.ID, "error", createErr)
			continue
		}
		slog.Info("knowledge auto-provisioned", "id", knowledgeID, "title", displayTitle, "agent_id", cfg.ID, "team_id", teamID)

		// Only add explicit team-write grant if InitialKnowledge requests it.
		// Team-read is implicit via knowledge.team_id; owner-write is implicit via owner_id.
		if init, ok := cfg.InitialKnowledge[slug]; ok && init.TeamID != "" {
			if err := ks.GrantAccess(ctx, knowledgeID, "", init.TeamID, "write"); err != nil {
				slog.Warn("knowledge auto-provision: team write grant failed", "id", knowledgeID, "team_id", init.TeamID, "error", err)
			}
		}
	}
}

// toolboxAllowed returns whether a toolbox with the given manifest name may
// be loaded. When the world config has no toolboxes section (nil map), all
// toolboxes are allowed for backward compatibility.
func (p *Plane) toolboxAllowed(name string) bool {
	if len(p.cfg.Toolboxes) == 0 {
		return true
	}
	tb, ok := p.cfg.Toolboxes[name]
	return ok && tb.Enabled
}

// PromptDebugDir is the prompt debug root (LLM under llm/, cursor-cli under cursor-cli/); may be empty if disabled.
func (p *Plane) PromptDebugDir() string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(p.cfg.PromptDebugDir)
}

// DataDir is the Ghost internal data root. Per-agent state lives under {DataDir}/agents/{id}/ (including action-env bundles).
func (p *Plane) DataDir() string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(p.cfg.DataDir)
}

// probeDevtools attempts to connect to the devtools sidecar, retrying a few
// times to tolerate startup races (e.g. sidecar still mounting gcsfuse).
// When RequireRemoteDevtools is set and all attempts fail, it returns nil
// clients so that registerBuiltinTools can register error-returning stubs.
func (p *Plane) probeDevtools(agentID, workspaceDir string) (*toolbox.RemoteWorkspaceClient, sandbox.Runner) {
	candidates := []string{
		fmt.Sprintf("http://localhost:%d", 9090),
		"http://toolbox-devtools:9090",
	}

	maxAttempts := 1
	if p.cfg.RequireRemoteDevtools {
		maxAttempts = 3
	}

	for attempt := range maxAttempts {
		for _, url := range candidates {
			c := toolbox.NewRemoteWorkspaceClient(url)
			if c.Healthy() {
				remote := toolbox.NewRemoteExecutor(url, 30, 65536)
				remote.SetWorkdir(workspaceDir)
				remote.SetArtifactDir(workspaceDir)
				remote.SetEnv(map[string]string{
					"AGENT_ID":        devtoolsRemoteAgentID(p.cfg.WorldID, agentID),
					"AGENT_WORKSPACE": workspaceDir,
				})
				slog.Info("devtools connected", "url", url, "agent_id", agentID)
				return c, remote
			}
		}
		if attempt < maxAttempts-1 {
			slog.Warn("devtools not reachable, retrying", "attempt", attempt+1, "agent_id", agentID)
			time.Sleep(2 * time.Second)
		}
	}

	if p.cfg.RequireRemoteDevtools {
		slog.Error("devtools sidecar unreachable after retries; cli/workspace tools will be unavailable",
			"agent_id", agentID, "candidates", candidates)
	} else {
		slog.Warn("devtools not reachable, falling back to local mode", "agent_id", agentID)
	}
	return nil, nil
}

// devtoolsRemoteAgentID is the identity toolbox-server uses for sandbox + /workspace/*
// when WorldID is set: <world_id>/<agent_id> under the volume root; otherwise bare agent_id.
func devtoolsRemoteAgentID(worldID, agentID string) string {
	w := strings.TrimSpace(worldID)
	if w == "" {
		return agentID
	}
	return filepath.Join(w, agentID)
}

// registerBuiltinTools registers skill list/acquire/drop and tools from
// tm (AllTools). Used by buildToolRegistry and by hot-reload so toolbox
// and skill toolbox loading are not duplicated on reload.
// registerBuiltinTools registers each builtin named by tm.
//
// toolAccess may be nil (agents that do not opt into ## Tool Access); it is used
// only to refuse registration of tools that must never resolve as public.
func (p *Plane) registerBuiltinTools(reg *tools.Registry, tm config.ToolsMD, executor *sandbox.Executor, cfg types.AgentConfig, agentID string, skillState skills.StateProvider, wsClient *toolbox.RemoteWorkspaceClient, devtoolsRunner sandbox.Runner, toolAccess *config.ToolAccess, allowedSkills map[string]bool) {
	skCtx := &tools.SkillContext{
		Catalog:       p.skillCatalog,
		State:         skillState,
		AllowedSkills: allowedSkills,
		SetUserSkills: func(names []string) error {
			_, err := p.PatchAgentSkills(context.Background(), agentID, PatchAgentSkillsRequest{UserSkills: names})
			return err
		},
		LoadSkillToolbox: func(skillName, source string, filter []string) ([]string, error) {
			tbName, err := toolbox.PeekName(source)
			if err != nil {
				return nil, err
			}
			if !p.toolboxAllowed(tbName) {
				slog.Warn("toolbox disabled by world config, skipping skill toolbox",
					"toolbox", tbName, "skill", skillName, "agent_id", agentID)
				return nil, nil
			}
			result, err := toolbox.Load(source, filter, devtoolsRemoteAgentID(p.cfg.WorldID, agentID), p.cfg.PromptDebugDir)
			if err != nil {
				return nil, err
			}
			var names []string
			for _, wt := range result.Tools {
				reg.Register(wt)
				names = append(names, wt.Name())
			}
			p.mu.Lock()
			if ma, ok := p.agents[agentID]; ok {
				if ma.skillTools == nil {
					ma.skillTools = make(map[string]*skillToolSet)
				}
				ma.skillTools[skillName] = &skillToolSet{
					toolNames: names,
					executor:  result.Executor,
				}
			}
			p.mu.Unlock()
			slog.Info("skill toolbox loaded dynamically", "skill", skillName, "agent_id", agentID, "tools", names)
			return names, nil
		},
		UnloadSkillToolbox: func(skillName string) {
			p.mu.Lock()
			ma, ok := p.agents[agentID]
			if !ok {
				p.mu.Unlock()
				return
			}
			st, exists := ma.skillTools[skillName]
			if !exists {
				p.mu.Unlock()
				return
			}
			delete(ma.skillTools, skillName)
			p.mu.Unlock()

			for _, name := range st.toolNames {
				reg.Unregister(name)
			}
			st.executor.Shutdown()
			slog.Info("skill toolbox unloaded", "skill", skillName, "agent_id", agentID)
		},
	}
	reg.Register(tools.NewSyscallSkillListTool(skCtx))
	reg.Register(tools.NewSyscallSkillAcquireTool(skCtx))
	reg.Register(tools.NewSyscallSkillActivateTool(skCtx))
	reg.Register(tools.NewSyscallSkillDropTool(skCtx))
	reg.Register(tools.NewSyscallSkillConfigureTool(skCtx))

	// Resolve which runner cli/browser should use: remote devtools preferred.
	// When RequireRemoteDevtools is set and devtools is unreachable, register
	// error-returning stubs instead of falling back to broken local mode.
	requireRemote := p.cfg.RequireRemoteDevtools && devtoolsRunner == nil
	const devtoolsUnavailableMsg = "devtools sidecar unreachable — tool.cli, tool.python, tool.fetch, tool.browser, workspace.read, and workspace.write are unavailable. Check that the toolbox-devtools container is healthy."

	var cliRunner sandbox.Runner = executor
	if devtoolsRunner != nil {
		cliRunner = devtoolsRunner
	}

	cliPolicy := sandbox.NewCLIPolicyEngine(p.cfg.CLIPolicy)

	registerCLI := func() {
		if requireRemote {
			reg.Register(tools.NewUnavailableTool("tool.cli", "Execute a shell command", devtoolsUnavailableMsg, tools.NewCLITool(nil, tm.Config.CLI).Spec()))
		} else {
			ct := tools.NewCLITool(cliRunner, tm.Config.CLI)
			ct.SetPolicy(cliPolicy)
			reg.Register(ct)
		}
	}
	registerBrowser := func() {
		if requireRemote {
			reg.Register(tools.NewUnavailableTool("tool.browser", "Run browser automation", devtoolsUnavailableMsg, tools.NewBrowserTool(nil, tm.Config.Browser).Spec()))
		} else {
			reg.Register(tools.NewBrowserTool(cliRunner, tm.Config.Browser))
		}
	}
	// Per-agent HTTP connection bindings (server-injected credentials). Built
	// once; shared by tool.fetch (connection param), syscall.http.discover, and
	// syscall.mail.* (role:"mail").
	connCtx := p.buildConnectionContext(agentID)
	registerFetch := func() {
		if requireRemote {
			reg.Register(tools.NewUnavailableTool("tool.fetch", "Make an HTTP request", devtoolsUnavailableMsg, tools.NewFetchTool(nil).Spec()))
		} else {
			reg.Register(tools.NewFetchToolWithConnections(cliRunner, connCtx))
		}
	}
	registerPython := func() {
		if requireRemote {
			reg.Register(tools.NewUnavailableTool("tool.python", "Execute Python 3 code", devtoolsUnavailableMsg, tools.NewPythonTool(nil, tm.Config.CLI).Spec()))
		} else {
			reg.Register(tools.NewPythonTool(cliRunner, tm.Config.CLI))
		}
	}
	registerWSRead := func() {
		if wsClient != nil {
			reg.Register(tools.NewRemoteReadFileTool(wsClient, devtoolsRemoteAgentID(p.cfg.WorldID, agentID)))
		} else if requireRemote {
			reg.Register(tools.NewUnavailableTool("workspace.read", "Read a file from the agent's workspace", devtoolsUnavailableMsg, tools.NewReadFileTool("", nil).Spec()))
		} else {
			reg.Register(tools.NewReadFileTool(cfg.WorkspaceDir, p.cfg.SharedDirs))
		}
	}
	registerWSWrite := func() {
		if wsClient != nil {
			reg.Register(tools.NewRemoteWriteFileTool(wsClient, devtoolsRemoteAgentID(p.cfg.WorldID, agentID)))
		} else if requireRemote {
			reg.Register(tools.NewUnavailableTool("workspace.write", "Write a file to the agent's workspace", devtoolsUnavailableMsg, tools.NewWriteFileTool("", nil).Spec()))
		} else {
			reg.Register(tools.NewWriteFileTool(cfg.WorkspaceDir, p.cfg.SharedDirs))
		}
	}

	allTools := tm.AllTools()
	// Upgrade existing password-book group grants without requiring a prompt
	// release. Individual legacy overrides do not grant new broker authority.
	if toolAccess != nil && toolAccess.CanAccess("syscall.password.seal") {
		for _, name := range allTools {
			if strings.HasPrefix(name, "syscall.password.") {
				allTools = append(allTools, "syscall.password.seal", "syscall.password.capture")
				break
			}
		}
	}
	if toolAccess != nil && toolAccess.CanAccess("syscall.password.request") {
		for _, name := range allTools {
			if strings.HasPrefix(name, "syscall.password.") {
				allTools = append(allTools, "syscall.password.request", "syscall.password.request_status")
				break
			}
		}
	}
	if len(allTools) == 0 && len(tm.Toolbox) == 0 {
		registerCLI()
		registerBrowser()
		return
	}

	sysCtx := p.buildSystemContext()
	for _, name := range allTools {
		switch name {
		case "tool.cli":
			registerCLI()
		case "tool.browser":
			registerBrowser()
		case "tool.browser_live":
			reg.Register(tools.NewBrowserLiveTool(agentID))
		case "tool.fetch":
			registerFetch()
		case "tool.python":
			registerPython()
		case "tool.google_search":
			reg.Register(tools.NewGoogleSearchTool())
		// Web research. Direct-Go HTTP, so unlike tool.fetch these need no sandbox and
		// stay usable in worlds (world5-Ghostline) that grant no devtools surface.
		case "tool.web_search":
			reg.Register(tools.NewWebSearchTool())
		case "tool.web_read":
			reg.Register(tools.NewWebReadTool())
		case "workspace.read":
			registerWSRead()
		case "workspace.write":
			registerWSWrite()
		case "channel":
			if wsClient != nil {
				tools.RegisterChannelToolsWithWorkspace(reg, wsClient, devtoolsRemoteAgentID(p.cfg.WorldID, agentID))
			} else {
				tools.RegisterChannelTools(reg)
			}
		case "syscall.ask":
			reg.Register(tools.NewAskAgentTool(sysCtx))
		case "syscall.state.read":
			if p.worldState != nil {
				reg.Register(tools.NewWorldStateReadTool(p.worldState))
			}
		case "syscall.state.write":
			if p.worldState != nil {
				reg.Register(tools.NewWorldStateWriteTool(p.worldState))
			}
		case "syscall.state.claim":
			if p.worldState != nil {
				reg.Register(tools.NewWorldStateClaimTool(p.worldState))
			}
		case "syscall.broadcast":
			reg.Register(tools.NewBroadcastTool(cfg.ID, sysCtx))
		case "schedule.at":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Schedules != nil {
				scCtx := &tools.ScheduleContext{Store: p.cfg.PGStore.Schedules, AgentID: agentID, Emitter: p.eventEmitter}
				reg.Register(tools.NewScheduleAtTool(scCtx))
			}
		case "schedule.cron":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Schedules != nil {
				scCtx := &tools.ScheduleContext{Store: p.cfg.PGStore.Schedules, AgentID: agentID, Emitter: p.eventEmitter}
				reg.Register(tools.NewScheduleCronTool(scCtx))
			}
		case "schedule.list":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Schedules != nil {
				scCtx := &tools.ScheduleContext{Store: p.cfg.PGStore.Schedules, AgentID: agentID, Emitter: p.eventEmitter}
				reg.Register(tools.NewScheduleListTool(scCtx))
			}
		case "schedule.cancel":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Schedules != nil {
				scCtx := &tools.ScheduleContext{Store: p.cfg.PGStore.Schedules, AgentID: agentID, Emitter: p.eventEmitter}
				reg.Register(tools.NewScheduleCancelTool(scCtx))
			}
		case "syscall.reminder.set", "syscall.reminder.list",
			"syscall.reminder.cancel", "syscall.reminder.report":
			// Reminders need both stores: schedules to arm them, reports to
			// keep what the fired turn wrote. Without PG there is nowhere to
			// survive a restart, which is the whole point of a reminder.
			if p.cfg.PGStore == nil || p.cfg.PGStore.Schedules == nil || p.cfg.PGStore.ReminderReports == nil {
				slog.Warn("reminder tool requested but PostgreSQL is not configured", "tool", name, "agent_id", cfg.ID)
				break
			}
			rc := &tools.ReminderContext{
				Schedules: p.cfg.PGStore.Schedules,
				Reports:   p.cfg.PGStore.ReminderReports,
				AgentID:   agentID,
				Emitter:   p.eventEmitter,
				Fires:     p.reminderFires,
				DefaultTZ: p.cfg.ReminderTZ,
			}
			switch name {
			case "syscall.reminder.set":
				reg.Register(tools.NewSyscallReminderSetTool(rc))
			case "syscall.reminder.list":
				reg.Register(tools.NewSyscallReminderListTool(rc))
			case "syscall.reminder.cancel":
				reg.Register(tools.NewSyscallReminderCancelTool(rc))
			case "syscall.reminder.report":
				reg.Register(tools.NewSyscallReminderReportTool(rc))
			}
		case "util.watch":
			reg.Register(tools.NewWatchFileTool())
		case "syscall.reflect":
			reg.Register(tools.NewSyscallReflectTool(sysCtx))
		case "syscall.agent.list":
			reg.Register(tools.NewSyscallAgentListTool(sysCtx))
		case "syscall.agent.stop":
			reg.Register(tools.NewSyscallAgentStopTool(sysCtx))
		case "syscall.agent.start":
			reg.Register(tools.NewSyscallAgentStartTool(sysCtx))
		case "syscall.agent.create":
			reg.Register(tools.NewSyscallAgentCreateTool(sysCtx))
		case "syscall.agent.inspect":
			reg.Register(tools.NewSyscallAgentInspectTool(sysCtx))
		case "syscall.resource.usage":
			reg.Register(tools.NewSyscallResourceUsageTool())
		case "syscall.task.create":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Tasks != nil {
				tcCtx := &tools.TaskContext{Store: p.cfg.PGStore.Tasks, Catalog: p.taskCatalog, AgentID: agentID, Emitter: p.eventEmitter}
				reg.Register(tools.NewSyscallTaskCreateTool(tcCtx))
			}
		case "syscall.task.createself":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Tasks != nil {
				tcCtx := &tools.TaskContext{Store: p.cfg.PGStore.Tasks, Catalog: p.taskCatalog, AgentID: agentID, Emitter: p.eventEmitter}
				reg.Register(tools.NewSyscallTaskCreateSelfTool(tcCtx))
			}
		case "syscall.task.list":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Tasks != nil {
				tcCtx := &tools.TaskContext{Store: p.cfg.PGStore.Tasks, Catalog: p.taskCatalog, AgentID: agentID}
				reg.Register(tools.NewSyscallTaskListTool(tcCtx))
			}
		case "syscall.task.brief":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Tasks != nil {
				tcCtx := &tools.TaskContext{Store: p.cfg.PGStore.Tasks, Catalog: p.taskCatalog, AgentID: agentID}
				reg.Register(tools.NewSyscallTaskBriefTool(tcCtx))
			}
		case "syscall.task.get":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Tasks != nil {
				tcCtx := &tools.TaskContext{Store: p.cfg.PGStore.Tasks, Catalog: p.taskCatalog, AgentID: agentID}
				reg.Register(tools.NewSyscallTaskGetTool(tcCtx))
			}
		case "syscall.task.getself":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Tasks != nil {
				tcCtx := &tools.TaskContext{Store: p.cfg.PGStore.Tasks, Catalog: p.taskCatalog, AgentID: agentID}
				reg.Register(tools.NewSyscallTaskGetSelfTool(tcCtx))
			}
		case "syscall.task.update":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Tasks != nil {
				tcCtx := &tools.TaskContext{Store: p.cfg.PGStore.Tasks, Catalog: p.taskCatalog, AgentID: agentID}
				reg.Register(tools.NewSyscallTaskUpdateTool(tcCtx))
			}
		case "syscall.task.updateself":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Tasks != nil {
				tcCtx := &tools.TaskContext{Store: p.cfg.PGStore.Tasks, Catalog: p.taskCatalog, AgentID: agentID}
				reg.Register(tools.NewSyscallTaskUpdateSelfTool(tcCtx))
			}
		case "syscall.task.intake":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Tasks != nil {
				tcCtx := &tools.TaskContext{Store: p.cfg.PGStore.Tasks, Catalog: p.taskCatalog, AgentID: agentID}
				reg.Register(tools.NewSyscallTaskIntakeTool(tcCtx))
			}
		case "syscall.knowledge.list", "syscall.knowledge.read", "syscall.knowledge.write", "syscall.knowledge.delete", "syscall.knowledge.create", "syscall.knowledge.grant":
			if p.cfg.PGStore != nil && p.cfg.PGStore.Knowledge != nil {
				var agentTeamID string
				if p.cfg.PGStore.Agents != nil {
					if rec, err := p.cfg.PGStore.Agents.Get(context.Background(), agentID); err == nil && rec != nil {
						agentTeamID = rec.TeamID
					}
				}
				kcCtx := &tools.KnowledgeContext{Store: p.cfg.PGStore.Knowledge, AgentID: agentID, AgentTeamID: agentTeamID}
				switch name {
				case "syscall.knowledge.list":
					reg.Register(tools.NewSyscallKnowledgeListTool(kcCtx))
				case "syscall.knowledge.read":
					reg.Register(tools.NewSyscallKnowledgeReadTool(kcCtx))
				case "syscall.knowledge.write":
					reg.Register(tools.NewSyscallKnowledgeWriteTool(kcCtx))
				case "syscall.knowledge.delete":
					reg.Register(tools.NewSyscallKnowledgeDeleteTool(kcCtx))
				case "syscall.knowledge.create":
					reg.Register(tools.NewSyscallKnowledgeCreateTool(kcCtx))
				case "syscall.knowledge.grant":
					reg.Register(tools.NewSyscallKnowledgeGrantTool(kcCtx))
				}
			}
		case "syscall.vault.discover", "syscall.vault.search", "syscall.vault.read", "syscall.vault.write", "syscall.vault.list", "syscall.vault.delete", "syscall.vault.propose", "syscall.vault.read_draft":
			if vc := p.buildVaultContext(agentID); vc != nil {
				vc.EventEmitter = p.eventEmitter
				switch name {
				case "syscall.vault.discover":
					reg.Register(tools.NewSyscallVaultDiscoverTool(vc))
				case "syscall.vault.search":
					reg.Register(tools.NewSyscallVaultSearchTool(vc))
				case "syscall.vault.read":
					reg.Register(tools.NewSyscallVaultReadTool(vc))
				case "syscall.vault.write":
					reg.Register(tools.NewSyscallVaultWriteTool(vc))
				case "syscall.vault.list":
					reg.Register(tools.NewSyscallVaultListTool(vc))
				case "syscall.vault.delete":
					reg.Register(tools.NewSyscallVaultDeleteTool(vc))
				case "syscall.vault.propose":
					reg.Register(tools.NewSyscallVaultProposeTool(vc))
				case "syscall.vault.read_draft":
					reg.Register(tools.NewSyscallVaultReadDraftTool(vc))
				}
			} else {
				slog.Warn("vault tool requested but no vault binding configured", "tool", name, "agent_id", cfg.ID)
			}
		case "syscall.password.list", "syscall.password.get", "syscall.password.reveal",
			"syscall.password.put", "syscall.password.delete", "syscall.password.seal", "syscall.password.capture",
			"syscall.password.request", "syscall.password.request_status":
			// Fail closed. These tools read the user's stored credentials, so a
			// configuration that left them ungated must not silently grant every
			// agent access. config.AlwaysPrivilegedTools makes them privileged even
			// with an empty world config; this asserts that actually held.
			if toolAccess != nil && toolAccess.IsPublic(name) {
				slog.Error("refusing to register password book tool that resolved as public",
					"tool", name, "agent_id", cfg.ID,
					"hint", "grant the "+config.PasswordBookPrivilegeGroup+" privilege group in agent.md")
				break
			}
			svc := p.PasswordService(agentID)
			if svc == nil {
				slog.Warn("password tool requested but no vault binding configured", "tool", name, "agent_id", cfg.ID)
				break
			}
			pc := &tools.PasswordContext{Service: svc, Broker: p.passwordBroker}
			switch name {
			case "syscall.password.list":
				reg.Register(tools.NewSyscallPasswordListTool(pc))
			case "syscall.password.get":
				reg.Register(tools.NewSyscallPasswordGetTool(pc))
			case "syscall.password.reveal":
				reg.Register(tools.NewSyscallPasswordRevealTool(pc))
			case "syscall.password.put":
				reg.Register(tools.NewSyscallPasswordPutTool(pc))
			case "syscall.password.seal":
				reg.Register(tools.NewSyscallPasswordSealTool(pc))
			case "syscall.password.capture":
				reg.Register(tools.NewSyscallPasswordCaptureTool(pc))
			case "syscall.password.delete":
				reg.Register(tools.NewSyscallPasswordDeleteTool(pc))
			case "syscall.password.request":
				reg.Register(tools.NewSyscallPasswordRequestTool(pc))
			case "syscall.password.request_status":
				reg.Register(tools.NewSyscallPasswordStatusTool(pc))
			}
		case "syscall.canvas.push":
			// Stateless: the tool validates cards and the agent loop broadcasts
			// them to the client. No backend binding to check.
			reg.Register(tools.NewSyscallCanvasPushTool())
		case "syscall.canvas.set":
			// Stateless: validates markdown and the agent loop broadcasts a
			// canvas_doc envelope. No backend binding to check.
			reg.Register(tools.NewSyscallCanvasSetTool())
		case "syscall.http.discover":
			if connCtx != nil {
				reg.Register(tools.NewSyscallHTTPDiscoverTool(connCtx))
			} else {
				slog.Warn("http.discover requested but no connections configured", "tool", name, "agent_id", cfg.ID)
			}
		case "syscall.mail.list_inbox", "syscall.mail.get_email", "syscall.mail.get_thread",
			"syscall.mail.list_threads", "syscall.mail.reply", "syscall.mail.send",
			"syscall.mail.update_status", "syscall.mail.get_attachment":
			if connCtx == nil {
				slog.Warn("mail tool requested but no connections configured", "tool", name, "agent_id", cfg.ID)
				break
			}
			// The vault is optional here. Only the attachment paths need it, and
			// they report a typed error when it is missing rather than
			// disappearing from the registry — a mail-but-no-vault agent must
			// keep a working send and reply.
			mailVC := p.buildVaultContext(agentID)
			switch name {
			case "syscall.mail.list_inbox":
				reg.Register(tools.NewSyscallMailListInboxTool(connCtx))
			case "syscall.mail.get_email":
				reg.Register(tools.NewSyscallMailGetEmailTool(connCtx))
			case "syscall.mail.get_thread":
				reg.Register(tools.NewSyscallMailGetThreadTool(connCtx))
			case "syscall.mail.list_threads":
				reg.Register(tools.NewSyscallMailListThreadsTool(connCtx))
			case "syscall.mail.reply":
				reg.Register(tools.NewSyscallMailReplyTool(connCtx, mailVC))
			case "syscall.mail.send":
				reg.Register(tools.NewSyscallMailSendTool(connCtx, mailVC))
			case "syscall.mail.update_status":
				reg.Register(tools.NewSyscallMailUpdateStatusTool(connCtx))
			case "syscall.mail.get_attachment":
				reg.Register(tools.NewSyscallMailGetAttachmentTool(connCtx, mailVC))
			}
		case "syscall.dialog.list", "syscall.dialog.read", "syscall.dialog.consolidate_mark":
			dc := p.buildDialogToolContext(agentID)
			if dc == nil {
				slog.Warn("dialog tool requested but dialogs disabled for agent", "tool", name, "agent_id", cfg.ID)
				break
			}
			switch name {
			case "syscall.dialog.list":
				reg.Register(tools.NewSyscallDialogListTool(dc))
			case "syscall.dialog.read":
				reg.Register(tools.NewSyscallDialogReadTool(dc))
			case "syscall.dialog.consolidate_mark":
				reg.Register(tools.NewSyscallDialogConsolidateMarkTool(dc))
			}
		case "syscall.chat.create", "syscall.chat.send", "syscall.chat.invite", "syscall.chat.remove", "syscall.chat.list", "syscall.chat.history":
			ccCtx := p.buildChatContext(agentID)
			switch name {
			case "syscall.chat.create":
				reg.Register(tools.NewChatCreateTool(ccCtx))
			case "syscall.chat.send":
				reg.Register(tools.NewChatSendTool(ccCtx))
			case "syscall.chat.invite":
				reg.Register(tools.NewChatInviteTool(ccCtx))
			case "syscall.chat.remove":
				reg.Register(tools.NewChatRemoveTool(ccCtx))
			case "syscall.chat.list":
				reg.Register(tools.NewChatListTool(ccCtx))
			case "syscall.chat.history":
				reg.Register(tools.NewChatHistoryTool(ccCtx))
			}
		default:
			slog.Warn("unknown tool in tools.md, skipping", "tool", name, "agent_id", cfg.ID)
		}
	}
}

// allKnownBuiltinTools is the canonical set of tool names used for privilege
// checks and registration. World YAML and agent overrides refer to these names.
var allKnownBuiltinTools = []string{
	"tool.cli", "tool.browser", "tool.browser_live", "tool.fetch", "tool.python", "tool.google_search",
	"tool.web_search", "tool.web_read",
	"workspace.read", "workspace.write",
	"channel",
	"syscall.ask", "syscall.broadcast",
	"syscall.state.read", "syscall.state.write", "syscall.state.claim",
	"syscall.reflect",
	"syscall.agent.list", "syscall.agent.stop", "syscall.agent.start",
	"syscall.agent.create", "syscall.agent.inspect",
	"syscall.resource.usage",
	"syscall.task.create", "syscall.task.createself", "syscall.task.list", "syscall.task.get", "syscall.task.getself", "syscall.task.brief", "syscall.task.update", "syscall.task.updateself", "syscall.task.intake",
	"syscall.knowledge.list", "syscall.knowledge.read", "syscall.knowledge.write", "syscall.knowledge.delete", "syscall.knowledge.create", "syscall.knowledge.grant",
	"syscall.vault.discover", "syscall.vault.search", "syscall.vault.read", "syscall.vault.write", "syscall.vault.list", "syscall.vault.delete", "syscall.vault.propose", "syscall.vault.read_draft",
	"syscall.password.list", "syscall.password.get", "syscall.password.reveal", "syscall.password.put", "syscall.password.delete",
	"syscall.password.seal", "syscall.password.capture",
	"syscall.canvas.push",
	"syscall.canvas.set",
	"syscall.http.discover",
	"syscall.mail.list_inbox", "syscall.mail.get_email", "syscall.mail.get_thread", "syscall.mail.list_threads", "syscall.mail.reply", "syscall.mail.send", "syscall.mail.update_status", "syscall.mail.get_attachment",
	"syscall.dialog.list", "syscall.dialog.read", "syscall.dialog.consolidate_mark",
	"syscall.chat.create", "syscall.chat.send", "syscall.chat.invite", "syscall.chat.remove", "syscall.chat.list", "syscall.chat.history",
	"schedule.at", "schedule.cron", "schedule.list", "schedule.cancel",
	"syscall.reminder.set", "syscall.reminder.list", "syscall.reminder.cancel", "syscall.reminder.report",
	"util.watch",
}

// ghostKnownBuiltinToolNames is used so registry errors can say "not allowed"
// instead of "unknown" when privilege policy omitted a built-in tool.
var ghostKnownBuiltinToolNames = func() map[string]struct{} {
	m := make(map[string]struct{}, len(allKnownBuiltinTools))
	for _, n := range allKnownBuiltinTools {
		m[n] = struct{}{}
	}
	return m
}()

// buildToolRegistry creates a tool registry based on config.md tool access.
// When config.md declares tool access (privilege groups or overrides), the tool access
// system determines which tools are registered. Otherwise falls back to the config.md
// allow-list (backward compatible). Returns the registry, any workspace executors,
// and the resolved ToolAccess (nil when not active).
func (p *Plane) buildToolRegistry(md *config.MDFiles, executor *sandbox.Executor, cfg types.AgentConfig, skillState skills.StateProvider) (*tools.Registry, []sandbox.Runner, *config.ToolAccess, *toolbox.RemoteWorkspaceClient, sandbox.Runner) {
	wsClient, devtoolsRunner := p.probeDevtools(cfg.ID, cfg.WorkspaceDir)

	reg := p.newAgentToolRegistry()
	wsExecutors, toolAccess := p.populateAgentToolRegistry(reg, md, executor, cfg, skillState, wsClient, devtoolsRunner)

	return reg, wsExecutors, toolAccess, wsClient, devtoolsRunner
}

func (p *Plane) buildSystemContext() *tools.SystemContext {
	return &tools.SystemContext{
		WorldName: func() string { return p.cfg.World },
		Agents: func() []tools.AgentSummary {
			agents := p.ListAgents()
			summaries := make([]tools.AgentSummary, len(agents))
			for i, a := range agents {
				report := a.HealthReport()
				summaries[i] = tools.AgentSummary{
					ID:        a.ID,
					Archetype: a.Config.Archetype,
					Status:    string(report.Status),
					Uptime:    report.Uptime,
					Provider:  a.EffectiveLLMProvider(),
					Model:     a.EffectiveLLMModel(),
				}
			}
			return summaries
		},
		StopAgent: func(id string) error {
			return p.StopAgent(id)
		},
		StartAgent: func(ctx context.Context, id string) error {
			_, err := p.StartAgent(ctx, id)
			return err
		},
		CreateAgent: func(ctx context.Context, id, archetype string) error {
			cfg := types.AgentConfig{ID: id, Name: id, Archetype: archetype}
			if archetype != "" {
				cfg.ConfigDir = p.resolveArchetypeDir(archetype)
			}
			_, err := p.CreateAgent(ctx, cfg)
			return err
		},
		CleanAgent: func(ctx context.Context, id string) error {
			return p.CleanAgent(ctx, id)
		},
		InspectMemory: func(id string) (string, error) {
			if p.cfg.PGStore != nil {
				mems, err := p.cfg.PGStore.Memory.Retrieve(context.Background(), id, 0)
				if err != nil {
					return "", fmt.Errorf("no memory for agent %q: %w", id, err)
				}
				var parts []string
				for _, m := range mems {
					parts = append(parts, m.Content)
				}
				return strings.Join(parts, "\n---\n\n"), nil
			}
			memDir := filepath.Join(p.cfg.DataDir, "agents", id, "memory")
			fileStore, err := memory.NewStore(memDir, 0)
			if err != nil {
				return "", fmt.Errorf("no memory for agent %q: %w", id, err)
			}
			return fileStore.Retrieve()
		},
		TokenStats: func() []usage.AgentStats {
			return p.tokenTracker.Stats()
		},
		SendToAgent: func(ctx context.Context, agentID, message string) (string, error) {
			return p.SendToAgent(ctx, agentID, message)
		},
		BroadcastToAll: func(ctx context.Context, senderID, message string) (int, error) {
			return p.BroadcastToAll(ctx, senderID, message)
		},
	}
}

// buildDialogToolContext returns the per-agent DialogContext used by
// syscall.dialog.* tools. nil when dialogs are disabled (no managed agent
// or no index) so the caller can skip registration.
func (p *Plane) buildDialogToolContext(agentID string) *tools.DialogContext {
	p.mu.RLock()
	ma, ok := p.agents[agentID]
	p.mu.RUnlock()
	if !ok || ma == nil || ma.dialogIndex == nil {
		return nil
	}
	// The memory provider is held inside the agent (private field). It is
	// not exposed; the syscall.consolidate_mark writes via a freshly built
	// provider only when the agent already has one. We resolve via the
	// running agent by reading from PGStore directly when possible.
	var mem memory.Provider
	if p.cfg.PGStore != nil {
		tokenBudget := int(10 * 1024 * 1024 / 4) // mirrors default in CreateAgent
		mem = memory.NewPGProvider(agentID, p.cfg.PGStore.Memory, tokenBudget)
	}
	return tools.NewDialogContext(agentID, ma.dialogIndex, ma.dialogWriter, mem)
}

// EnsureDialogWiring attaches dialog index/binder when the agent is already
// loaded but CreateAgent skipped wiring (empty config.md at boot, world folder
// mismatch that later resolved, or config.md hot-reload flipping
// dialog_context on). Safe to call on every dialog REST/WS request.
func (p *Plane) EnsureDialogWiring(agentID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	ma, ok := p.agents[agentID]
	if !ok || ma == nil || ma.agent == nil {
		return false
	}
	if ma.dialogBinder != nil && ma.dialogIndex != nil {
		return true
	}

	cfg := ma.agent.Config
	if cfg.DialogTTLSeconds == 0 {
		cfg.DialogTTLSeconds = dialog.DefaultDialogTTLSeconds
	}
	if !configHasDialogContext(cfg.ConfigDir, ma.agent.ConfigMD()) && cfg.Archetype != "" {
		if resolved := p.resolveArchetypeDir(cfg.Archetype); resolved != "" && resolved != cfg.ConfigDir {
			if configHasDialogContext(resolved, "") {
				cfg.ConfigDir = resolved
			}
		}
	}
	if !configHasDialogContext(cfg.ConfigDir, ma.agent.ConfigMD()) {
		return false
	}
	cfg.DialogContext = true
	ix, writer, loader, binder := p.buildDialogWiring(cfg)
	if binder == nil || ix == nil {
		return false
	}
	ma.dialogIndex = ix
	ma.dialogBinder = binder
	ma.dialogWriter = writer
	ma.agent.Config.DialogContext = true
	ma.agent.SetDialogLoader(loader)
	slog.Info("dialog wiring enabled lazily",
		"agent_id", agentID, "archetype", cfg.Archetype, "config_dir", cfg.ConfigDir)
	return true
}

func configHasDialogContext(configDir, snapshot string) bool {
	if parsed := config.ParseAgentMD(snapshot); parsed.DialogContext {
		return true
	}
	if configDir == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(configDir, "config.md"))
	if err != nil {
		return false
	}
	return config.ParseAgentMD(string(raw)).DialogContext
}

// buildDialogWiring constructs the per-agent dialog Index, Binder, Vault
// writer and Loader. Returns (nil, nil, nil, nil) when dialog_context is
// false or DataDir is empty.
// The Vault writer is nil when no vault binding exists; in that case the
// loader / writer paths short-circuit and the agent simply runs without
// the <active_dialog> slot — the dialog id is still allocated locally so
// the UI can keep showing a thread until vault becomes available.
//
// See go-projects/ghost/docs/dialog.md for the architecture.
func (p *Plane) buildDialogWiring(cfg types.AgentConfig) (*dialog.Index, *dialog.VaultWriter, *dialog.Loader, *dialog.Binder) {
	if !cfg.DialogContext || cfg.DataDir == "" {
		return nil, nil, nil, nil
	}
	ix, err := dialog.NewIndex(filepath.Join(cfg.DataDir, "dialogs"))
	if err != nil {
		slog.Warn("dialog: index init failed; dialog feature disabled for agent",
			"agent_id", cfg.ID, "error", err)
		return nil, nil, nil, nil
	}
	var writer *dialog.VaultWriter
	if vc := p.buildVaultContext(cfg.ID); vc != nil {
		writer = dialog.NewVaultWriter(vc.Endpoint, vc.TenantID, vc.APIKey)
	}
	loader := dialog.NewLoader(ix, writer)
	binder := dialog.NewBinder(ix, cfg.DialogTTLSeconds)
	return ix, writer, loader, binder
}

// buildVaultContext returns a per-agent VaultContext.
//
// Resolution order:
//   - Endpoint: WorldCfg.Vault.Endpoint (required).
//   - TenantID: store.Agent.Metadata["vault_tenant_id"] (preferred), then
//     WorldCfg.Vault.TenantID. At least one must be set.
//   - APIKey: agent-scoped secret GHOST_VAULT_KEY (or WorldCfg.Vault.APIKeyEnv
//     name) decrypted via the agent secrets store, with process env as the
//     last resort.
//   - Grants: store.Agent.Metadata["vault_grants"] (string list); informs
//     syscall.vault.discover output. Empty means full access (legacy).
//   - DefaultCollections: store.Agent.Metadata["vault_default_collections"]
//     (string list), falling back to WorldCfg.Vault.DefaultCollections.
//
// Returns nil (and logs a warning) when the binding is incomplete so that
// syscall.vault.* tools are skipped without breaking world bootstrap.
func (p *Plane) buildVaultContext(agentID string) *tools.VaultContext {
	v := p.cfg.Vault
	if v == nil || v.Endpoint == "" {
		return nil
	}
	keyEnv := v.APIKeyEnv
	if keyEnv == "" {
		keyEnv = "GHOST_VAULT_KEY"
	}

	tenantID := v.TenantID
	defaultCollections := v.DefaultCollections
	var grants []string
	var perAgentKey string

	if p.cfg.PGStore != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if rec, err := p.cfg.PGStore.Agents.Get(ctx, agentID); err == nil && rec != nil {
			if s, ok := rec.Metadata["vault_tenant_id"].(string); ok && s != "" {
				tenantID = s
			}
			if cols := metadataStringSlice(rec.Metadata, "vault_default_collections"); len(cols) > 0 {
				defaultCollections = cols
			}
			if gs := metadataStringSlice(rec.Metadata, "vault_grants"); len(gs) > 0 {
				grants = gs
			}
		}
		// Prefer per-agent decrypted secret over process env.
		perAgentKey = p.resolveAgentSecret(agentID, keyEnv)
	}

	if tenantID == "" {
		slog.Warn("vault binding requires tenant_id (agent metadata or world YAML)", "agent_id", agentID)
		return nil
	}

	apiKey := perAgentKey
	if apiKey == "" {
		apiKey = os.Getenv(keyEnv)
	}
	if apiKey == "" {
		slog.Warn("vault binding present but api key is unavailable", "env", keyEnv, "agent_id", agentID)
		return nil
	}

	vc := tools.NewVaultContext(v.Endpoint, tenantID, apiKey, defaultCollections, agentID)
	vc.Grants = grants
	vc.EventEmitter = p.eventEmitter
	return vc
}

// PasswordSessions exposes the process-wide unlock store so the HTTP layer and
// the tools share exactly one set of live data keys.
func (p *Plane) PasswordSessions() *passwordbook.Sessions { return p.passwordSessions }

func (p *Plane) PasswordBroker() *passwordbook.Broker { return p.passwordBroker }

func (p *Plane) RevokePasswordAccess(agentID string) {
	if p.passwordSessions != nil {
		p.passwordSessions.LockAgent(agentID)
	}
	if p.passwordBroker != nil {
		p.passwordBroker.RevokeAgent(agentID)
	}
}

// PasswordService builds a password-book service for one agent, reusing the
// agent's existing vault binding (endpoint, tenant, API key). Returns nil when
// the agent has no usable vault binding.
func (p *Plane) PasswordService(agentID string) *passwordbook.Service {
	vc := p.buildVaultContext(agentID)
	if vc == nil {
		return nil
	}
	// The book always lives in its own collection, resolved by name from a shared
	// constant rather than from the agent's default collections — those feed the
	// generic vault write path, and including the book there would let a stray
	// syscall.vault.write drop malformed plaintext into it.
	client := passwordbook.NewClient(vc.Endpoint, vc.TenantID, vc.APIKey, vaultcrypto.CollectionName)
	return passwordbook.NewService(client, p.passwordSessions, agentID)
}

// metadataStringSlice extracts a []string from store.Agent.Metadata regardless
// of whether the JSON decoder produced []string or []any.
func metadataStringSlice(meta map[string]any, key string) []string {
	if meta == nil {
		return nil
	}
	switch v := meta[key].(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// resolveAgentSecret returns the decrypted per-agent secret value for key, or
// "" when unset. It prefers the legacy .enc / merged file store, then falls
// back to per-agent PG devtools_secrets rows (lazy-reencrypting on legacy key
// versions). Shared by vault and connection binding so there is one code path.
func (p *Plane) resolveAgentSecret(agentID, key string) string {
	if p.cfg.PGStore == nil {
		return ""
	}
	if secrets, err := p.readDecryptedAgentSecrets(agentID); err == nil {
		if v, ok := secrets[key]; ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	if p.cfg.PGStore.DevtoolsSecrets == nil || strings.TrimSpace(p.cfg.SecretsMasterKey) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := p.cfg.PGStore.DevtoolsSecrets.ListForAgent(ctx, "", agentID)
	if err != nil {
		return ""
	}
	for _, r := range rows {
		if r.Scope != "agent" || r.SecretKey != key {
			continue
		}
		if plain, usedPrevious, err := p.decryptSecretBlob(r.ValueEnc); err == nil && len(plain) > 0 {
			if usedPrevious {
				if err := p.maybeReencryptPGSecret(ctx, r, plain, usedPrevious); err != nil {
					slog.Warn("lazy re-encrypt agent secret failed", "agent_id", agentID, "secret_key", key, "error", err)
				}
			}
			return string(plain)
		}
	}
	return ""
}

// resolveAgentSecrets returns the full decrypted per-agent secret map (legacy
// file store merged with per-agent PG devtools_secrets rows, PG winning). Read
// once per registry build so connection header resolution does not re-scan the
// store for every "$"-referenced header.
func (p *Plane) resolveAgentSecrets(agentID string) map[string]string {
	out := map[string]string{}
	if p.cfg.PGStore == nil {
		return out
	}
	if secrets, err := p.readDecryptedAgentSecrets(agentID); err == nil {
		for k, v := range secrets {
			out[k] = v
		}
	}
	if p.cfg.PGStore.DevtoolsSecrets == nil || strings.TrimSpace(p.cfg.SecretsMasterKey) == "" {
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := p.cfg.PGStore.DevtoolsSecrets.ListForAgent(ctx, "", agentID)
	if err != nil {
		return out
	}
	for _, r := range rows {
		if r.Scope != "agent" {
			continue
		}
		if plain, usedPrevious, err := p.decryptSecretBlob(r.ValueEnc); err == nil && len(plain) > 0 {
			if usedPrevious {
				if err := p.maybeReencryptPGSecret(ctx, r, plain, usedPrevious); err != nil {
					slog.Warn("lazy re-encrypt agent secret failed", "agent_id", agentID, "secret_key", r.SecretKey, "error", err)
				}
			}
			out[r.SecretKey] = string(plain)
		}
	}
	return out
}

// connectionDescriptor is the JSON shape stored in agent metadata under
// "connections". Header values prefixed "$" are resolved at build time.
type connectionDescriptor struct {
	Name           string            `json:"name"`
	Role           string            `json:"role"`
	BaseURL        string            `json:"base_url"`
	AuthHeaders    map[string]string `json:"auth_headers"`
	StaticHeaders  map[string]string `json:"static_headers"`
	InjectDialogID bool              `json:"inject_dialog_id"`
	// AuthType selects how credentials are applied. Empty / "header" (default)
	// injects auth_headers as-is. "oauth1" signs each request with the
	// oauth1 credential refs (HMAC-SHA1 user context).
	AuthType string                      `json:"auth_type"`
	OAuth1   *connectionOAuth1Descriptor `json:"oauth1"`
}

// connectionOAuth1Descriptor holds secret references ($NAME) for OAuth 1.0a.
type connectionOAuth1Descriptor struct {
	ConsumerKey       string `json:"consumer_key"`
	ConsumerSecret    string `json:"consumer_secret"`
	AccessToken       string `json:"access_token"`
	AccessTokenSecret string `json:"access_token_secret"`
}

// metadataConnections decodes the "connections" descriptor array from agent
// metadata, tolerating the []any/map[string]any shapes a JSON round-trip
// produces. Each element is decoded independently so a single malformed
// descriptor is skipped (warn) rather than dropping every connection.
func metadataConnections(meta map[string]any) []connectionDescriptor {
	if meta == nil {
		return nil
	}
	raw, ok := meta["connections"]
	if !ok {
		return nil
	}
	items, ok := raw.([]any)
	if !ok {
		// Fall back to whole-array decode for a []connectionDescriptor or
		// []map already in the expected shape.
		b, err := json.Marshal(raw)
		if err != nil {
			return nil
		}
		var out []connectionDescriptor
		if err := json.Unmarshal(b, &out); err != nil {
			return nil
		}
		return out
	}
	var out []connectionDescriptor
	for i, item := range items {
		b, err := json.Marshal(item)
		if err != nil {
			slog.Warn("skipping malformed connection descriptor", "index", i, "error", err)
			continue
		}
		var d connectionDescriptor
		if err := json.Unmarshal(b, &d); err != nil {
			slog.Warn("skipping malformed connection descriptor", "index", i, "error", err)
			continue
		}
		out = append(out, d)
	}
	return out
}

// resolveConnectionHeaderValue resolves a descriptor header value against a
// pre-loaded secret map. A leading "$" marks a reference: "$AGENT_ID" is the
// engine-provided agent id; any other "$NAME" is a per-agent secret. A non-"$"
// value is literal. The bool reports whether a referenced secret was found
// (false → drop the connection).
func resolveConnectionHeaderValue(agentID string, secrets map[string]string, value string) (string, bool) {
	if !strings.HasPrefix(value, "$") {
		return value, true
	}
	ref := strings.TrimPrefix(value, "$")
	if ref == "AGENT_ID" {
		return agentID, true
	}
	secret := strings.TrimSpace(secrets[ref])
	if secret == "" {
		return "", false
	}
	return secret, true
}

// resolveConnectionHeaders resolves a descriptor header map, returning the
// resolved map and whether every "$"-referenced secret was found.
func resolveConnectionHeaders(agentID, connName, kind string, secrets, in map[string]string) (map[string]string, bool) {
	out := make(map[string]string, len(in))
	for k, v := range in {
		resolved, found := resolveConnectionHeaderValue(agentID, secrets, v)
		if !found {
			slog.Warn("connection header ref unresolved; skipping connection", "agent_id", agentID, "connection", connName, "kind", kind, "header", k, "ref", v)
			return nil, false
		}
		out[k] = resolved
	}
	return out, true
}

// buildConnectionContext builds a per-agent ConnectionContext from metadata
// descriptors + decrypted secrets. Mirrors buildVaultContext. A single
// connection whose secret is unresolved is skipped (warn); returns nil when no
// connection resolves. The agent's secret map is read once and shared across
// all descriptors.
func (p *Plane) buildConnectionContext(agentID string) *tools.ConnectionContext {
	if p.cfg.PGStore == nil || p.cfg.PGStore.Agents == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rec, err := p.cfg.PGStore.Agents.Get(ctx, agentID)
	if err != nil || rec == nil {
		return nil
	}
	descriptors := metadataConnections(rec.Metadata)
	if len(descriptors) == 0 {
		return nil
	}
	secrets := p.resolveAgentSecrets(agentID)
	var conns []*tools.Connection
	for _, d := range descriptors {
		if strings.TrimSpace(d.Name) == "" || strings.TrimSpace(d.BaseURL) == "" {
			slog.Warn("skipping connection with missing name/base_url", "agent_id", agentID, "connection", d.Name)
			continue
		}
		auth, ok := resolveConnectionHeaders(agentID, d.Name, "auth", secrets, d.AuthHeaders)
		if !ok {
			continue
		}
		static, ok := resolveConnectionHeaders(agentID, d.Name, "static", secrets, d.StaticHeaders)
		if !ok {
			continue
		}
		conn := &tools.Connection{
			Name:           d.Name,
			Role:           d.Role,
			BaseURL:        strings.TrimRight(strings.TrimSpace(d.BaseURL), "/"),
			AuthHeaders:    auth,
			StaticHeaders:  static,
			InjectDialogID: d.InjectDialogID,
		}
		if oauth1, ok := resolveConnectionOAuth1(agentID, d.Name, secrets, d); !ok {
			continue
		} else if oauth1 != nil {
			conn.OAuth1 = oauth1
		}
		conns = append(conns, conn)
	}
	if len(conns) == 0 {
		return nil
	}
	return tools.NewConnectionContext(agentID, conns)
}

// resolveConnectionOAuth1 resolves oauth1 secret refs when auth_type is
// "oauth1". Returns (nil, true) for header-auth connections. Returns
// (nil, false) when oauth1 is requested but incomplete / unresolved.
func resolveConnectionOAuth1(agentID, connName string, secrets map[string]string, d connectionDescriptor) (*tools.OAuth1Credentials, bool) {
	authType := strings.ToLower(strings.TrimSpace(d.AuthType))
	if authType == "" || authType == "header" {
		if d.OAuth1 != nil {
			slog.Warn("connection has oauth1 block but auth_type is not oauth1; ignoring oauth1", "agent_id", agentID, "connection", connName)
		}
		return nil, true
	}
	if authType != "oauth1" {
		slog.Warn("skipping connection with unknown auth_type", "agent_id", agentID, "connection", connName, "auth_type", d.AuthType)
		return nil, false
	}
	if d.OAuth1 == nil {
		slog.Warn("skipping oauth1 connection with missing oauth1 block", "agent_id", agentID, "connection", connName)
		return nil, false
	}
	resolve := func(field, ref string) (string, bool) {
		resolved, found := resolveConnectionHeaderValue(agentID, secrets, ref)
		if !found || strings.TrimSpace(resolved) == "" {
			slog.Warn("connection oauth1 ref unresolved; skipping connection",
				"agent_id", agentID, "connection", connName, "field", field, "ref", ref)
			return "", false
		}
		return resolved, true
	}
	ck, ok := resolve("consumer_key", d.OAuth1.ConsumerKey)
	if !ok {
		return nil, false
	}
	cs, ok := resolve("consumer_secret", d.OAuth1.ConsumerSecret)
	if !ok {
		return nil, false
	}
	at, ok := resolve("access_token", d.OAuth1.AccessToken)
	if !ok {
		return nil, false
	}
	ats, ok := resolve("access_token_secret", d.OAuth1.AccessTokenSecret)
	if !ok {
		return nil, false
	}
	return &tools.OAuth1Credentials{
		ConsumerKey:       ck,
		ConsumerSecret:    cs,
		AccessToken:       at,
		AccessTokenSecret: ats,
	}, true
}

// ConnectionView is a redacted, admin-facing description of one connection
// descriptor. Secret values are never included — only header names and whether
// each "$"-referenced secret currently resolves.
type ConnectionView struct {
	Name              string   `json:"name"`
	Role              string   `json:"role"`
	BaseURL           string   `json:"base_url"`
	AuthType          string   `json:"auth_type,omitempty"`
	AuthHeaderNames   []string `json:"auth_header_names"`
	StaticHeaderNames []string `json:"static_header_names"`
	OAuth1Fields      []string `json:"oauth1_fields,omitempty"`
	InjectDialogID    bool     `json:"inject_dialog_id"`
	// SecretsResolved is true when every "$"-referenced header value (auth and
	// static) and oauth1 credential resolves to a present secret. False means
	// the connection is declared but not yet usable.
	SecretsResolved bool     `json:"secrets_resolved"`
	MissingRefs     []string `json:"missing_refs,omitempty"`
}

// AgentConnections returns the redacted connection view for an agent. Unlike
// buildConnectionContext (which drops unresolved connections), this reports
// EVERY descriptor plus a per-connection secrets_resolved flag, so an admin UI
// can distinguish "declared but secret missing" from "fully bound". Returns nil
// when the store is unavailable or no descriptors exist.
func (p *Plane) AgentConnections(agentID string) []ConnectionView {
	if p.cfg.PGStore == nil || p.cfg.PGStore.Agents == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rec, err := p.cfg.PGStore.Agents.Get(ctx, agentID)
	if err != nil || rec == nil {
		return nil
	}
	descriptors := metadataConnections(rec.Metadata)
	if len(descriptors) == 0 {
		return nil
	}
	secrets := p.resolveAgentSecrets(agentID)
	views := make([]ConnectionView, 0, len(descriptors))
	for _, d := range descriptors {
		if strings.TrimSpace(d.Name) == "" {
			continue
		}
		var missing []string
		checkRefs := func(headers map[string]string) {
			for _, v := range headers {
				if !strings.HasPrefix(v, "$") {
					continue
				}
				ref := strings.TrimPrefix(v, "$")
				if ref == "AGENT_ID" {
					continue
				}
				if strings.TrimSpace(secrets[ref]) == "" {
					missing = append(missing, ref)
				}
			}
		}
		checkRef := func(ref string) {
			if !strings.HasPrefix(ref, "$") {
				if strings.TrimSpace(ref) == "" {
					missing = append(missing, "(empty)")
				}
				return
			}
			name := strings.TrimPrefix(ref, "$")
			if name == "AGENT_ID" {
				return
			}
			if strings.TrimSpace(secrets[name]) == "" {
				missing = append(missing, name)
			}
		}
		checkRefs(d.AuthHeaders)
		checkRefs(d.StaticHeaders)
		authType := strings.ToLower(strings.TrimSpace(d.AuthType))
		var oauth1Fields []string
		if authType == "oauth1" && d.OAuth1 != nil {
			oauth1Fields = []string{"consumer_key", "consumer_secret", "access_token", "access_token_secret"}
			checkRef(d.OAuth1.ConsumerKey)
			checkRef(d.OAuth1.ConsumerSecret)
			checkRef(d.OAuth1.AccessToken)
			checkRef(d.OAuth1.AccessTokenSecret)
		} else if authType == "oauth1" {
			missing = append(missing, "oauth1")
		}
		views = append(views, ConnectionView{
			Name:              d.Name,
			Role:              d.Role,
			BaseURL:           strings.TrimRight(strings.TrimSpace(d.BaseURL), "/"),
			AuthType:          strings.TrimSpace(d.AuthType),
			AuthHeaderNames:   sortedKeys(d.AuthHeaders),
			StaticHeaderNames: sortedKeys(d.StaticHeaders),
			OAuth1Fields:      oauth1Fields,
			InjectDialogID:    d.InjectDialogID,
			SecretsResolved:   len(missing) == 0,
			MissingRefs:       missing,
		})
	}
	return views
}

// sortedKeys returns the map keys sorted, for stable redacted output.
func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (p *Plane) buildChatContext(agentID string) *tools.ChatContext {
	return &tools.ChatContext{
		AgentID: agentID,
		CreateChannel: func(ctx context.Context, name, creatorID string, opts chat.CreateOpts) error {
			for _, m := range opts.Members {
				if !p.canReachAgent(creatorID, m) {
					return fmt.Errorf("chat_policy: agent %q cannot reach agent %q", creatorID, m)
				}
			}
			return p.chatHub.CreateChannel(ctx, name, creatorID, opts)
		},
		SendToChannel: func(ctx context.Context, channel, senderID, message string) (int, error) {
			n, err := p.chatHub.SendToChannel(ctx, channel, senderID, message)
			if err == nil {
				senderName := senderID
				if a, ok := p.GetAgent(senderID); ok {
					senderName = a.Config.Name
				}
				p.eventEmitter.Emit(ctx, &types.Event{
					ID:         types.NewEventID(),
					AgentID:    senderID,
					Kind:       types.EventKindChannelMessage,
					Importance: types.ImportanceNormal,
					Timestamp:  time.Now(),
					Data: map[string]any{
						"channel":     channel,
						"sender_name": senderName,
						"content":     message,
					},
				})
			}
			return n, err
		},
		InviteToChannel: func(ctx context.Context, channel, inviterID, targetID string) error {
			if !p.canReachAgent(inviterID, targetID) {
				return fmt.Errorf("chat_policy: agent %q cannot reach agent %q", inviterID, targetID)
			}
			return p.chatHub.InviteToChannel(ctx, channel, inviterID, targetID)
		},
		RemoveFromChannel: func(ctx context.Context, channel, removerID, agentID string) error {
			return p.chatHub.RemoveFromChannel(ctx, channel, removerID, agentID)
		},
		ListChannels: func(ctx context.Context, agentID string) []chat.ChannelInfo {
			return p.chatHub.ListChannels(ctx, agentID)
		},
		ChannelHistory: func(ctx context.Context, channel string, limit int) ([]chat.ChannelMessage, error) {
			return p.chatHub.ChannelHistory(ctx, channel, limit)
		},
	}
}

// canReachAgent checks whether senderID is allowed to communicate with targetID
// according to the world's chat_policy. Returns true when no policy is set (backward compat).
func (p *Plane) canReachAgent(senderID, targetID string) bool {
	cp := p.cfg.ChatPolicy
	if cp == nil || len(cp.Send) == 0 {
		return true
	}

	for _, rule := range cp.Send {
		switch rule.Type {
		case "all":
			return true

		case "team":
			sTeam := p.agentTeamID(senderID)
			tTeam := p.agentTeamID(targetID)
			if sTeam != "" && sTeam == tTeam {
				return true
			}

		case "list":
			tID, tArchetype := targetID, p.agentArchetype(targetID)
			for _, id := range rule.Targets {
				if id == tID {
					return true
				}
			}
			if tArchetype != "" {
				for _, arch := range rule.Archetypes {
					if arch == tArchetype {
						return true
					}
				}
			}
		}
	}

	// Implicit grant: co-membership in a startup channel.
	if p.startupChannelCoMembers(senderID, targetID) {
		return true
	}

	return false
}

// agentTeamID resolves the team_id for an agent from in-memory state first,
// then falls back to the world config agent manifest.
func (p *Plane) agentTeamID(agentID string) string {
	if a, ok := p.GetAgent(agentID); ok && a.Config.TeamID != "" {
		return a.Config.TeamID
	}
	for _, entry := range p.cfg.Agents {
		if entry.ID == agentID {
			return entry.TeamID
		}
	}
	return ""
}

// agentArchetype resolves the archetype for an agent from in-memory state first,
// then falls back to the world config agent manifest.
func (p *Plane) agentArchetype(agentID string) string {
	if a, ok := p.GetAgent(agentID); ok && a.Config.Archetype != "" {
		return a.Config.Archetype
	}
	for _, entry := range p.cfg.Agents {
		if entry.ID == agentID {
			return entry.Archetype
		}
	}
	return ""
}

// startupChannelCoMembers returns true if both agents appear as members
// (including creator) in the same chat_policy.startup_channels entry.
func (p *Plane) startupChannelCoMembers(a, b string) bool {
	cp := p.cfg.ChatPolicy
	if cp == nil {
		return false
	}
	for _, ch := range cp.StartupChannels {
		aIn, bIn := false, false
		if ch.CreatorID == a {
			aIn = true
		}
		if ch.CreatorID == b {
			bIn = true
		}
		for _, m := range ch.Members {
			if m == a {
				aIn = true
			}
			if m == b {
				bIn = true
			}
		}
		if aIn && bIn {
			return true
		}
	}
	return false
}

// ChatHub returns the shared channel hub for API-layer access.
func (p *Plane) ChatHub() *chat.Hub {
	return p.chatHub
}

// TokenStats returns a snapshot of all agent token usage statistics (in-memory, since reboot).
func (p *Plane) TokenStats() []usage.AgentStats {
	return p.tokenTracker.Stats()
}

// TokenUsageSince returns aggregated token usage from the DB for all rows where day >= cutoff.
// Returns nil when PG is not configured.
func (p *Plane) TokenUsageSince(ctx context.Context, cutoff time.Time) ([]store.TokenUsageBucket, error) {
	if p.cfg.PGStore == nil {
		return nil, nil
	}
	return p.cfg.PGStore.Usage.QuerySince(ctx, cutoff)
}

// TokenUsageReset truncates all persisted usage data and clears the in-memory tracker.
func (p *Plane) TokenUsageReset(ctx context.Context) error {
	if p.cfg.PGStore != nil {
		if err := p.cfg.PGStore.Usage.Reset(ctx); err != nil {
			return err
		}
	}
	p.tokenTracker.ResetInMemory()
	return nil
}

// ToolStats returns a snapshot of all tool usage statistics (in-memory, since reboot).
func (p *Plane) ToolStats() []usage.ToolStats {
	return p.tokenTracker.GetToolStats()
}

// ToolUsageSince returns aggregated tool usage from the DB for all rows where day >= cutoff.
// Returns nil when PG is not configured.
func (p *Plane) ToolUsageSince(ctx context.Context, cutoff time.Time) ([]store.ToolUsageBucket, error) {
	if p.cfg.PGStore == nil {
		return nil, nil
	}
	return p.cfg.PGStore.ToolUsage.QuerySince(ctx, cutoff)
}

// ToolUsageReset truncates all persisted tool usage data and clears the in-memory tracker.
func (p *Plane) ToolUsageReset(ctx context.Context) error {
	if p.cfg.PGStore != nil {
		if err := p.cfg.PGStore.ToolUsage.Reset(ctx); err != nil {
			return err
		}
	}
	p.tokenTracker.ResetInMemory()
	return nil
}

// EventStore returns the plane's event store for use by the API layer.
func (p *Plane) EventStore() events.Store {
	return p.eventStore
}

// EventEmitter returns the plane's event emitter for use by the API layer.
func (p *Plane) EventEmitter() events.Emitter {
	return p.eventEmitter
}

// SetEventPublisher replaces the event publisher (e.g. with a NATS publisher).
func (p *Plane) SetEventPublisher(pub events.Publisher) {
	p.eventEmitter = events.NewStoreEmitter(p.eventStore, pub)
}

// GetAgent returns an agent by ID.
func (p *Plane) GetAgent(id string) (*agent.Agent, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	ma, ok := p.agents[id]
	if !ok {
		return nil, false
	}
	return ma.agent, true
}

// ObserveAgentOutput subscribes to reliable output from every managed agent.
// Call UnobserveAgentOutput when the observer shuts down.
func (p *Plane) ObserveAgentOutput() chan *agent.Envelope {
	ch := make(chan *agent.Envelope, 64)
	p.outputObserversMu.Lock()
	p.outputObservers[ch] = struct{}{}
	p.outputObserversMu.Unlock()
	return ch
}

// UnobserveAgentOutput removes a control-plane output observer.
func (p *Plane) UnobserveAgentOutput(ch chan *agent.Envelope) {
	p.outputObserversMu.Lock()
	if _, ok := p.outputObservers[ch]; !ok {
		p.outputObserversMu.Unlock()
		return
	}
	delete(p.outputObservers, ch)
	close(ch)
	p.outputObserversMu.Unlock()
}

func (p *Plane) publishAgentOutput(env *agent.Envelope) {
	p.outputObserversMu.RLock()
	defer p.outputObserversMu.RUnlock()
	for ch := range p.outputObservers {
		select {
		case ch <- env:
		case <-p.outputCtx.Done():
			return
		}
	}
}

// CancelAgentRun requests cancellation of an agent's active run. It returns
// false when the agent exists but the run is no longer active or does not match
// the supplied dialog.
func (p *Plane) CancelAgentRun(agentID, runID, dialogID string) (bool, error) {
	p.mu.RLock()
	ma, ok := p.agents[agentID]
	p.mu.RUnlock()
	if !ok {
		return false, fmt.Errorf("control: agent %q not found", agentID)
	}
	return ma.agent.CancelRun(runID, dialogID), nil
}

// GetToolAccess returns the resolved tool access policy for an agent.
// Returns nil if the agent doesn't exist or doesn't use the tool access system.
func (p *Plane) GetToolAccess(id string) *config.ToolAccess {
	p.mu.RLock()
	defer p.mu.RUnlock()
	ma, ok := p.agents[id]
	if !ok {
		return nil
	}
	return ma.toolAccess
}

// ListAgents returns all managed agents.
func (p *Plane) ListAgents() []*agent.Agent {
	p.mu.RLock()
	defer p.mu.RUnlock()
	agents := make([]*agent.Agent, 0, len(p.agents))
	for _, ma := range p.agents {
		agents = append(agents, ma.agent)
	}
	return agents
}

// SendMessage delivers a fire-and-forget message to an agent's inbox.
// Implements scheduler.AgentSender. Does nothing if the agent is not found.
func (p *Plane) SendMessage(agentID, senderID, content string) {
	a, ok := p.GetAgent(agentID)
	if !ok {
		slog.Warn("SendMessage: agent not found", "agent_id", agentID)
		return
	}
	a.Send(&agent.Envelope{
		AgentID: senderID,
		Message: types.Message{
			Role:    "user",
			Content: content,
		},
	})
}

// SendToAgent sends a message to a specific agent and waits for a Done response.
func (p *Plane) SendToAgent(ctx context.Context, agentID, message string) (string, error) {
	a, ok := p.GetAgent(agentID)
	if !ok {
		return "", fmt.Errorf("control: agent %q not found", agentID)
	}

	sub := a.Subscribe()
	defer a.Unsubscribe(sub)
	runID := uuid.NewString()

	if !a.Send(&agent.Envelope{
		AgentID: agentID,
		RunID:   runID,
		Message: types.Message{
			Role:      "user",
			Content:   message,
			Timestamp: time.Now(),
		},
	}) {
		return "", fmt.Errorf("control: agent %q is not accepting messages", agentID)
	}

	for {
		select {
		case <-ctx.Done():
			a.CancelRun(runID, "")
			return "", ctx.Err()
		case env, ok := <-sub:
			if !ok {
				return "", fmt.Errorf("control: agent %q stopped before replying", agentID)
			}
			if env == nil || env.RunID != runID {
				continue
			}
			if env.Done && (env.Type == "" || env.Type == "cancelled") {
				return env.Message.Content, nil
			}
		}
	}
}

// BroadcastToAll sends a message to all agents except the sender.
// Returns the number of agents that received the message.
func (p *Plane) BroadcastToAll(ctx context.Context, senderID, message string) (int, error) {
	agents := p.ListAgents()
	sent := 0
	for _, a := range agents {
		if a.ID == senderID {
			continue
		}
		a.Send(&agent.Envelope{
			AgentID: senderID,
			Message: types.Message{
				Role:      "user",
				Content:   fmt.Sprintf("[broadcast from %s] %s", senderID, message),
				Timestamp: time.Now(),
			},
		})
		sent++
	}
	return sent, nil
}

// abortUnregisteredCreateAgent tears down resources built for a new agent when
// registration was skipped (e.g. another goroutine registered the same ID first).
// Caller must not have this agent in p.agents.
func abortUnregisteredCreateAgent(ma *managedAgent) {
	if ma == nil {
		return
	}
	ma.agent.Stop()
	ma.cancel()
	ma.executor.Shutdown()
	for _, ws := range ma.wsExecutors {
		ws.Shutdown()
	}
	for _, st := range ma.skillTools {
		if st != nil {
			st.executor.Shutdown()
		}
	}
}

func stopManagedAgent(ma *managedAgent) {
	ma.agent.Stop()
	ma.cancel()
	<-ma.done
	ma.executor.Shutdown()
	for _, ws := range ma.wsExecutors {
		ws.Shutdown()
	}
	for _, st := range ma.skillTools {
		if st != nil {
			st.executor.Shutdown()
		}
	}
}

// StopAgent logs an agent out of the world. The agent's goroutine and
// executors are stopped, but its data directory (memory, skills) is
// preserved. The same agent ID can be re-created later to resume.
func (p *Plane) StopAgent(id string) error {
	p.RevokePasswordAccess(id)
	p.mu.Lock()
	ma, ok := p.agents[id]
	if ok {
		delete(p.agents, id)
	}
	p.mu.Unlock()

	if ok {
		stopManagedAgent(ma)
	}

	st := p.agentRecords()
	if !ok {
		if st == nil {
			return fmt.Errorf("control: agent %q not found", id)
		}
		rec, err := st.Get(context.Background(), id)
		if err != nil || rec == nil {
			return fmt.Errorf("control: agent %q not found", id)
		}
	}

	if st != nil {
		if err := st.UpdateStatus(context.Background(), id, string(types.AgentStatusStopped)); err != nil {
			slog.Warn("failed to update agent status in store", "agent_id", id, "error", err)
		}
	}

	slog.Info("agent stopped", "agent_id", id)
	return nil
}

// GlobalModelSnapshot returns the in-memory global patch, or nil if unset.
func (p *Plane) GlobalModelSnapshot() *agent.ModelOverride {
	return p.globalModelOverride.Load()
}

// ErrPersistentAgent is returned when an operation is not allowed on
// persistent agents (e.g. delete).
var ErrPersistentAgent = fmt.Errorf("control: persistent agents cannot be deleted; use clean instead")

// DeleteAgent permanently removes a dynamic agent. If the agent is currently
// running it is stopped first. The agent's record is deleted from the
// database. Persistent agents cannot be deleted and return ErrPersistentAgent.
func (p *Plane) DeleteAgent(ctx context.Context, id string) error {
	p.mu.RLock()
	ma, inMemory := p.agents[id]
	if inMemory && ma.agent.Config.Kind == types.AgentKindPersistent {
		p.mu.RUnlock()
		return ErrPersistentAgent
	}
	p.mu.RUnlock()

	if !inMemory && p.cfg.PGStore != nil {
		rec, err := p.cfg.PGStore.Agents.Get(ctx, id)
		if err != nil || rec == nil {
			return fmt.Errorf("control: agent %q not found", id)
		}
		if rec.Kind == string(types.AgentKindPersistent) {
			return ErrPersistentAgent
		}
	}

	return p.deleteAgentUnchecked(ctx, id)
}

// deleteAgentUnchecked stops an agent (if running), removes it from memory, and
// deletes its database row. Caller must enforce persistent-agent policy.
func (p *Plane) deleteAgentUnchecked(ctx context.Context, id string) error {
	p.RevokePasswordAccess(id)
	p.mu.Lock()
	ma, inMemory := p.agents[id]
	if inMemory {
		delete(p.agents, id)
	}
	p.mu.Unlock()

	if inMemory {
		stopManagedAgent(ma)
	}

	if p.cfg.PGStore != nil {
		// Knowledge cleanup: orphan ownership, revoke access grants, GC.
		if p.cfg.PGStore.Knowledge != nil {
			if err := p.cfg.PGStore.Knowledge.OrphanByOwner(ctx, id); err != nil {
				slog.Warn("knowledge cleanup: orphan failed", "agent_id", id, "error", err)
			}
			if err := p.cfg.PGStore.Knowledge.RevokeAllAgentAccess(ctx, id); err != nil {
				slog.Warn("knowledge cleanup: revoke access failed", "agent_id", id, "error", err)
			}
			if n, err := p.cfg.PGStore.Knowledge.GarbageCollect(ctx); err != nil {
				slog.Warn("knowledge cleanup: gc failed", "agent_id", id, "error", err)
			} else if n > 0 {
				slog.Info("knowledge gc collected orphaned entries", "agent_id", id, "count", n)
			}
		}

		if err := p.cfg.PGStore.Agents.Delete(ctx, id); err != nil {
			if !inMemory {
				return fmt.Errorf("control: agent %q not found", id)
			}
			slog.Warn("agent stopped but failed to delete from store", "agent_id", id, "error", err)
		}
	} else if !inMemory {
		return fmt.Errorf("control: agent %q not found", id)
	}

	slog.Info("agent deleted", "agent_id", id)
	return nil
}

// DeleteDynamicAgents removes runtime-created (non-persistent) agents and any
// in-memory agent whose id is not listed in the current world config manifest
// (p.cfg.Agents). When the manifest is non-empty, persistent agents that are
// no longer in YAML—e.g. an old mafia slot removed from config—are removed;
// manifest agents are kept.
func (p *Plane) DeleteDynamicAgents(ctx context.Context) (deleted []string, err error) {
	configIDs := make(map[string]struct{}, len(p.cfg.Agents))
	for _, e := range p.cfg.Agents {
		configIDs[e.ID] = struct{}{}
	}
	hasManifest := len(configIDs) > 0

	agents := p.ListAgents()
	ids := make([]string, 0, len(agents))
	for _, a := range agents {
		if a == nil {
			continue
		}
		if a.Config.Kind == types.AgentKindPersistent {
			if !hasManifest {
				continue
			}
			if _, ok := configIDs[a.ID]; ok {
				continue
			}
		}
		ids = append(ids, a.ID)
	}
	for _, id := range ids {
		if err := p.deleteAgentUnchecked(ctx, id); err != nil {
			return deleted, err
		}
		deleted = append(deleted, id)
	}
	return deleted, nil
}

// AgentBriefing returns the fully assembled briefing for a running agent.
func (p *Plane) AgentBriefing(id string) (string, error) {
	a, ok := p.GetAgent(id)
	if !ok {
		return "", fmt.Errorf("control: agent %q not found", id)
	}
	return a.Briefing(), nil
}

// TaskBriefing returns the formatted task snapshot for an agent, rendered the
// same way it appears in the agent's briefing. Does not require the agent to
// be running — only the task store.
func (p *Plane) TaskBriefing(ctx context.Context, agentID string) (string, error) {
	if p.cfg.PGStore == nil || p.cfg.PGStore.Tasks == nil {
		return "", fmt.Errorf("control: task store not available")
	}
	ts := p.cfg.PGStore.Tasks
	todos, _ := ts.List(ctx, agentID, []string{"todo"})
	wips, _ := ts.List(ctx, agentID, []string{"wip"})
	finished, _ := ts.List(ctx, agentID, []string{"finished"})

	now := time.Now()
	startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	toBriefs := func(tasks []*store.Task) []agent.TaskBrief {
		briefs := make([]agent.TaskBrief, 0, len(tasks))
		for _, t := range tasks {
			briefs = append(briefs, agent.TaskBrief{
				ID:       t.ID,
				Title:    t.Title,
				Priority: t.Priority,
				Created:  t.CreatedAt,
			})
		}
		return briefs
	}

	finishedToday := 0
	for _, t := range finished {
		if t.UpdatedAt.After(startOfDay) {
			finishedToday++
		}
	}

	summary := &agent.TaskSummary{
		Todo:          toBriefs(todos),
		Wip:           toBriefs(wips),
		FinishedToday: finishedToday,
	}

	return agent.FormatTaskBriefing(summary), nil
}

// KnowledgeBriefing returns the formatted knowledge entries for an agent,
// wrapped in a <knowledge> tag. Does not require the agent to be running.
func (p *Plane) KnowledgeBriefing(ctx context.Context, agentID string) (string, error) {
	if p.cfg.PGStore == nil || p.cfg.PGStore.Knowledge == nil {
		return "", fmt.Errorf("control: knowledge store not available")
	}
	ks := p.cfg.PGStore.Knowledge
	body, err := buildKnowledgeBriefingBody(ctx, ks, agentID)
	if err != nil {
		return "", fmt.Errorf("control: knowledge briefing for %q: %w", agentID, err)
	}
	if body == "" {
		return "<knowledge>\nNo knowledge entries.\n</knowledge>\n", nil
	}
	return agent.FormatKnowledgeBriefing(body), nil
}

// buildKnowledgeBriefingBody returns the formatted knowledge list for an agent briefing.
// Each line includes [own] when the agent is owner_id, else [read] or [read/write] from HasPermission(..., "write").
func buildKnowledgeBriefingBody(ctx context.Context, ks store.KnowledgeStore, agentID string) (string, error) {
	entries, err := ks.ForAgent(ctx, agentID)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "", nil
	}
	var b strings.Builder
	b.WriteString("Use syscall.knowledge.read to load the full content of any entry.\n\n")
	for _, k := range entries {
		var access string
		if k.OwnerID != "" && k.OwnerID == agentID {
			access = "own"
		} else {
			access = "read"
			if ok, err := ks.HasPermission(ctx, k.ID, agentID, "write"); err == nil && ok {
				access = "read/write"
			}
		}
		fmt.Fprintf(&b, "- %s (id: %s) [%s]\n", k.Title, k.ID, access)
	}
	return strings.TrimSpace(b.String()), nil
}

// MemoryStats holds aggregate memory statistics for an agent.
type MemoryStats struct {
	AgentID     string `json:"agent_id"`
	EntryCount  int    `json:"entry_count"`
	TotalTokens int    `json:"total_tokens"`
}

// ListMemories returns all memory entries for an agent, oldest-first.
func (p *Plane) ListMemories(ctx context.Context, agentID string) ([]store.Memory, error) {
	if p.cfg.PGStore == nil {
		return nil, fmt.Errorf("control: memory store not available (no PG)")
	}
	return p.cfg.PGStore.Memory.Retrieve(ctx, agentID, 0)
}

// MemoryBrief returns the agent's memory formatted as it appears in the briefing.
func (p *Plane) MemoryBrief(ctx context.Context, agentID string) (string, error) {
	if p.cfg.PGStore == nil {
		memDir := filepath.Join(p.cfg.DataDir, "agents", agentID, "memory")
		fileStore, err := memory.NewStore(memDir, 0)
		if err != nil {
			return "", fmt.Errorf("control: no memory for agent %q: %w", agentID, err)
		}
		return fileStore.Retrieve()
	}
	mems, err := p.cfg.PGStore.Memory.Retrieve(ctx, agentID, 0)
	if err != nil {
		return "", fmt.Errorf("control: retrieve memory for %q: %w", agentID, err)
	}
	if len(mems) == 0 {
		return "(no memories)\n", nil
	}
	var parts []string
	for _, m := range mems {
		parts = append(parts, m.Content)
	}
	return strings.Join(parts, "\n---\n\n"), nil
}

// GetMemoryStats returns aggregate memory statistics for an agent.
func (p *Plane) GetMemoryStats(ctx context.Context, agentID string) (*MemoryStats, error) {
	if p.cfg.PGStore == nil {
		return nil, fmt.Errorf("control: memory store not available (no PG)")
	}
	mems, err := p.cfg.PGStore.Memory.Retrieve(ctx, agentID, 0)
	if err != nil {
		return nil, fmt.Errorf("control: retrieve memory for stats: %w", err)
	}
	tokens, _ := p.cfg.PGStore.Memory.TotalTokens(ctx, agentID)
	return &MemoryStats{
		AgentID:     agentID,
		EntryCount:  len(mems),
		TotalTokens: tokens,
	}, nil
}

// ClearMemory deletes all memory entries for an agent.
func (p *Plane) ClearMemory(ctx context.Context, agentID string) (int, error) {
	if p.cfg.PGStore == nil {
		return 0, fmt.Errorf("control: memory store not available (no PG)")
	}
	return p.cfg.PGStore.Memory.Prune(ctx, agentID, 0)
}

// WipeAllMemories deletes every memory row in the database for all agents.
func (p *Plane) WipeAllMemories(ctx context.Context) (int64, error) {
	if p.cfg.PGStore == nil {
		return 0, fmt.Errorf("control: memory store not available (no PG)")
	}
	return p.cfg.PGStore.Memory.DeleteAll(ctx)
}

// PruneMemory keeps only the most recent keepCount memories for an agent.
func (p *Plane) PruneMemory(ctx context.Context, agentID string, keepCount int) (int, error) {
	if p.cfg.PGStore == nil {
		return 0, fmt.Errorf("control: memory store not available (no PG)")
	}
	return p.cfg.PGStore.Memory.Prune(ctx, agentID, keepCount)
}

// ---------------------------------------------------------------------------
// Skill operations
// ---------------------------------------------------------------------------

// ListAgentSkills returns all skill entries (active and inactive) for an agent.
func (p *Plane) ListAgentSkills(ctx context.Context, agentID string) ([]store.SkillEntry, error) {
	if p.cfg.PGStore == nil {
		return nil, fmt.Errorf("control: skill store not available (no PG)")
	}
	return p.cfg.PGStore.Skills.All(ctx, agentID)
}

// SkillBrief returns the agent's active skills formatted as they appear in the briefing.
func (p *Plane) SkillBrief(ctx context.Context, agentID string) (string, error) {
	if p.cfg.PGStore == nil {
		return "", fmt.Errorf("control: skill store not available (no PG)")
	}
	names, err := p.cfg.PGStore.Skills.Active(ctx, agentID)
	if err != nil {
		return "", fmt.Errorf("control: fetch active skills for %q: %w", agentID, err)
	}
	if len(names) == 0 {
		return "(no active skills)\n", nil
	}
	var briefs []agent.SkillBrief
	for _, name := range names {
		if sk, ok := p.skillCatalog.Get(name); ok {
			briefs = append(briefs, agent.SkillBrief{Name: sk.Name, Description: sk.Description})
		} else {
			briefs = append(briefs, agent.SkillBrief{Name: name, Description: "(not in catalog)"})
		}
	}
	return agent.FormatSkillSnapshot(briefs), nil
}

// AcquireSkill grants a skill to an agent. The skill must exist in the catalog
// and be allowed by the agent's archetype.
func (p *Plane) AcquireSkill(ctx context.Context, agentID, skillName string) error {
	if p.cfg.PGStore == nil {
		return fmt.Errorf("control: skill store not available (no PG)")
	}
	if _, ok := p.skillCatalog.Get(skillName); !ok {
		return fmt.Errorf("control: skill %q not found in catalog", skillName)
	}
	_, agentMD, err := p.loadAgentArchetypeMD(ctx, agentID)
	if err != nil {
		return err
	}
	if !skillAllowedByAgentMD(agentMD, skillName) {
		return fmt.Errorf("control: skill %q is not allowed for this agent", skillName)
	}
	return p.cfg.PGStore.Skills.Acquire(ctx, agentID, skillName)
}

// DropSkill removes a skill from an agent.
func (p *Plane) DropSkill(ctx context.Context, agentID, skillName string) error {
	if p.cfg.PGStore == nil {
		return fmt.Errorf("control: skill store not available (no PG)")
	}
	return p.cfg.PGStore.Skills.Drop(ctx, agentID, skillName)
}

// GetCatalogSkill returns a skill definition from the catalog by name.
func (p *Plane) GetCatalogSkill(name string) (*skills.Skill, error) {
	sk, ok := p.skillCatalog.Get(name)
	if !ok {
		return nil, fmt.Errorf("control: skill %q not found in catalog", name)
	}
	return sk, nil
}

// ListCatalogSkills returns all skills loaded in the catalog.
func (p *Plane) ListCatalogSkills() []*skills.Skill {
	return p.skillCatalog.List()
}

// KnowledgeStore returns the knowledge store if PostgreSQL is configured, nil otherwise.
func (p *Plane) KnowledgeStore() store.KnowledgeStore {
	if p.cfg.PGStore == nil {
		return nil
	}
	return p.cfg.PGStore.Knowledge
}

// TaskStore returns the task store if PostgreSQL is configured, nil otherwise.
func (p *Plane) TaskStore() store.TaskStore {
	if p.cfg.PGStore == nil {
		return nil
	}
	return p.cfg.PGStore.Tasks
}

// TaskCatalog returns the loaded task template catalog.
func (p *Plane) TaskCatalog() *tasks.Catalog {
	return p.taskCatalog
}

// ScheduleStore returns the schedule store if PostgreSQL is configured, nil otherwise.
func (p *Plane) ScheduleStore() store.ScheduleStore {
	if p.cfg.PGStore == nil {
		return nil
	}
	return p.cfg.PGStore.Schedules
}

// ReminderReportStore returns the reminder report store if PostgreSQL is
// configured, nil otherwise.
func (p *Plane) ReminderReportStore() store.ReminderReportStore {
	if p.cfg.PGStore == nil || p.cfg.PGStore.ReminderReports == nil {
		return nil
	}
	return p.cfg.PGStore.ReminderReports
}

// ReminderFires exposes the scheduler-to-tool handoff of due times.
func (p *Plane) ReminderFires() *reminder.Log { return p.reminderFires }

// ReminderTZ returns the default zone reminders are interpreted in.
func (p *Plane) ReminderTZ() string { return p.cfg.ReminderTZ }

// Shutdown gracefully stops all agents, waiting for tool completions.
func (p *Plane) Shutdown(ctx context.Context) {
	p.mu.Lock()
	agents := make(map[string]*managedAgent, len(p.agents))
	for k, v := range p.agents {
		agents[k] = v
	}
	p.mu.Unlock()

	slog.Info("shutting down control plane", "agent_count", len(agents))

	var wg sync.WaitGroup
	for id, ma := range agents {
		wg.Add(1)
		go func(id string, ma *managedAgent) {
			defer wg.Done()
			stopManagedAgent(ma)
			slog.Info("agent shut down", "agent_id", id)
		}(id, ma)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		slog.Info("all agents shut down cleanly")
	case <-ctx.Done():
		slog.Warn("shutdown timed out, some agents may not have finished")
	}

	p.tokenTracker.Close()
}
