package control

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func (p *Plane) worldIDForLLMGlobal() string {
	return p.cfg.World
}

// loadGlobalLLMFromDB sets the in-memory global patch from PostgreSQL for the current cfg.World.
func (p *Plane) loadGlobalLLMFromDB(ctx context.Context) {
	if p.cfg.PGStore == nil || p.cfg.PGStore.WorldLLMGlobal == nil {
		return
	}
	wid := p.worldIDForLLMGlobal()
	raw, err := p.cfg.PGStore.WorldLLMGlobal.Get(ctx, wid)
	if err != nil {
		slog.Warn("load global LLM override from DB failed", "world_id", wid, "error", err)
		return
	}
	if len(raw) == 0 {
		p.globalModelOverride.Store(nil)
		return
	}
	var m agent.ModelOverride
	if err := json.Unmarshal(raw, &m); err != nil {
		slog.Warn("parse global LLM patch from DB failed", "world_id", wid, "error", err)
		return
	}
	if m.Provider == "" && m.Model == "" && m.WhisperModel == "" {
		p.globalModelOverride.Store(nil)
		return
	}
	p.globalModelOverride.Store(&m)
}

func (p *Plane) persistGlobalLLMPatch(ctx context.Context, merged *agent.ModelOverride) error {
	if p.cfg.PGStore == nil || p.cfg.PGStore.WorldLLMGlobal == nil {
		return nil
	}
	wid := p.worldIDForLLMGlobal()
	if merged == nil || (merged.Provider == "" && merged.Model == "" && merged.WhisperModel == "") {
		return p.cfg.PGStore.WorldLLMGlobal.Delete(ctx, wid)
	}
	b, err := json.Marshal(merged)
	if err != nil {
		return fmt.Errorf("control: marshal global LLM patch: %w", err)
	}
	if err := p.cfg.PGStore.WorldLLMGlobal.Upsert(ctx, wid, b); err != nil {
		return fmt.Errorf("control: persist global LLM patch: %w", err)
	}
	return nil
}

