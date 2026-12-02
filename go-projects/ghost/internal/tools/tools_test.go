package tools_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestRegistryActionCost_Default(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	reg.Register(tools.NewReadFileTool("/tmp", nil))

	if got := reg.ActionCost("workspace.read"); got != 1 {
		t.Errorf("ActionCost(workspace.read) = %d, want 1", got)
	}
}

func TestRegistryActionCost_Unknown(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()

	if got := reg.ActionCost("nonexistent"); got != 1 {
		t.Errorf("ActionCost(nonexistent) = %d, want 1", got)
	}
}

func TestRegistryActionCost_WorkspaceTool(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	wt := tools.NewWorkspaceTool("devtools.cursor-agent", "run-cursor-agent", "desc", nil, "", "")
	reg.Register(wt)

	// WorkspaceTool no longer implements ActionCoster; falls through to hardcoded default 1
	if got := reg.ActionCost("devtools.cursor-agent"); got != 1 {
		t.Errorf("ActionCost(devtools.cursor-agent) = %d, want 1", got)
	}
}

func TestRegistryActionCost_WorkspaceToolWithCostConfig(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	wt := tools.NewWorkspaceTool("devtools.git", "git", "desc", nil, "", "")
	reg.Register(wt)
	reg.SetCostConfig(&mockCostConfig{
		tools: map[string]int{"devtools.git": 1},
	})

	if got := reg.ActionCost("devtools.git"); got != 1 {
		t.Errorf("ActionCost(devtools.git) = %d, want 1 (from cost config)", got)
	}
}

// mockSyscallConfig returns a fixed cost for all syscalls.
type mockSyscallConfig int

func (m mockSyscallConfig) SyscallActionCost(name string) int { return int(m) }

func TestRegistryActionCost_SyscallWithConfig(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	reg.SetSyscallConfig(mockSyscallConfig(0))

	if got := reg.ActionCost("syscall.ask"); got != 0 {
		t.Errorf("ActionCost(syscall.ask) = %d, want 0", got)
	}
}

func TestRegistryActionCost_SyscallWithConfigOverride(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	reg.SetSyscallConfig(mockSyscallConfig(5))

	if got := reg.ActionCost("syscall.task.create"); got != 5 {
		t.Errorf("ActionCost(syscall.task.create) = %d, want 5", got)
	}
}

func TestRegistryActionCost_SyscallNoConfig(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()

	if got := reg.ActionCost("syscall.ask"); got != 0 {
		t.Errorf("ActionCost(syscall.ask) = %d, want 0 (default when no config)", got)
	}
}

// mockCostConfig implements tools.CostConfigurer for testing.
type mockCostConfig struct {
	tools      map[string]int
	defaultVal int
	hasDefault bool
}

func (m *mockCostConfig) ToolActionCost(name string) (int, bool) {
	v, ok := m.tools[name]
	return v, ok
}

func (m *mockCostConfig) DefaultActionCost() (int, bool) {
	return m.defaultVal, m.hasDefault
}

func TestRegistryActionCost_CostConfigOverridesTool(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	wt := tools.NewWorkspaceTool("devtools.cursor-agent", "run-cursor-agent", "desc", nil, "", "")
	reg.Register(wt)
	reg.SetCostConfig(&mockCostConfig{
		tools: map[string]int{"devtools.cursor-agent": 3},
	})

	if got := reg.ActionCost("devtools.cursor-agent"); got != 3 {
		t.Errorf("ActionCost(devtools.cursor-agent) = %d, want 3 (config override)", got)
	}
}

func TestRegistryActionCost_CostConfigFallsBackToBuiltInToolMethod(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	// CLITool implements ActionCoster with hardcoded cost 10
	reg.Register(tools.NewCLITool(nil, config.CLIConfig{}))
	reg.SetCostConfig(&mockCostConfig{
		tools:      map[string]int{},
		defaultVal: 5,
		hasDefault: true,
	})

	// Built-in tool has ActionCost()=10, config has no per-tool entry -> tool method wins over default
	if got := reg.ActionCost("tool.cli"); got != 10 {
		t.Errorf("ActionCost(tool.cli) = %d, want 10 (tool method before config default)", got)
	}
}

func TestRegistryActionCost_WorkspaceToolFallsToDefault(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	wt := tools.NewWorkspaceTool("devtools.git", "git", "desc", nil, "", "")
	reg.Register(wt)
	reg.SetCostConfig(&mockCostConfig{
		tools:      map[string]int{},
		defaultVal: 5,
		hasDefault: true,
	})

	// WorkspaceTool has no ActionCost(), no per-tool entry -> config default
	if got := reg.ActionCost("devtools.git"); got != 5 {
		t.Errorf("ActionCost(devtools.git) = %d, want 5 (config default for workspace tool)", got)
	}
}

