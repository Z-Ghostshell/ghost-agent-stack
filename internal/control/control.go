package control

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Z-Ghostshell/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost/internal/chat"
	"github.com/Z-Ghostshell/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost/internal/memory"
	"github.com/Z-Ghostshell/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost/internal/skills"
	"github.com/Z-Ghostshell/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost/internal/store/pgstore"
	"github.com/Z-Ghostshell/ghost/internal/tasks"
	"github.com/Z-Ghostshell/ghost/internal/toolbox"
	"github.com/Z-Ghostshell/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost/internal/usage"
	"github.com/Z-Ghostshell/ghost/internal/world"
	"github.com/Z-Ghostshell/ghost/pkg/types"
)

// Config holds control plane configuration.
type Config struct {
	DataDir      string // Ghost internal data root (/mnt/data or ./data)
	WorkspaceDir string // Agent workspace root (/mnt/workspace or ""); empty = use DataDir
	AgentsDir    string
	SkillsDir    string
	SkillsExtra  []string // optional extra catalog roots from paths.skills_extra
	TasksDir     string   // Global task templates (architect/tasks)
	WorldsDir    string
	SnippetsDir  string // DSL shared snippet templates (architect/snippets)
	BasesDir     string // DSL base archetypes for extends (architect/bases)
	World        string
	// WorldID is the YAML world_id path segment (e.g. world0) for shared Docker volumes; empty if unset.
	WorldID        string
	Agents         []config.WorldCfgAgent            // explicit agent manifest from world-config.yaml
	Toolboxes      map[string]config.WorldCfgToolbox // world-level toolbox allow-list; nil = allow all
	WorldState     map[string]string                 // initial world state KV pairs from config
	Syscalls       *config.WorldCfgSyscalls          // syscall config (action cost, etc.); nil = default cost 0
	ToolCosts      *config.WorldCfgToolCosts         // unified tool cost overrides; nil = use legacy Syscalls + hardcoded
	ToolPrivileges map[string][]string               // privilege group definitions from world-config.yaml
	CLIPolicy      *config.CLIPolicy                 // tiered CLI command policy; nil = flat cost + legacy denylist
	SharedChat     *config.WorldCfgSharedChat        // optional shared_chat.startup channels from world-config.yaml

	// ArtifactReposDir is the base directory for bare Git artifact repos
	// (e.g. /mnt/repos). Each business repo lives at {ArtifactReposDir}/{repoID}/
	// where repoID = business_slug. Multiple agents share one repo.
	// When set, the control plane initializes a GitOps helper that agents
	// use to clone/commit artifact repos. When empty, artifact repo integration is disabled.
	ArtifactReposDir string

	// PGStore is an optional PostgreSQL-backed store for agent data.
	// When non-nil, agent records, memories, and skills are persisted to Postgres.
	// When nil, the file-based backends are used (backward compatible).
	PGStore *pgstore.Store

	// PromptDebugDir, when non-empty, causes every LLM request to be dumped
	// as a JSON file under {PromptDebugDir}/{agentID}/ for offline inspection.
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

	mu     sync.RWMutex
	agents map[string]*managedAgent

	worldMu         sync.RWMutex
	worldLoaded     bool
	loadedConfigRel string
	loadedWorldName string

	schedCancel context.CancelFunc
	schedWG     sync.WaitGroup
}

type managedAgent struct {
	agent       *agent.Agent
	executor    *sandbox.Executor
	wsExecutors []sandbox.Runner
	cancel      context.CancelFunc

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

	skillDirs := make([]string, 0, 2+len(cfg.SkillsExtra))
	if strings.TrimSpace(cfg.SkillsDir) != "" {
		skillDirs = append(skillDirs, cfg.SkillsDir)
	}
	skillDirs = append(skillDirs, cfg.SkillsExtra...)
	if cfg.WorldsDir != "" && cfg.World != "" {
		skillDirs = append(skillDirs, filepath.Join(cfg.WorldsDir, cfg.World, "skills"))
	}
	catalog, err := skills.LoadCatalog(skillDirs...)
	if err != nil {
		return nil, fmt.Errorf("control: load skill catalog: %w", err)
	}
	slog.Info("skill catalog loaded", "roots", skillDirs, "skills", len(catalog.List()))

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
		cfg:            cfg,
		llmRegistry:    llmReg,
		tokenTracker:   tracker,
		skillCatalog:   catalog,
		taskCatalog:    taskCat,
		templateEngine: te,
		eventStore:     evStore,
		eventEmitter:   evEmitter,
		ctx:            ctx,
		agents:         make(map[string]*managedAgent),
	}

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
	sc := p.cfg.SharedChat
	if sc == nil || len(sc.Startup) == 0 {
		return
	}
	ctx := context.Background()
	for _, entry := range sc.Startup {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			slog.Warn("shared_chat.startup: empty name, skipping")
			continue
		}
		creator := strings.TrimSpace(entry.CreatorID)
		if creator == "" {
			slog.Warn("shared_chat.startup: missing creator_id, skipping", "channel", name)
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
			slog.Warn("shared_chat.startup: create channel failed", "channel", name, "error", err)
			continue
		}
		slog.Info("shared_chat.startup: channel ready", "channel", name, "creator", creator, "extra_members", len(members))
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