func modelOverrideFromConfigOverrides(m map[string]any) (*agent.ModelOverride, error) {
	if m == nil {
		return nil, nil
	}
	raw, ok := m[store.ConfigOverrideLLMModelOverrideKey]
	if !ok || raw == nil {
		return nil, nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var o agent.ModelOverride
	if err := json.Unmarshal(b, &o); err != nil {
		return nil, err
	}
	if o.Provider == "" && o.Model == "" && o.WhisperModel == "" {
		return nil, nil
	}
	return &o, nil
}

func (p *Plane) loadTypesConfigFromAgentRecord(ctx context.Context, rec *store.Agent) (types.AgentConfig, error) {
	cfg := types.AgentConfig{
		ID:        rec.ID,
		Name:      rec.Name,
		Archetype: rec.Archetype,
		TeamID:    rec.TeamID,
		Kind:      types.AgentKind(rec.Kind),
	}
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
	cl, err := config.NewLoader(cfg.ConfigDir, config.WithTemplateEngine(p.templateEngine))
	if err != nil {
		return types.AgentConfig{}, fmt.Errorf("control: config loader for LLM persist: %w", err)
	}
	md := cl.Get()
	if err := p.applyAgentMD(md, &cfg); err != nil {
		return types.AgentConfig{}, fmt.Errorf("control: agent %q: %w", cfg.ID, err)
	}
	applyDefaultSandboxLimits(&cfg)
	return cfg, nil
}

func (p *Plane) getManagedAgent(agentID string) (*managedAgent, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	ma, ok := p.agents[agentID]
	return ma, ok
}

func (p *Plane) persistAgentLLMOverride(ctx context.Context, agentID string, merged *agent.ModelOverride) error {
	rec, err := p.cfg.PGStore.Agents.Get(ctx, agentID)
	if err != nil {
		return fmt.Errorf("control: load agent for LLM persist: %w", err)
	}
	if rec == nil {
		return fmt.Errorf("control: agent %q not found", agentID)
	}
	if rec.ConfigOverrides == nil {
		rec.ConfigOverrides = map[string]any{}
	}
	if merged == nil {
		delete(rec.ConfigOverrides, store.ConfigOverrideLLMModelOverrideKey)
	} else {
		b, err := json.Marshal(merged)
		if err != nil {
			return fmt.Errorf("control: marshal llm_model_override: %w", err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			return fmt.Errorf("control: llm_model_override to map: %w", err)
		}
		rec.ConfigOverrides[store.ConfigOverrideLLMModelOverrideKey] = m
	}
	if err := p.cfg.PGStore.Agents.Update(ctx, rec); err != nil {
		return fmt.Errorf("control: persist agent LLM override: %w", err)
	}
	return nil
}

// effectiveStoredOrBase returns the effective triple when the agent is not running:
// full stored override if present, else config+global base.
func effectiveStoredOrBase(cfg types.AgentConfig, global *agent.ModelOverride, stored *agent.ModelOverride) agent.ModelOverride {
	if stored != nil {
		return *stored
	}
	return agent.EffectiveBaseFromConfig(cfg, global)
}

func baseModelFromConfig(cfg types.AgentConfig) agent.ModelOverride {
	return agent.ModelOverride{
		Provider:     cfg.LLMProvider,
		Model:        cfg.LLMModel,
		WhisperModel: cfg.WhisperModel,
	}
}

// applyStoredLLMOverrideFromDB applies persisted llm_model_override after the agent is registered.
func (p *Plane) applyStoredLLMOverrideFromDB(ctx context.Context, ma *managedAgent, rec *store.Agent) {
	stored, err := modelOverrideFromConfigOverrides(rec.ConfigOverrides)
	if err != nil {
		slog.Warn("parse stored LLM override", "agent_id", rec.ID, "error", err)
		return
	}
	if stored == nil {
		return
	}
	ma.agent.ResetModelOverride()
	ma.agent.ApplyModelOverride(*stored)
}

// patchAgentModelMemoryOnly updates only in-memory state (no PostgreSQL).
func (p *Plane) patchAgentModelMemoryOnly(agentID string, o agent.ModelOverride) error {
	ma, ok := p.getManagedAgent(agentID)
	if !ok {
		return fmt.Errorf("control: agent %q not found", agentID)
	}
	if o.Provider != "" {
		if _, err := p.llmRegistry.Get(o.Provider); err != nil {
			return fmt.Errorf("control: unknown provider %q", o.Provider)
		}
	}
	ma.agent.ApplyModelOverride(o)
	return nil
}

// PatchAgentModel updates the DB first when PG is configured, then syncs an in-memory agent if present.
func (p *Plane) PatchAgentModel(agentID string, o agent.ModelOverride) error {
	ctx := context.Background()
	if p.cfg.PGStore == nil {
		return p.patchAgentModelMemoryOnly(agentID, o)
	}
	rec, err := p.cfg.PGStore.Agents.Get(ctx, agentID)
	if err != nil {
		return fmt.Errorf("control: lookup agent %q: %w", agentID, err)
	}
	if rec == nil {
		return fmt.Errorf("control: agent %q not found", agentID)
	}
	if o.Provider != "" {
		if _, err := p.llmRegistry.Get(o.Provider); err != nil {
			return fmt.Errorf("control: unknown provider %q", o.Provider)
		}
	}
	cfg, err := p.loadTypesConfigFromAgentRecord(ctx, rec)
	if err != nil {
		return err
	}
	g := p.globalModelOverride.Load()
	base := agent.EffectiveBaseFromConfig(cfg, g)
	var cur *agent.ModelOverride
	if ma, ok := p.getManagedAgent(agentID); ok {
		cur = ma.agent.ModelOverrideSnapshot()
	} else {
		cur, err = modelOverrideFromConfigOverrides(rec.ConfigOverrides)
		if err != nil {
			return fmt.Errorf("control: parse stored LLM override: %w", err)
		}
	}
	merged := agent.MergeModelOverrideLayers(base, cur, o)
	if err := p.persistAgentLLMOverride(ctx, agentID, &merged); err != nil {
		return err
	}
	if ma, ok := p.getManagedAgent(agentID); ok {
		ma.agent.ResetModelOverride()
		ma.agent.ApplyModelOverride(merged)
	}
	return nil
}

func (p *Plane) resetAgentModelMemoryOnly(agentID string) error {
	ma, ok := p.getManagedAgent(agentID)
	if !ok {
		return fmt.Errorf("control: agent %q not found", agentID)
	}
	ma.agent.ResetModelOverride()
	return nil
}

// ResetAgentModel clears persisted override in DB when PG is configured, then in-memory if present.
func (p *Plane) ResetAgentModel(agentID string) error {
	ctx := context.Background()
	if p.cfg.PGStore == nil {
		return p.resetAgentModelMemoryOnly(agentID)
	}
	rec, err := p.cfg.PGStore.Agents.Get(ctx, agentID)
	if err != nil {
		return fmt.Errorf("control: lookup agent %q: %w", agentID, err)
	}
	if rec == nil {
		return fmt.Errorf("control: agent %q not found", agentID)
	}
	if err := p.persistAgentLLMOverride(ctx, agentID, nil); err != nil {
		return err
	}
	if ma, ok := p.getManagedAgent(agentID); ok {
		ma.agent.ResetModelOverride()
	}
	return nil
}

// PatchGlobalModel merges a global patch; persists to DB first when PG is configured.
func (p *Plane) PatchGlobalModel(o agent.ModelOverride) error {
	if o.Provider == "" && o.Model == "" && o.WhisperModel == "" {
		return fmt.Errorf("control: at least one of provider, model, or whisper_model must be set")
	}
	if o.Provider != "" {
		if _, err := p.llmRegistry.Get(o.Provider); err != nil {
			return fmt.Errorf("control: unknown provider %q", o.Provider)
		}
	}
	ctx := context.Background()
	var cur *agent.ModelOverride
	if p.cfg.PGStore != nil {
		raw, err := p.cfg.PGStore.WorldLLMGlobal.Get(ctx, p.worldIDForLLMGlobal())
		if err != nil {
			return fmt.Errorf("control: load global LLM from DB: %w", err)
		}
		if len(raw) > 0 {
			var m agent.ModelOverride
			if err := json.Unmarshal(raw, &m); err != nil {
				return fmt.Errorf("control: parse global LLM from DB: %w", err)
			}
			cur = &m
		}
	} else {
		cur = p.globalModelOverride.Load()
	}
	merged := agent.MergeGlobalPatch(cur, o)
	if p.cfg.PGStore != nil {
		if err := p.persistGlobalLLMPatch(ctx, &merged); err != nil {
			return err
		}
	}
	p.globalModelOverride.Store(&merged)
	slog.Info("global model override applied", "provider", merged.Provider, "model", merged.Model, "whisper_model", merged.WhisperModel)
	return nil
}

// ResetGlobalModel clears the global patch in DB and memory.
func (p *Plane) ResetGlobalModel() error {
	ctx := context.Background()
	if p.cfg.PGStore != nil {
		if err := p.cfg.PGStore.WorldLLMGlobal.Delete(ctx, p.worldIDForLLMGlobal()); err != nil {
			return fmt.Errorf("control: reset global LLM in DB: %w", err)
		}
	}
	p.globalModelOverride.Store(nil)
	slog.Info("global model override reset")
	return nil
}

// AgentModelInfo returns effective/base model info for a running agent or from the DB row when PG is configured.
func (p *Plane) AgentModelInfo(agentID string) (effective, base agent.ModelOverride, hasOverride bool, global *agent.ModelOverride, err error) {
	ctx := context.Background()
	global = p.globalModelOverride.Load()
	if ma, ok := p.getManagedAgent(agentID); ok {
		base = ma.agent.BaseModelConfig()
		override := ma.agent.ModelOverrideSnapshot()
		hasOverride = override != nil
		effective = agent.ModelOverride{
			Provider:     ma.agent.EffectiveLLMProvider(),
			Model:        ma.agent.EffectiveLLMModel(),
			WhisperModel: ma.agent.EffectiveWhisperModel(),
		}
		return effective, base, hasOverride, global, nil
	}
	if p.cfg.PGStore == nil {
		return agent.ModelOverride{}, agent.ModelOverride{}, false, global, fmt.Errorf("control: agent %q not found", agentID)
	}
	rec, err := p.cfg.PGStore.Agents.Get(ctx, agentID)
	if err != nil {
		return agent.ModelOverride{}, agent.ModelOverride{}, false, global, fmt.Errorf("control: lookup agent %q: %w", agentID, err)
	}
	if rec == nil {
		return agent.ModelOverride{}, agent.ModelOverride{}, false, global, fmt.Errorf("control: agent %q not found", agentID)
	}
	cfg, err := p.loadTypesConfigFromAgentRecord(ctx, rec)
	if err != nil {
		return agent.ModelOverride{}, agent.ModelOverride{}, false, global, err
	}
	stored, err := modelOverrideFromConfigOverrides(rec.ConfigOverrides)
	if err != nil {
		return agent.ModelOverride{}, agent.ModelOverride{}, false, global, fmt.Errorf("control: parse stored LLM override: %w", err)
	}
	base = baseModelFromConfig(cfg)
	hasOverride = stored != nil
	effective = effectiveStoredOrBase(cfg, global, stored)
	return effective, base, hasOverride, global, nil
}
