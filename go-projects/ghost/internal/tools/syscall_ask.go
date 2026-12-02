package tools

import (
	"context"
	"fmt"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// AskAgentTool sends a message to another agent and waits for a response.
type AskAgentTool struct {
	sys *SystemContext
}

func NewAskAgentTool(sys *SystemContext) *AskAgentTool {
	return &AskAgentTool{sys: sys}
}

func (t *AskAgentTool) Name() string { return "syscall.ask" }
func (t *AskAgentTool) Description() string {
	return "Send a message to another agent and wait for a response"
}

func (t *AskAgentTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent_id": map[string]any{
					"type":        "string",
					"description": "The ID of the agent to send the message to",
				},
				"message": map[string]any{
					"type":        "string",
					"description": "The message to send",
				},
			},
			"required": []string{"agent_id", "message"},
		},
	}
}

func (t *AskAgentTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	agentID, _ := params["agent_id"].(string)
	message, _ := params["message"].(string)

	if agentID == "" || message == "" {
		return &types.ToolResult{Output: "agent_id and message are required", ExitCode: 1}, nil
	}

	if t.sys.SendToAgent == nil {
		return &types.ToolResult{Output: "syscall.ask: not available (requires control plane integration)", ExitCode: 1}, nil
	}

	resp, err := t.sys.SendToAgent(ctx, agentID, message)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("syscall.ask failed: %v", err), ExitCode: 1}, nil
	}
	return &types.ToolResult{Output: resp, ExitCode: 0}, nil
}
