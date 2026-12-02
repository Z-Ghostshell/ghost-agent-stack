package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/skills"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// SkillContext bridges skill syscall tools to the skill catalog and per-agent state.
type SkillContext struct {
	Catalog *skills.Catalog
	State   skills.StateProvider

	// AllowedSkills restricts this agent to a configured skill allowlist. Nil is
	// legacy unrestricted behavior; an empty non-nil map denies every skill.
	AllowedSkills map[string]bool

	// SetUserSkills replaces user-origin skills (UI PATCH equivalent).
	// Nil disables syscall.skill.configure.
	SetUserSkills func(names []string) error

	// LoadSkillToolbox dynamically loads a skill's toolbox, registering
	// its workspace tools in the agent's registry. Returns the prefixed
	// tool names that were registered, or an error.
	// Set by the control plane; nil disables dynamic loading.
	LoadSkillToolbox func(skillName, source string, filter []string) ([]string, error)

	// UnloadSkillToolbox removes workspace tools previously loaded for a
	// skill and shuts down the associated sandbox executor.
	// Set by the control plane; nil disables dynamic unloading.
	UnloadSkillToolbox func(skillName string)
}

func (sk *SkillContext) allows(name string) bool {
	return sk.AllowedSkills == nil || sk.AllowedSkills[name]
}

func (sk *SkillContext) denied(name string) *types.ToolResult {
	return &types.ToolResult{
		Output:   fmt.Sprintf("skill %q is not allowed for this agent", name),
		ExitCode: 1,
	}
}

// --- syscall.skill.list ---

type SyscallSkillListTool struct {
	sk *SkillContext
}

func NewSyscallSkillListTool(sk *SkillContext) *SyscallSkillListTool {
	return &SyscallSkillListTool{sk: sk}
}

func (t *SyscallSkillListTool) Name() string { return "syscall.skill.list" }
func (t *SyscallSkillListTool) Description() string {
	return "List all available skills and which ones this agent has acquired"
}

func (t *SyscallSkillListTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (t *SyscallSkillListTool) Execute(_ context.Context, _ map[string]any) (*types.ToolResult, error) {
	allSkills := t.sk.Catalog.List()
	entries := t.sk.State.All()

	acquired := make(map[string]skills.SkillEntry, len(entries))
	for _, e := range entries {
		acquired[e.Name] = e
	}

	var b strings.Builder
	fmt.Fprintf(&b, "## Available Skills\n\n")
	fmt.Fprintf(&b, "| Skill | Status | Description |\n")
	fmt.Fprintf(&b, "|-------|--------|-------------|\n")

	visible := 0
	for _, sk := range allSkills {
		if !t.sk.allows(sk.Name) {
			continue
		}
		visible++
		status := "not acquired"
		if e, ok := acquired[sk.Name]; ok {
			if e.Active {
				status = "active"
			} else {
				status = "inactive"
			}
		}
		desc := sk.Description
		if len(desc) > 80 {
			desc = desc[:77] + "..."
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", sk.Name, status, desc)
	}

	fmt.Fprintf(&b, "\nTotal: %d skills (%d acquired)\n", visible, len(entries))
	return &types.ToolResult{Output: b.String(), ExitCode: 0}, nil
}

// --- syscall.skill.acquire ---

type SyscallSkillAcquireTool struct {
	sk *SkillContext
}

func NewSyscallSkillAcquireTool(sk *SkillContext) *SyscallSkillAcquireTool {
	return &SyscallSkillAcquireTool{sk: sk}
}

func (t *SyscallSkillAcquireTool) Name() string { return "syscall.skill.acquire" }
func (t *SyscallSkillAcquireTool) Description() string {
	return "Acquire and activate a skill by name. The skill's knowledge becomes available immediately."
}

func (t *SyscallSkillAcquireTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skill": map[string]any{
					"type":        "string",
					"description": "Name of the skill to acquire (from syscall.skill.list)",
				},
			},
			"required": []string{"skill"},
		},
	}
}

func (t *SyscallSkillAcquireTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	name, ok := params["skill"].(string)
	if !ok || name == "" {
		return nil, fmt.Errorf("syscall.skill.acquire: 'skill' parameter required")
	}
	if !t.sk.allows(name) {
		return t.sk.denied(name), nil
	}

	sk, found := t.sk.Catalog.Get(name)
	if !found {
		return &types.ToolResult{
			Output:   fmt.Sprintf("skill %q not found in catalog", name),
			ExitCode: 1,
		}, nil
	}

	reactivated := false
	if err := t.sk.State.Acquire(name); err != nil {
		if activateErr := t.sk.State.Activate(name); activateErr != nil {
			return &types.ToolResult{
				Output:   fmt.Sprintf("failed to acquire skill %q: %v", name, err),
				ExitCode: 1,
			}, nil
		}
		reactivated = true
	}

	var toolNames []string
	if sk.Toolbox != nil && sk.Toolbox.Source != "" && t.sk.LoadSkillToolbox != nil {
		loaded, err := t.sk.LoadSkillToolbox(name, sk.Toolbox.Source, sk.Toolbox.Tools)
		if err != nil {
			return &types.ToolResult{
				Output:   fmt.Sprintf("skill %q acquired but toolbox failed to load: %v", name, err),
				ExitCode: 1,
			}, nil
		}
		toolNames = loaded
	}

	var b strings.Builder
	if reactivated {
		fmt.Fprintf(&b, "Skill %q reactivated.\n", name)
	} else {
		fmt.Fprintf(&b, "Skill %q acquired and active.\n", name)
		fmt.Fprintf(&b, "Description: %s\n", sk.Description)
	}
	if len(toolNames) > 0 {
		fmt.Fprintf(&b, "Tools now available: %s\n", strings.Join(toolNames, ", "))
	} else if len(sk.Tools) > 0 {
		fmt.Fprintf(&b, "Tools granted: %s\n", strings.Join(sk.Tools, ", "))
	}
	return &types.ToolResult{Output: b.String(), ExitCode: 0}, nil
}

