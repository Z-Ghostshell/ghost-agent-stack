package control

import (
	"log/slog"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/skills"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/toolbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// resolveAgentToolsMD parses config.md and, when ## Tool Access is active,
// expands tm.Tools from world privilege groups (same as buildToolRegistry).
func (p *Plane) resolveAgentToolsMD(md *config.MDFiles, agentID string) (config.ToolsMD, *config.ToolAccess, bool) {
	tm := config.ParseToolsMD(md.Config)
	agentMD := config.ParseAgentMD(md.Config)
	useToolAccess := agentMD.HasToolAccess

	var toolAccess *config.ToolAccess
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
	return tm, toolAccess, useToolAccess
}

func agentToolboxRefs(tm config.ToolsMD, md *config.MDFiles, useToolAccess bool) []config.ToolboxRef {
	agentMD := config.ParseAgentMD(md.Config)
	if useToolAccess && len(agentMD.Toolbox) > 0 {
		return agentMD.Toolbox
	}
	return tm.Toolbox
}

func (p *Plane) loadAgentToolboxTools(reg *tools.Registry, refs []config.ToolboxRef, cfg types.AgentConfig) []sandbox.Runner {
	var wsExecutors []sandbox.Runner
	for _, ref := range refs {
		tbName, err := toolbox.PeekName(ref.Source)
		if err != nil {
			slog.Warn("failed to read toolbox manifest", "source", ref.Source, "agent_id", cfg.ID, "error", err)
			continue
		}
		if !p.toolboxAllowed(tbName) {
			slog.Warn("toolbox disabled by world config, skipping", "toolbox", tbName, "agent_id", cfg.ID)
			continue
		}
		result, err := toolbox.Load(ref.Source, ref.Tools, cfg.ID, p.cfg.PromptDebugDir)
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
	return wsExecutors
}

func (p *Plane) loadActiveSkillToolboxTools(reg *tools.Registry, skillState skills.StateProvider, cfg types.AgentConfig) []sandbox.Runner {
	var wsExecutors []sandbox.Runner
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
		result, err := toolbox.Load(sk.Toolbox.Source, sk.Toolbox.Tools, cfg.ID, p.cfg.PromptDebugDir)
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
	return wsExecutors
}

// populateAgentToolRegistry registers builtins, devtools toolbox, and active
// skill toolbox tools using the same resolution rules as buildToolRegistry.
// Returns sandbox executors from loaded toolboxes (for managedAgent.wsExecutors).
func (p *Plane) populateAgentToolRegistry(
	reg *tools.Registry,
	md *config.MDFiles,
	executor *sandbox.Executor,
	cfg types.AgentConfig,
	skillState skills.StateProvider,
	wsClient *toolbox.RemoteWorkspaceClient,
	devtoolsRunner sandbox.Runner,
) ([]sandbox.Runner, *config.ToolAccess) {
	tm, toolAccess, useToolAccess := p.resolveAgentToolsMD(md, cfg.ID)
	agentMD := config.ParseAgentMD(md.Config)
	var allowedSkills map[string]bool
	if agentMD.HasAvailableSkills {
		allowedSkills = make(map[string]bool, len(agentMD.CoreSkills)+len(agentMD.AvailableSkills))
		for _, name := range append(append([]string{}, agentMD.CoreSkills...), agentMD.AvailableSkills...) {
			allowedSkills[name] = true
		}
	}
	p.registerBuiltinTools(reg, tm, executor, cfg, cfg.ID, skillState, wsClient, devtoolsRunner, toolAccess, allowedSkills)

	toolboxRefs := agentToolboxRefs(tm, md, useToolAccess)
	if len(tm.AllTools()) == 0 && len(toolboxRefs) == 0 {
		return nil, toolAccess
	}
	var wsExecutors []sandbox.Runner
	wsExecutors = append(wsExecutors, p.loadAgentToolboxTools(reg, toolboxRefs, cfg)...)
	wsExecutors = append(wsExecutors, p.loadActiveSkillToolboxTools(reg, skillState, cfg)...)
	return wsExecutors, toolAccess
}

// newAgentToolRegistry builds a registry with cost/syscall config applied.
func (p *Plane) newAgentToolRegistry() *tools.Registry {
	reg := tools.NewRegistry()
	reg.SetKnownBuiltinTools(ghostKnownBuiltinToolNames)
	if p.cfg.ToolCosts != nil {
		reg.SetCostConfig(&toolCostResolver{cfg: p.cfg.ToolCosts})
	} else if p.cfg.Syscalls != nil {
		reg.SetSyscallConfig(&syscallConfigResolver{cfg: p.cfg.Syscalls})
	}
	return reg
}