// RestoreAgent looks up an agent by ID in the persistent store and creates it
// in the control plane if found. Returns true if the agent is now running
// (either freshly restored or already present). Returns false if the agent
// cannot be found in the store or restoration fails.
func (p *Plane) RestoreAgent(ctx context.Context, id string) bool {
	if _, exists := p.GetAgent(id); exists {
		return true
	}
	if p.cfg.PGStore == nil {
		return false
	}

	rec, err := p.cfg.PGStore.Agents.Get(ctx, id)
	if err != nil || rec == nil {
		return false
	}

	cfg := types.AgentConfig{
		ID:        rec.ID,
		Name:      rec.Name,
		Archetype: rec.Archetype,
		TeamID:    rec.TeamID,
		Kind:      types.AgentKind(rec.Kind),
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
		p.mu.Unlock()
		return ma.agent, nil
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
	p.applyAgentMD(mdFiles, &cfg)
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
		}
		if existing, _ := p.cfg.PGStore.Agents.Get(ctx, cfg.ID); existing != nil {
			_ = p.cfg.PGStore.Agents.UpdateStatus(ctx, cfg.ID, desiredStatus)
		} else {
			if err := p.cfg.PGStore.Agents.Create(ctx, rec); err != nil {
				slog.Warn("failed to persist agent record", "agent_id", cfg.ID, "error", err)
			}
		}
	}

	defaultSkills := config.ParseAgentMD(mdFiles.Config).DefaultSkills

	var skillState skills.StateProvider
	if p.cfg.PGStore != nil {
		pgSS, ssErr := skills.LoadPGState(cfg.ID, p.cfg.PGStore.Skills, defaultSkills)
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

	if len(defaultSkills) > 0 {
		for _, name := range defaultSkills {
			if err := skillState.Acquire(name); err != nil {
				if err2 := skillState.Activate(name); err2 != nil {
					slog.Warn("skill bootstrap failed", "agent_id", cfg.ID, "skill", name, "acquire_err", err, "activate_err", err2)
				}
			}
		}
		slog.Info("bootstrapped default skills", "agent_id", cfg.ID, "skills", defaultSkills)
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

	a := agent.New(cfg, agent.Deps{
		ConfigLoader:       configLoader,
		LLMProvider:        provider,
		ToolRegistry:       toolReg,
		Memory:             mem,
		TokenTracker:       p.tokenTracker,
		SkillCatalog:       p.skillCatalog,
		SkillState:         skillState,
		EventEmitter:       p.eventEmitter,
		World:              wctx,
		KnowledgeFetcher:   knowledgeFetcher,
		TaskSummaryFetcher: taskSummaryFetcher,
		WhisperProvider:    whisperProvider,
		PromptDebugDir:     p.cfg.PromptDebugDir,
	})

	agentCtx, agentCancel := context.WithCancel(p.ctx)

	ma := &managedAgent{
		agent:                   a,
		executor:                executor,
		wsExecutors:             wsExecutors,
		cancel:                  agentCancel,
		toolAccess:              toolAccess,
		devtoolsRemote:          devRX,
		baseDevtoolsEnv:         maps.Clone(baseDevtools),
		persistentDevtoolsEnv:   make(map[string]string),
		runtimePatchDevtoolsEnv: make(map[string]string),
	}
	p.mu.Lock()
	if ma2, exists := p.agents[cfg.ID]; exists {
		p.mu.Unlock()
		abortUnregisteredCreateAgent(ma)
		return ma2.agent, nil
	}
	p.agents[cfg.ID] = ma
	p.mu.Unlock()

	if err := p.applyStoredSecretsToManagedAgent(ma, cfg.ID); err != nil {
		slog.Warn("agent stored secrets load failed", "agent_id", cfg.ID, "error", err)
	}
	ma.rebuildDevtoolsEnv()

	// Hot-reload: when config.md (or any config) changes, rebuild built-in tools and replace registry.
	// Toolbox and skill toolbox tools are not updated until agent restart.
	// Capture wsClient/devtoolsRunner so hot-reload preserves the remote connection.
	configLoader.OnChange(func(md *config.MDFiles) {
		tm := config.ParseToolsMD(md.Config)
		newReg := tools.NewRegistry()
		newReg.SetKnownBuiltinTools(ghostKnownBuiltinToolNames)
		if p.cfg.ToolCosts != nil {
			newReg.SetCostConfig(&toolCostResolver{cfg: p.cfg.ToolCosts})
		} else if p.cfg.Syscalls != nil {
			newReg.SetSyscallConfig(&syscallConfigResolver{cfg: p.cfg.Syscalls})
		}
		p.registerBuiltinTools(newReg, tm, executor, cfg, cfg.ID, skillState, wsClient, devtoolsRunner)
		a.SetToolRegistry(newReg)
		slog.Info("tools hot-reloaded from config", "agent_id", cfg.ID)
	})

	go func() {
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

// resolveArchetypeDir returns the filesystem path for an archetype's config.
// It checks agents/<archetype> first (persistent agents), then falls back to
// worlds/<world>/archetype/<archetype> (archetype templates that are never
// auto-loaded).
func (p *Plane) resolveArchetypeDir(archetype string) string {
	direct := filepath.Join(p.cfg.AgentsDir, archetype)
	if info, err := os.Stat(direct); err == nil && info.IsDir() {
		return direct
	}
	if p.cfg.WorldsDir != "" && p.cfg.World != "" {
		candidate := filepath.Join(p.cfg.WorldsDir, p.cfg.World, "archetype", archetype)
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
	}
	return direct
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
func (p *Plane) applyAgentMD(md *config.MDFiles, cfg *types.AgentConfig) {
	parsed := config.ParseAgentMD(md.Config)

	if cfg.LLMProvider == "" {
		cfg.LLMProvider = parsed.Provider
	}
	if cfg.LLMProvider == "" {
		cfg.LLMProvider = "gemini"
	}
	if cfg.LLMModel == "" {
		cfg.LLMModel = parsed.Model
	}
	if cfg.WhisperModel == "" && parsed.WhisperModel != "" {
		cfg.WhisperModel = parsed.WhisperModel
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

// PromptDebugDir is the directory where LLM prompt JSON is written (matches agents); may be empty if disabled.
func (p *Plane) PromptDebugDir() string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(p.cfg.PromptDebugDir)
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
func (p *Plane) registerBuiltinTools(reg *tools.Registry, tm config.ToolsMD, executor *sandbox.Executor, cfg types.AgentConfig, agentID string, skillState skills.StateProvider, wsClient *toolbox.RemoteWorkspaceClient, devtoolsRunner sandbox.Runner) {
	skCtx := &tools.SkillContext{
		Catalog: p.skillCatalog,
		State:   skillState,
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
			result, err := toolbox.Load(source, filter, devtoolsRemoteAgentID(p.cfg.WorldID, agentID))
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
	registerFetch := func() {
		if requireRemote {
			reg.Register(tools.NewUnavailableTool("tool.fetch", "Make an HTTP request", devtoolsUnavailableMsg, tools.NewFetchTool(nil).Spec()))
		} else {
			reg.Register(tools.NewFetchTool(cliRunner))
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
		case "tool.fetch":
			registerFetch()
		case "tool.python":
			registerPython()
		case "tool.google_search":
			reg.Register(tools.NewGoogleSearchTool())
		case "workspace.read":
			registerWSRead()
		case "workspace.write":
			registerWSWrite()
		case "channel":
			tools.RegisterChannelTools(reg)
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
	"tool.cli", "tool.browser", "tool.fetch", "tool.python", "tool.google_search",
	"workspace.read", "workspace.write",
	"channel",
	"syscall.ask", "syscall.broadcast",
	"syscall.state.read", "syscall.state.write",
	"syscall.reflect",
	"syscall.agent.list", "syscall.agent.stop", "syscall.agent.start",
	"syscall.agent.create", "syscall.agent.inspect",
	"syscall.resource.usage",
	"syscall.task.create", "syscall.task.createself", "syscall.task.list", "syscall.task.get", "syscall.task.brief", "syscall.task.update", "syscall.task.updateself",
	"syscall.knowledge.list", "syscall.knowledge.read", "syscall.knowledge.write", "syscall.knowledge.delete", "syscall.knowledge.create", "syscall.knowledge.grant",
	"syscall.chat.create", "syscall.chat.send", "syscall.chat.invite", "syscall.chat.remove", "syscall.chat.list", "syscall.chat.history",
	"schedule.at", "schedule.cron", "schedule.list", "schedule.cancel",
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
	tm := config.ParseToolsMD(md.Config)
	agentMD := config.ParseAgentMD(md.Config)
	reg := tools.NewRegistry()
	reg.SetKnownBuiltinTools(ghostKnownBuiltinToolNames)
	if p.cfg.ToolCosts != nil {
		reg.SetCostConfig(&toolCostResolver{cfg: p.cfg.ToolCosts})
	} else if p.cfg.Syscalls != nil {
		reg.SetSyscallConfig(&syscallConfigResolver{cfg: p.cfg.Syscalls})
	}
	var wsExecutors []sandbox.Runner

	agentID := cfg.ID

	// Determine whether tool access is active (agent.md has a ## Tool Access section).
	var toolAccess *config.ToolAccess
	useToolAccess := agentMD.HasToolAccess

	if useToolAccess {
		toolAccess = config.ResolveToolAccess(p.cfg.ToolPrivileges, agentMD.PrivilegeGroups, agentMD.OverrideTools)

		var accessible []string
		for _, name := range allKnownBuiltinTools {
			if toolAccess.CanAccess(name) {
				accessible = append(accessible, name)
			}
		}
		tm.Tools = accessible
		slog.Info("tool access active",
			"agent_id", agentID,
			"groups", agentMD.PrivilegeGroups,
			"overrides", agentMD.OverrideTools,
			"accessible_count", len(accessible))
	}

	// Resolve remote devtools for workspace.read/write and cli/browser isolation.
	wsClient, devtoolsRunner := p.probeDevtools(agentID, cfg.WorkspaceDir)

	p.registerBuiltinTools(reg, tm, executor, cfg, agentID, skillState, wsClient, devtoolsRunner)

	// Determine toolbox source: agent.md when tool access is active, otherwise tools.md.
	toolboxRefs := tm.Toolbox
	if useToolAccess && len(agentMD.Toolbox) > 0 {
		toolboxRefs = agentMD.Toolbox
	}

	if len(tm.AllTools()) == 0 && len(toolboxRefs) == 0 {
		return reg, nil, toolAccess, wsClient, devtoolsRunner
	}

	for _, ref := range toolboxRefs {
		tbName, err := toolbox.PeekName(ref.Source)
		if err != nil {
			slog.Warn("failed to read toolbox manifest", "source", ref.Source, "agent_id", cfg.ID, "error", err)
			continue
		}
		if !p.toolboxAllowed(tbName) {
			slog.Warn("toolbox disabled by world config, skipping", "toolbox", tbName, "agent_id", cfg.ID)
			continue
		}
		result, err := toolbox.Load(ref.Source, ref.Tools, cfg.ID)
		if err != nil {
			slog.Warn("failed to load toolbox", "source", ref.Source, "agent_id", cfg.ID, "error", err)
			continue
		}
		for _, wt := range result.Tools {
			reg.Register(wt)
		}
		wsExecutors = append(wsExecutors, result.Executor)
		slog.Info("toolbox loaded", "source", ref.Source, "agent_id", cfg.ID, "tools", len(result.Tools))
	}

	// Load toolbox tools for active skills.
	for _, name := range skillState.Active() {
		sk, ok := p.skillCatalog.Get(name)
		if !ok || sk.Toolbox == nil || sk.Toolbox.Source == "" {
			continue
		}
		tbName, err := toolbox.PeekName(sk.Toolbox.Source)
		if err != nil {
			slog.Warn("failed to read skill toolbox manifest", "skill", name, "source", sk.Toolbox.Source, "agent_id", cfg.ID, "error", err)
			continue
		}
		if !p.toolboxAllowed(tbName) {
			slog.Warn("toolbox disabled by world config, skipping skill toolbox",
				"toolbox", tbName, "skill", name, "agent_id", cfg.ID)
			continue
		}
		result, err := toolbox.Load(sk.Toolbox.Source, sk.Toolbox.Tools, cfg.ID)
		if err != nil {
			slog.Warn("failed to load skill toolbox", "skill", name, "source", sk.Toolbox.Source, "agent_id", cfg.ID, "error", err)
			continue
		}
		for _, wt := range result.Tools {
			reg.Register(wt)
		}
		wsExecutors = append(wsExecutors, result.Executor)
		slog.Info("skill toolbox loaded", "skill", name, "agent_id", cfg.ID, "tools", len(result.Tools))
	}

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
					Provider:  a.Config.LLMProvider,
					Model:     a.Config.LLMModel,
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

func (p *Plane) buildChatContext(agentID string) *tools.ChatContext {
	return &tools.ChatContext{
		AgentID: agentID,
		CreateChannel: func(ctx context.Context, name, creatorID string, opts chat.CreateOpts) error {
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
		InviteToChannel: func(ctx context.Context, channel, inviterID, agentID string) error {
			return p.chatHub.InviteToChannel(ctx, channel, inviterID, agentID)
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

	a.Send(&agent.Envelope{
		AgentID: agentID,
		Message: types.Message{
			Role:      "user",
			Content:   message,
			Timestamp: time.Now(),
		},
	})

	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case env := <-sub:
			if env.Done {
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
	ma.executor.Shutdown()
	for _, ws := range ma.wsExecutors {
		ws.Shutdown()
	}
	for _, st := range ma.skillTools {
		if st != nil {
			st.executor.Shutdown()
		}
	}
	ma.cancel()
}

// StopAgent logs an agent out of the world. The agent's goroutine and
// executors are stopped, but its data directory (memory, skills) is
// preserved. The same agent ID can be re-created later to resume.
func (p *Plane) StopAgent(id string) error {
	p.mu.Lock()
	ma, ok := p.agents[id]
	if !ok {
		p.mu.Unlock()
		return fmt.Errorf("control: agent %q not found", id)
	}
	delete(p.agents, id)
	p.mu.Unlock()

	ma.agent.Stop()
	ma.executor.Shutdown()
	for _, ws := range ma.wsExecutors {
		ws.Shutdown()
	}
	for _, st := range ma.skillTools {
		st.executor.Shutdown()
	}
	ma.cancel()

	if p.cfg.PGStore != nil {
		if err := p.cfg.PGStore.Agents.UpdateStatus(context.Background(), id, "stopped"); err != nil {
			slog.Warn("failed to update agent status in store", "agent_id", id, "error", err)
		}
	}

	slog.Info("agent stopped", "agent_id", id)
	return nil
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
	p.mu.Lock()
	ma, inMemory := p.agents[id]
	if inMemory {
		delete(p.agents, id)
	}
	p.mu.Unlock()

	if inMemory {
		ma.agent.Stop()
		ma.executor.Shutdown()
		for _, ws := range ma.wsExecutors {
			ws.Shutdown()
		}
		for _, st := range ma.skillTools {
			st.executor.Shutdown()
		}
		ma.cancel()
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
// Each line includes [read] or [read/write] from HasPermission(..., "write").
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
		access := "read"
		if ok, err := ks.HasPermission(ctx, k.ID, agentID, "write"); err == nil && ok {
			access = "read/write"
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

// AcquireSkill grants a skill to an agent. The skill must exist in the catalog.
func (p *Plane) AcquireSkill(ctx context.Context, agentID, skillName string) error {
	if p.cfg.PGStore == nil {
		return fmt.Errorf("control: skill store not available (no PG)")
	}
	if _, ok := p.skillCatalog.Get(skillName); !ok {
		return fmt.Errorf("control: skill %q not found in catalog", skillName)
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
			ma.agent.Stop()
			ma.executor.Shutdown()
			for _, ws := range ma.wsExecutors {
				ws.Shutdown()
			}
			for _, st := range ma.skillTools {
				st.executor.Shutdown()
			}
			ma.cancel()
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