// --- syscall.skill.activate ---

type SyscallSkillActivateTool struct {
	sk *SkillContext
}

func NewSyscallSkillActivateTool(sk *SkillContext) *SyscallSkillActivateTool {
	return &SyscallSkillActivateTool{sk: sk}
}

func (t *SyscallSkillActivateTool) Name() string { return "syscall.skill.activate" }
func (t *SyscallSkillActivateTool) Description() string {
	return "Load a skill's full instructions into the conversation. Returns the complete skill knowledge so you know how to operate it."
}

func (t *SyscallSkillActivateTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skill": map[string]any{
					"type":        "string",
					"description": "Name of the skill to activate (from syscall.skill.list)",
				},
			},
			"required": []string{"skill"},
		},
	}
}

func (t *SyscallSkillActivateTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	name, ok := params["skill"].(string)
	if !ok || name == "" {
		return nil, fmt.Errorf("syscall.skill.activate: 'skill' parameter required")
	}

	if !t.sk.allows(name) {
		return t.sk.denied(name), nil
	}

	sk, found := t.sk.Catalog.Get(name)
	if !found {
		return &types.ToolResult{
			Output:   fmt.Sprintf("skill %q not found in catalog", name),
			ExitCode: 1,
		}, nil
	}

	if sk.Knowledge == "" {
		return &types.ToolResult{
			Output:   fmt.Sprintf("skill %q has no knowledge content", name),
			ExitCode: 0,
		}, nil
	}

	return &types.ToolResult{Output: sk.Knowledge, ExitCode: 0}, nil
}

// --- syscall.skill.drop ---

type SyscallSkillDropTool struct {
	sk *SkillContext
}

func NewSyscallSkillDropTool(sk *SkillContext) *SyscallSkillDropTool {
	return &SyscallSkillDropTool{sk: sk}
}

func (t *SyscallSkillDropTool) Name() string { return "syscall.skill.drop" }
func (t *SyscallSkillDropTool) Description() string {
	return "Drop an acquired skill, removing its knowledge and tools"
}

func (t *SyscallSkillDropTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skill": map[string]any{
					"type":        "string",
					"description": "Name of the skill to drop",
				},
			},
			"required": []string{"skill"},
		},
	}
}

func (t *SyscallSkillDropTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	name, ok := params["skill"].(string)
	if !ok || name == "" {
		return nil, fmt.Errorf("syscall.skill.drop: 'skill' parameter required")
	}

	if !t.sk.allows(name) {
		return t.sk.denied(name), nil
	}

	if t.sk.UnloadSkillToolbox != nil {
		t.sk.UnloadSkillToolbox(name)
	}

	if err := t.sk.State.Drop(name); err != nil {
		msg := err.Error()
		if strings.Contains(msg, "pinned") {
			return &types.ToolResult{
				Output:   fmt.Sprintf("cannot drop skill %q: %v", name, err),
				ExitCode: 1,
			}, nil
		}
		return &types.ToolResult{
			Output:   fmt.Sprintf("failed to drop skill %q: %v", name, err),
			ExitCode: 1,
		}, nil
	}

	return &types.ToolResult{
		Output:   fmt.Sprintf("skill %q dropped", name),
		ExitCode: 0,
	}, nil
}

// --- syscall.skill.configure ---

type SyscallSkillConfigureTool struct {
	sk *SkillContext
}

func NewSyscallSkillConfigureTool(sk *SkillContext) *SyscallSkillConfigureTool {
	return &SyscallSkillConfigureTool{sk: sk}
}

func (t *SyscallSkillConfigureTool) Name() string { return "syscall.skill.configure" }
func (t *SyscallSkillConfigureTool) Description() string {
	return "Replace user-pinned optional skills by name (same as the agent config UI)."
}

func (t *SyscallSkillConfigureTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"skills": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Optional skill names to pin for the user",
				},
			},
		},
	}
}

func (t *SyscallSkillConfigureTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	if t.sk.SetUserSkills == nil {
		return &types.ToolResult{
			Output:   "syscall.skill.configure is not enabled for this agent",
			ExitCode: 1,
		}, nil
	}
	raw, ok := params["skills"].([]any)
	if !ok {
		return &types.ToolResult{Output: "'skills' array required", ExitCode: 1}, nil
	}
	names := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok && s != "" {
			if !t.sk.allows(s) {
				return t.sk.denied(s), nil
			}
			names = append(names, s)
		}
	}
	if err := t.sk.SetUserSkills(names); err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("failed to configure skills: %v", err),
			ExitCode: 1,
		}, nil
	}
	return &types.ToolResult{
		Output:   fmt.Sprintf("user skills updated: %s", strings.Join(names, ", ")),
		ExitCode: 0,
	}, nil
}
