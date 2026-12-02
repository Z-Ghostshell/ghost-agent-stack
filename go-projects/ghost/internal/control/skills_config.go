package control

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/skills"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const agentConfigCollection = "__agent_config"

// AgentSkillsUnsatisfiable describes a pickable skill whose tool deps are missing.
type AgentSkillsUnsatisfiable struct {
	Skill        string   `json:"skill"`
	MissingTools []string `json:"missing_tools"`
}

// AgentSkillPickerEntry is one row in the skills picker.
type AgentSkillPickerEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Origin      string `json:"origin,omitempty"`
	Active      bool   `json:"active"`
	Locked      bool   `json:"locked,omitempty"`
}

// AgentSkillsPayload is returned by GET /api/agents/{id}/skills.
type AgentSkillsPayload struct {
	Core          []string                    `json:"core"`
	User          []string                    `json:"user"`
	Agent         []string                    `json:"agent"`
	VaultSkills   []string                    `json:"vault_skills,omitempty"`
	Pickable      []AgentSkillPickerEntry     `json:"pickable"`
	Unsatisfiable []AgentSkillsUnsatisfiable  `json:"unsatisfiable"`
	Deps          map[string]skills.SkillDeps `json:"deps"`
}

// PatchAgentSkillsRequest is the body for PATCH /api/agents/{id}/skills.
type PatchAgentSkillsRequest struct {
	UserSkills []string `json:"user_skills"`
}

// PatchAgentSkillsResult is returned after PATCH /api/agents/{id}/skills.
type PatchAgentSkillsResult struct {
	Applied            []string `json:"applied"`
	Removed            []string `json:"removed"`
	RestartRecommended bool     `json:"restart_recommended"`
}

func (p *Plane) loadAgentArchetypeMD(ctx context.Context, agentID string) (*config.MDFiles, config.AgentMD, error) {
	archetype := ""
	if p.cfg.PGStore != nil {
		rec, err := p.cfg.PGStore.Agents.Get(ctx, agentID)
		if err != nil {
			return nil, config.AgentMD{}, err
		}
		if rec != nil {
			archetype = rec.Archetype
		}
	}
	if archetype == "" {
		if a, ok := p.GetAgent(agentID); ok {
			archetype = a.Config.Archetype
		}
	}
	if archetype == "" {
		return nil, config.AgentMD{}, fmt.Errorf("control: agent %q has no archetype", agentID)
	}
	dir := p.resolveArchetypeDir(archetype)
	loader, err := config.NewLoader(dir)
	if err != nil {
		return nil, config.AgentMD{}, err
	}
	md := loader.Get()
	return md, config.ParseAgentMD(md.Config), nil
}

func skillAllowedByAgentMD(agentMD config.AgentMD, name string) bool {
	if !agentMD.HasAvailableSkills {
		return true
	}
	coreSet := stringSet(agentMD.CoreSkills)
	if len(coreSet) == 0 {
		coreSet = stringSet(agentMD.DefaultSkills)
	}
	return coreSet[name] || stringSet(agentMD.AvailableSkills)[name]
}

func pickableSkillNames(agentMD config.AgentMD, catalog *skills.Catalog) []string {
	coreSet := stringSet(agentMD.CoreSkills)
	if len(coreSet) == 0 {
		coreSet = stringSet(agentMD.DefaultSkills)
	}
	var names []string
	for _, sk := range catalog.List() {
		if coreSet[sk.Name] {
			continue
		}
		if !skillAllowedByAgentMD(agentMD, sk.Name) {
			continue
		}
		names = append(names, sk.Name)
	}
	return names
}

func stringSet(ss []string) map[string]bool {
	m := make(map[string]bool, len(ss))
	for _, s := range ss {
		s = strings.TrimSpace(s)
		if s != "" {
			m[s] = true
		}
	}
	return m
}

func (p *Plane) registeredToolNames(agentID string, md *config.MDFiles) map[string]bool {
	if a, ok := p.GetAgent(agentID); ok {
		names := make(map[string]bool)
		for _, spec := range a.ToolSpecs() {
			names[spec.Name] = true
		}
		return names
	}
	reg := p.newAgentToolRegistry()
	cfg := types.AgentConfig{ID: agentID}
	if p.cfg.PGStore != nil {
		if rec, _ := p.cfg.PGStore.Agents.Get(context.Background(), agentID); rec != nil {
			cfg.Archetype = rec.Archetype
		}
	}
	var skillState skills.StateProvider
	if p.cfg.PGStore != nil {
		skillState, _ = skills.LoadPGState(agentID, p.cfg.PGStore.Skills, nil)
	} else {
		skillState = &skills.State{}
	}
	p.populateAgentToolRegistry(reg, md, nil, cfg, skillState, nil, nil)
	names := make(map[string]bool)
	for _, spec := range reg.Specs() {
		names[spec.Name] = true
	}
	return names
}

