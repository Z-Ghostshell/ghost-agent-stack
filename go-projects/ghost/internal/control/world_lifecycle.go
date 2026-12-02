package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/scheduler"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/skills"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store/pgstore"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tasks"
)

var (
	// ErrWorldAlreadyLoaded is returned when LoadWorld is called while a world is active.
	ErrWorldAlreadyLoaded = errors.New("control: world already loaded")
	// ErrNoWorldLoaded is returned when UnloadWorld is called with no active world.
	ErrNoWorldLoaded = errors.New("control: no world loaded")
)

// WorldLoaded reports whether a world has been booted (boot-time or via admin API).
func (p *Plane) WorldLoaded() bool {
	p.worldMu.RLock()
	defer p.worldMu.RUnlock()
	return p.worldLoaded
}

// WorldRuntimeInfo returns loaded flag and metadata for admin status.
func (p *Plane) WorldRuntimeInfo() (loaded bool, configRel, worldName string) {
	p.worldMu.RLock()
	defer p.worldMu.RUnlock()
	return p.worldLoaded, p.loadedConfigRel, p.loadedWorldName
}

// MarkWorldRuntimeAfterBoot marks the plane as having an active world after BootWorld
// (used by cmd/ghost when loading a config file at startup).
func (p *Plane) MarkWorldRuntimeAfterBoot(configRel, worldName string) {
	p.worldMu.Lock()
	defer p.worldMu.Unlock()
	p.worldLoaded = true
	p.loadedConfigRel = configRel
	p.loadedWorldName = worldName
}

// StartScheduler starts the PG schedule poller if a schedule store is available.
func (p *Plane) StartScheduler(ctx context.Context) {
	p.worldMu.Lock()
	defer p.worldMu.Unlock()
	p.startSchedulerLocked(ctx)
}

func (p *Plane) startSchedulerLocked(ctx context.Context) {
	if p.ScheduleStore() == nil {
		return
	}
	if p.schedCancel != nil {
		return
	}
	schedCtx, cancel := context.WithCancel(ctx)
	p.schedCancel = cancel
	p.schedWG.Add(1)
	go func() {
		defer p.schedWG.Done()
		sched := scheduler.New(p.ScheduleStore(), p, p.EventEmitter(), 5*time.Second).
			WithReminderLog(p.reminderFires)
		if err := sched.Run(schedCtx); err != nil {
			slog.Error("scheduler exited with error", "error", err)
		}
	}()
}

// StopScheduler stops the schedule poller goroutine.
func (p *Plane) StopScheduler() {
	p.worldMu.Lock()
	defer p.worldMu.Unlock()
	p.stopSchedulerLocked()
}

func (p *Plane) stopSchedulerLocked() {
	if p.schedCancel != nil {
		p.schedCancel()
		p.schedWG.Wait()
		p.schedCancel = nil
	}
}

func (p *Plane) listAgentIDsSnapshot() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	ids := make([]string, 0, len(p.agents))
	for id := range p.agents {
		ids = append(ids, id)
	}
	return ids
}

// applyRuntimeConfig replaces cfg and reloads skill/task catalogs and templates.
func (p *Plane) applyRuntimeConfig(cfg Config) error {
	cfg.PGStore = p.cfg.PGStore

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
		return fmt.Errorf("control: load skill catalog: %w", err)
	}

	taskDirs := []string{cfg.TasksDir}
	if cfg.WorldsDir != "" && cfg.World != "" {
		taskDirs = append(taskDirs, filepath.Join(cfg.WorldsDir, cfg.World, "tasks"))
	}
	taskCat, err := tasks.LoadCatalog(taskDirs...)
	if err != nil {
		return fmt.Errorf("control: load task catalog: %w", err)
	}

	te := config.NewTemplateEngine(cfg.SnippetsDir, cfg.BasesDir)
	if err := taskCat.ExpandBodies(te.ExpandText); err != nil {
		return fmt.Errorf("control: expand task templates: %w", err)
	}

	p.mu.Lock()
	p.cfg = cfg
	p.skillCatalog = catalog
	p.taskCatalog = taskCat
	p.templateEngine = te
	p.mu.Unlock()

	slog.Info("runtime config applied", "world", cfg.World, "skills", len(catalog.List()), "task_templates", len(taskCat.List()))
	return nil
}

// LoadWorld applies runtime config, boots the world, restores dynamic agents, and starts the scheduler.
func (p *Plane) LoadWorld(ctx context.Context, cfg Config, configRel, worldName string) error {
	p.worldMu.Lock()
	defer p.worldMu.Unlock()
	if p.worldLoaded {
		return ErrWorldAlreadyLoaded
	}
	backupCfg := p.cfg
	if err := p.applyRuntimeConfig(cfg); err != nil {
		return err
	}
	p.loadGlobalLLMFromDB(ctx)
	if err := p.BootWorld(); err != nil {
		if err2 := p.applyRuntimeConfig(backupCfg); err2 != nil {
			slog.Error("failed to restore config after BootWorld error", "boot_err", err, "restore_err", err2)
		}
		return err
	}
	if err := p.BootFromStore(ctx); err != nil {
		slog.Warn("BootFromStore after load failed", "error", err)
	}
	p.startSchedulerLocked(ctx)
	p.worldLoaded = true
	p.loadedConfigRel = configRel
	p.loadedWorldName = worldName
	return nil
}

// PGStore returns the PostgreSQL store from config (for admin world load).
func (p *Plane) PGStore() *pgstore.Store {
	return p.cfg.PGStore
}

// SharedDirs returns workspace shared directory mapping.
func (p *Plane) SharedDirs() map[string]string {
	return p.cfg.SharedDirs
}

// RequireRemoteDevtools returns whether remote devtools is required.
func (p *Plane) RequireRemoteDevtools() bool {
	return p.cfg.RequireRemoteDevtools
}

// SecretsMasterKey returns the secrets encryption key material.
func (p *Plane) SecretsMasterKey() string {
	return p.cfg.SecretsMasterKey
}

// SecretsMasterKeyPrevious returns prior SESSION_SECRET values for rotation fallback.
func (p *Plane) SecretsMasterKeyPrevious() []string {
	return p.cfg.SecretsMasterKeyPrevious
}

// UnloadWorld stops the scheduler, stops all agents, clears the chat hub, and resets to idle config.
func (p *Plane) UnloadWorld(ctx context.Context) error {
	p.worldMu.Lock()
	defer p.worldMu.Unlock()
	if !p.worldLoaded {
		return ErrNoWorldLoaded
	}
	p.stopSchedulerLocked()
	ids := p.listAgentIDsSnapshot()
	for _, id := range ids {
		if err := p.StopAgent(id); err != nil {
			slog.Warn("stop agent during unload", "agent_id", id, "error", err)
		}
	}
	p.chatHub.Clear()
	p.worldState = nil
	p.worldConfig = nil

	idleWC := config.IdleWorldCfg()
	config.ApplyEnvOverrides(&idleWC)
	config.ApplyWorldIDStoragePaths(&idleWC)
	idleCfg := ConfigFromWorldCfg(&idleWC, p.cfg.PGStore, p.cfg.SharedDirs, p.cfg.RequireRemoteDevtools, p.cfg.SecretsMasterKey, p.cfg.SecretsMasterKeyPrevious)
	if err := p.applyRuntimeConfig(idleCfg); err != nil {
		p.worldLoaded = false
		p.loadedConfigRel = ""
		p.loadedWorldName = ""
		return err
	}
	p.loadGlobalLLMFromDB(ctx)
	p.worldLoaded = false
	p.loadedConfigRel = ""
	p.loadedWorldName = ""
	return nil
}
