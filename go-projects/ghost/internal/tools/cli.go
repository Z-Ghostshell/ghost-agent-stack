package tools

import (
	"context"
	"fmt"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// CLITool executes shell commands in a sandboxed process.
// The executor may be a local sandbox.Executor or a remote toolbox.RemoteExecutor.
// When a CLIPolicyEngine is set, commands are classified by tier before
// execution, producing per-invocation action-point costs on the result.
type CLITool struct {
	executor sandbox.Runner
	cfg      config.CLIConfig
	policy   *sandbox.CLIPolicyEngine
}

func NewCLITool(executor sandbox.Runner, cfg config.CLIConfig) *CLITool {
	return &CLITool{executor: executor, cfg: cfg}
}

// SetPolicy attaches a CLI policy engine for per-command classification.
// When nil, the tool falls back to flat ActionCost().
func (t *CLITool) SetPolicy(p *sandbox.CLIPolicyEngine) { t.policy = p }

func (t *CLITool) Name() string { return "tool.cli" }
func (t *CLITool) Description() string {
	return "Execute shell commands. Standard tools (ls, git, curl, python, etc.) are available. Some commands are restricted by policy."
}
func (t *CLITool) ActionCost() int { return 10 }

func (t *CLITool) ActionCosts() map[string]int {
	if t.policy != nil {
		return t.policy.ActionCosts()
	}
	return map[string]int{"default": t.ActionCost()}
}

func (t *CLITool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command": map[string]any{
					"type":        "string",
					"description": "The shell command to execute",
				},
			},
			"required": []string{"command"},
		},
	}
}

func (t *CLITool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	command, ok := params["command"].(string)
	if !ok || command == "" {
		return nil, fmt.Errorf("cli: 'command' parameter required")
	}

	if t.policy != nil {
		cr := t.policy.Classify(command)
		if !cr.Allowed {
			return &types.ToolResult{
				Output:   cr.Reason,
				ExitCode: 126,
			}, nil
		}
		result, err := t.executor.Run(ctx, command)
		if err != nil {
			return nil, fmt.Errorf("cli: execute: %w", err)
		}
		output := t.truncateOutput(result.FormatOutput())
		cost := cr.Cost
		return &types.ToolResult{
			Output:     output,
			ExitCode:   result.ExitCode,
			ActionCost: &cost,
		}, nil
	}

	result, err := t.executor.Run(ctx, command)
	if err != nil {
		return nil, fmt.Errorf("cli: execute: %w", err)
	}

	return &types.ToolResult{
		Output:   t.truncateOutput(result.FormatOutput()),
		ExitCode: result.ExitCode,
	}, nil
}

func (t *CLITool) truncateOutput(output string) string {
	if t.cfg.MaxOutputBytes > 0 && len(output) > t.cfg.MaxOutputBytes {
		return output[:t.cfg.MaxOutputBytes] + "\n... (truncated)"
	}
	return output
}