func unsatisfiableSkills(catalog *skills.Catalog, pickable []string, registered map[string]bool) []AgentSkillsUnsatisfiable {
	var out []AgentSkillsUnsatisfiable
	for _, name := range pickable {
		deps, ok := catalog.Deps(name)
		if !ok || len(deps.Tools) == 0 {
			continue
		}
		var missing []string
		for _, tool := range deps.Tools {
			if !registered[tool] {
				missing = append(missing, tool)
			}
		}
		if len(missing) > 0 {
			out = append(out, AgentSkillsUnsatisfiable{Skill: name, MissingTools: missing})
		}
	}
	return out
}

// GetAgentSkillsConfig returns the per-agent skills picker payload.
func (p *Plane) GetAgentSkillsConfig(ctx context.Context, agentID string) (*AgentSkillsPayload, error) {
	if p.cfg.PGStore == nil {
		return nil, fmt.Errorf("control: skill store not available (no PG)")
	}
	md, agentMD, err := p.loadAgentArchetypeMD(ctx, agentID)
	if err != nil {
		return nil, err
	}
	core := agentMD.CoreSkills
	if len(core) == 0 {
		core = agentMD.DefaultSkills
	}
	entries, err := p.cfg.PGStore.Skills.All(ctx, agentID)
	if err != nil {
		return nil, err
	}
	var user, agentOrig []string
	activeByName := make(map[string]string)
	for _, e := range entries {
		if !e.Active {
			continue
		}
		origin := e.Origin
		if origin == "" {
			origin = string(skills.OriginAgent)
		}
		activeByName[e.SkillName] = origin
		switch origin {
		case string(skills.OriginUser):
			user = append(user, e.SkillName)
		case string(skills.OriginAgent):
			agentOrig = append(agentOrig, e.SkillName)
		}
	}
	vaultSkills := p.loadVaultUserSkills(ctx, agentID)
	effectiveCatalog := skills.OverlayVaultSkills(p.skillCatalog, vaultSkills)
	vaultNames := make([]string, 0, len(vaultSkills))
	for _, sk := range vaultSkills {
		vaultNames = append(vaultNames, sk.Name)
	}

	pickableNames := pickableSkillNames(agentMD, effectiveCatalog)
	registered := p.registeredToolNames(agentID, md)
	unsat := unsatisfiableSkills(effectiveCatalog, pickableNames, registered)
	unsatSet := make(map[string]struct{}, len(unsat))
	for _, u := range unsat {
		unsatSet[u.Skill] = struct{}{}
	}

	var pickable []AgentSkillPickerEntry
	for _, name := range pickableNames {
		sk, ok := effectiveCatalog.Get(name)
		if !ok {
			continue
		}
		origin := activeByName[name]
		entry := AgentSkillPickerEntry{
			Name:        name,
			Description: sk.Description,
			Origin:      origin,
			Active:      origin == string(skills.OriginUser),
		}
		if _, blocked := unsatSet[name]; blocked {
			entry.Locked = true
		}
		pickable = append(pickable, entry)
	}

	return &AgentSkillsPayload{
		Core:          nonNilStrings(core),
		User:          nonNilStrings(user),
		Agent:         nonNilStrings(agentOrig),
		VaultSkills:   vaultNames,
		Pickable:      nonNilPickable(pickable),
		Unsatisfiable: nonNilUnsat(unsat),
		Deps:          effectiveCatalog.AllDepsMap(),
	}, nil
}

func nonNilStrings(ss []string) []string {
	if ss == nil {
		return []string{}
	}
	return ss
}

func nonNilPickable(ss []AgentSkillPickerEntry) []AgentSkillPickerEntry {
	if ss == nil {
		return []AgentSkillPickerEntry{}
	}
	return ss
}

func nonNilUnsat(ss []AgentSkillsUnsatisfiable) []AgentSkillsUnsatisfiable {
	if ss == nil {
		return []AgentSkillsUnsatisfiable{}
	}
	return ss
}

