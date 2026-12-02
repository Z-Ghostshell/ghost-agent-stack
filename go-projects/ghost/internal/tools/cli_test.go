package tools_test

import (
	"context"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

type mockRunner struct {
	lastCommand string
}

func (m *mockRunner) Run(_ context.Context, command string) (*sandbox.Result, error) {
	m.lastCommand = command
	return &sandbox.Result{Stdout: "ok", ExitCode: 0}, nil
}

func (m *mockRunner) Shutdown() {}

func testCLIPolicy() *config.CLIPolicy {
	return &config.CLIPolicy{
		Mode:        "allowlist",
		DefaultCost: 3,
		Tiers: map[string]config.CLIPolicyTier{
			"free":      {Cost: 0, Commands: []string{"ls", "cat", "echo"}},
			"standard":  {Cost: 2, Commands: []string{"git", "curl", "python"}},
			"expensive": {Cost: 8, Commands: []string{"pip", "npm"}},
			"denied":    {Commands: []string{"sudo", "apt"}},
		},
	}
}

func TestCLITool_ExecuteWithPolicy_FreeTier(t *testing.T) {
	t.Parallel()
	runner := &mockRunner{}
	ct := tools.NewCLITool(runner, config.CLIConfig{})
	ct.SetPolicy(sandbox.NewCLIPolicyEngine(testCLIPolicy()))

	result, err := ct.Execute(context.Background(), map[string]any{"command": "ls -la"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("expected exit 0, got %d", result.ExitCode)
	}
	if result.ActionCost == nil {
		t.Fatal("expected ActionCost to be set")
	}
	if *result.ActionCost != 0 {
		t.Errorf("expected cost 0 for 'ls', got %d", *result.ActionCost)
	}
	if runner.lastCommand != "ls -la" {
		t.Errorf("expected executor to receive 'ls -la', got %q", runner.lastCommand)
	}
}

func TestCLITool_ExecuteWithPolicy_StandardTier(t *testing.T) {
	t.Parallel()
	runner := &mockRunner{}
	ct := tools.NewCLITool(runner, config.CLIConfig{})
	ct.SetPolicy(sandbox.NewCLIPolicyEngine(testCLIPolicy()))

	result, err := ct.Execute(context.Background(), map[string]any{"command": "git status"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ActionCost == nil || *result.ActionCost != 2 {
		t.Errorf("expected cost 2 for 'git', got %v", result.ActionCost)
	}
}

func TestCLITool_ExecuteWithPolicy_ExpensiveTier(t *testing.T) {
	t.Parallel()
	runner := &mockRunner{}
	ct := tools.NewCLITool(runner, config.CLIConfig{})
	ct.SetPolicy(sandbox.NewCLIPolicyEngine(testCLIPolicy()))

	result, err := ct.Execute(context.Background(), map[string]any{"command": "pip install requests"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ActionCost == nil || *result.ActionCost != 8 {
		t.Errorf("expected cost 8 for 'pip', got %v", result.ActionCost)
	}
}

func TestCLITool_ExecuteWithPolicy_Denied(t *testing.T) {
	t.Parallel()
	runner := &mockRunner{}
	ct := tools.NewCLITool(runner, config.CLIConfig{})
	ct.SetPolicy(sandbox.NewCLIPolicyEngine(testCLIPolicy()))

	result, err := ct.Execute(context.Background(), map[string]any{"command": "sudo rm -rf /"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 126 {
		t.Errorf("expected exit 126 for denied command, got %d", result.ExitCode)
	}
	if runner.lastCommand != "" {
		t.Errorf("executor should not have been called for denied command, got %q", runner.lastCommand)
	}
}

func TestCLITool_ExecuteWithPolicy_AllowlistBlocksUnknown(t *testing.T) {
	t.Parallel()
	runner := &mockRunner{}
	ct := tools.NewCLITool(runner, config.CLIConfig{})
	ct.SetPolicy(sandbox.NewCLIPolicyEngine(testCLIPolicy()))

	result, err := ct.Execute(context.Background(), map[string]any{"command": "rsync src/ dst/"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 126 {
		t.Errorf("expected exit 126 for unknown command in allowlist mode, got %d", result.ExitCode)
	}
}

func TestCLITool_ExecuteWithoutPolicy_NoActionCost(t *testing.T) {
	t.Parallel()
	runner := &mockRunner{}
	ct := tools.NewCLITool(runner, config.CLIConfig{})

	result, err := ct.Execute(context.Background(), map[string]any{"command": "echo hello"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ActionCost != nil {
		t.Errorf("expected nil ActionCost when no policy, got %d", *result.ActionCost)
	}
	if result.ExitCode != 0 {
		t.Errorf("expected exit 0, got %d", result.ExitCode)
	}
}

func TestCLITool_ExecuteWithPolicy_OutputTruncation(t *testing.T) {
	t.Parallel()
	long := &longOutputRunner{output: make([]byte, 200)}
	for i := range long.output {
		long.output[i] = 'x'
	}
	ct := tools.NewCLITool(long, config.CLIConfig{MaxOutputBytes: 50})
	ct.SetPolicy(sandbox.NewCLIPolicyEngine(testCLIPolicy()))

	result, err := ct.Execute(context.Background(), map[string]any{"command": "cat bigfile"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Output) > 100 {
		t.Errorf("expected truncated output, got length %d", len(result.Output))
	}
}

type longOutputRunner struct {
	output []byte
}

func (r *longOutputRunner) Run(_ context.Context, _ string) (*sandbox.Result, error) {
	return &sandbox.Result{Stdout: string(r.output), ExitCode: 0}, nil
}

func (r *longOutputRunner) Shutdown() {}

func TestCLITool_ActionCostFallback(t *testing.T) {
	t.Parallel()
	ct := tools.NewCLITool(nil, config.CLIConfig{})
	if ct.ActionCost() != 10 {
		t.Errorf("expected hardcoded ActionCost 10, got %d", ct.ActionCost())
	}
	costs := ct.ActionCosts()
	if costs["default"] != 10 {
		t.Errorf("ActionCosts without policy: %#v", costs)
	}
}

func TestCLITool_ActionCostsFromPolicy(t *testing.T) {
	t.Parallel()
	ct := tools.NewCLITool(nil, config.CLIConfig{})
	ct.SetPolicy(sandbox.NewCLIPolicyEngine(testCLIPolicy()))
	got := ct.ActionCosts()
	if got["free"] != 0 || got["standard"] != 2 || got["expensive"] != 8 {
		t.Errorf("tier costs: %#v", got)
	}
	if _, ok := got["default"]; ok {
		t.Errorf("allowlist should omit default: %#v", got)
	}
}