func TestRegistryActionCost_CostConfigDefault(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	reg.SetCostConfig(&mockCostConfig{
		tools:      map[string]int{},
		defaultVal: 3,
		hasDefault: true,
	})

	// Unknown tool, no per-tool entry, config default = 3
	if got := reg.ActionCost("unknown-tool"); got != 3 {
		t.Errorf("ActionCost(unknown-tool) = %d, want 3 (config default)", got)
	}
}

func TestRegistryActionCost_CostConfigOverridesSyscall(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	reg.SetSyscallConfig(mockSyscallConfig(0))
	reg.SetCostConfig(&mockCostConfig{
		tools: map[string]int{"syscall.ask": 2},
	})

	// CostConfig per-tool override takes priority over legacy SyscallConfigurer
	if got := reg.ActionCost("syscall.ask"); got != 2 {
		t.Errorf("ActionCost(syscall.ask) = %d, want 2 (cost config override)", got)
	}
}

func TestRegistryActionCost_CostConfigDefaultForSyscall(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	reg.SetSyscallConfig(mockSyscallConfig(5))
	reg.SetCostConfig(&mockCostConfig{
		tools:      map[string]int{},
		defaultVal: 1,
		hasDefault: true,
	})

	// Syscall not in per-tool map, no ActionCost() method -> config default wins over legacy
	if got := reg.ActionCost("syscall.task.create"); got != 1 {
		t.Errorf("ActionCost(syscall.task.create) = %d, want 1 (config default over legacy)", got)
	}
}

func TestRegistryExecute_UnknownToolReturnsError(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	reg.Register(tools.NewWatchFileTool())

	result := reg.Execute(context.Background(), types.ToolCall{
		ID:   "call_1",
		Name: "nonexistent.tool",
	})

	if result.ExitCode != 1 {
		t.Errorf("ExitCode = %d, want 1", result.ExitCode)
	}
	if result.Output != "" {
		t.Errorf("Output = %q, want empty", result.Output)
	}
	if !strings.Contains(result.Error, "unknown tool") {
		t.Errorf("Error = %q, want it to contain 'unknown tool'", result.Error)
	}

	// Verify the content-selection logic from agent.go:
	// when Output is empty and Error is set, Error surfaces as message content.
	content := result.Output
	if content == "" && result.Error != "" {
		content = result.Error
	}
	if content == "" {
		t.Fatal("content is empty — LLM would receive no signal about the failure")
	}
	if !strings.Contains(content, "nonexistent.tool") {
		t.Errorf("content = %q, want it to mention the tool name", content)
	}
}

func TestRegistryExecute_KnownBuiltinNotRegistered_FriendlyMessage(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	reg.SetKnownBuiltinTools(map[string]struct{}{"syscall.knowledge.read": {}})
	result := reg.Execute(context.Background(), types.ToolCall{
		ID:   "call_1",
		Name: "syscall.knowledge.read",
	})
	if result.ExitCode != 1 {
		t.Errorf("ExitCode = %d, want 1", result.ExitCode)
	}
	if !strings.Contains(result.Error, "not available to this agent") {
		t.Errorf("Error = %q, want message explaining agent is not allowed this tool", result.Error)
	}
	if strings.Contains(result.Error, "unknown tool") {
		t.Errorf("Error = %q, should not use unknown-tool wording for a known built-in name", result.Error)
	}
}

func TestRegistryActionCostLines_BreakdownAndSyscallRange(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	reg.Register(tools.NewWebSearchToolSerpAPI("http://x", "k"))
	reg.Register(&syscallStub{name: "syscall.knowledge.read", cost: 1})
	reg.Register(&syscallStub{name: "syscall.vault.write", cost: 0})

	lines := strings.Join(reg.ActionCostLines(), "\n")
	if !strings.Contains(lines, "tool.web_search 3") {
		t.Errorf("web_search line missing:\n%s", lines)
	}
	if !strings.Contains(lines, "syscall.* 0-1") {
		t.Errorf("syscall range missing:\n%s", lines)
	}
}

type syscallStub struct {
	name string
	cost int
}

func (s *syscallStub) Name() string        { return s.name }
func (s *syscallStub) Description() string { return s.name }
func (s *syscallStub) ActionCost() int     { return s.cost }
func (s *syscallStub) Spec() types.ToolSpec {
	return types.ToolSpec{Name: s.name, Description: s.name, Parameters: map[string]any{"type": "object"}}
}
func (s *syscallStub) Execute(context.Context, map[string]any) (*types.ToolResult, error) {
	return &types.ToolResult{Output: "ok"}, nil
}