// PatchAgentSkills sets user-origin skills for an agent.
func (p *Plane) PatchAgentSkills(ctx context.Context, agentID string, req PatchAgentSkillsRequest) (*PatchAgentSkillsResult, error) {
	if p.cfg.PGStore == nil {
		return nil, fmt.Errorf("control: skill store not available (no PG)")
	}
	md, agentMD, err := p.loadAgentArchetypeMD(ctx, agentID)
	if err != nil {
		return nil, err
	}
	coreSet := stringSet(agentMD.CoreSkills)
	if len(coreSet) == 0 {
		coreSet = stringSet(agentMD.DefaultSkills)
	}
	vaultSkills := p.loadVaultUserSkills(ctx, agentID)
	effectiveCatalog := skills.OverlayVaultSkills(p.skillCatalog, vaultSkills)

	pickable := pickableSkillNames(agentMD, effectiveCatalog)
	pickableSet := stringSet(pickable)
	registered := p.registeredToolNames(agentID, md)
	for _, u := range unsatisfiableSkills(effectiveCatalog, pickable, registered) {
		for _, name := range req.UserSkills {
			if name == u.Skill {
				return nil, fmt.Errorf("control: skill %q requires tools not granted to this agent: %s",
					name, strings.Join(u.MissingTools, ", "))
			}
		}
	}

	expanded, err := effectiveCatalog.ResolveTransitiveDeps(req.UserSkills)
	if err != nil {
		return nil, err
	}
	allowed := pickableSet
	for k := range coreSet {
		allowed[k] = true
	}
	finalSet := make(map[string]struct{})
	for _, name := range expanded {
		if coreSet[name] {
			continue
		}
		if _, ok := effectiveCatalog.Get(name); !ok {
			return nil, fmt.Errorf("control: skill %q not found in catalog", name)
		}
		if !allowed[name] {
			return nil, fmt.Errorf("control: skill %q is not pickable for this agent", name)
		}
		finalSet[name] = struct{}{}
	}
	finalNames := make([]string, 0, len(finalSet))
	for name := range finalSet {
		finalNames = append(finalNames, name)
	}

	added, removed, err := p.cfg.PGStore.Skills.SetUserSkills(ctx, agentID, finalNames)
	if err != nil {
		return nil, err
	}

	toolboxChanged := false
	for _, name := range append(added, removed...) {
		if sk, ok := effectiveCatalog.Get(name); ok && sk.Toolbox != nil && sk.Toolbox.Source != "" {
			toolboxChanged = true
			break
		}
	}

	p.mu.RLock()
	ma, running := p.agents[agentID]
	p.mu.RUnlock()
	if running && ma.rebuildTools != nil {
		ma.rebuildTools()
	}
	if running && (len(added) > 0 || len(removed) > 0) {
		var parts []string
		if len(added) > 0 {
			parts = append(parts, "enabled: "+strings.Join(added, ", "))
		}
		if len(removed) > 0 {
			parts = append(parts, "disabled: "+strings.Join(removed, ", "))
		}
		p.SendMessage(agentID, "system", "User updated agent skills ("+strings.Join(parts, "; ")+"). Activate relevant skills when needed via syscall.skill.activate.")
	}

	restartRecommended := running && toolboxChanged
	if err := p.mirrorUserSkillsToVault(ctx, agentID, finalNames); err != nil {
		slog.Warn("failed to mirror user skills to vault", "agent_id", agentID, "error", err)
	}

	return &PatchAgentSkillsResult{
		Applied:            added,
		Removed:            removed,
		RestartRecommended: restartRecommended,
	}, nil
}

// RestartAgent performs an atomic stop then start for a running or stopped agent.
func (p *Plane) RestartAgent(ctx context.Context, agentID string) error {
	if _, ok := p.GetAgent(agentID); ok {
		if err := p.StopAgent(agentID); err != nil {
			return err
		}
	}
	if _, err := p.StartAgent(ctx, agentID); err != nil {
		return err
	}
	return nil
}

func (p *Plane) mirrorUserSkillsToVault(ctx context.Context, agentID string, userSkills []string) error {
	vc := p.buildVaultContext(agentID)
	if vc == nil {
		return nil
	}
	cid, err := vc.ResolveCollectionByName(ctx, agentConfigCollection)
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{
		"user_skills": userSkills,
		"updated_at":  time.Now().UTC().Format(time.RFC3339),
	})
	endpoint := "/v1/tenants/" + vc.TenantID + "/collections/" + cid + "/paths/skills?mime=application/json&content_format=data&wait=true"
	_, err = vc.DoBytes(ctx, http.MethodPost, endpoint, payload, "application/json")
	return err
}
