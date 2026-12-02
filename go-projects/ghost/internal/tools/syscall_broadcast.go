package tools

import (
	"context"
	"fmt"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// BroadcastTool sends a message to all agents in the world.
type BroadcastTool struct {
	agentID string
	sys     *SystemContext
}

func NewBroadcastTool(agentID string, sys *SystemContext) *BroadcastTool {
	return &BroadcastTool{agentID: agentID, sys: sys}
}

func (t *BroadcastTool) Name() string { return "syscall.broadcast" }
func (t *BroadcastTool) Description() string {
	return "Broadcast a message to all other agents in the world"
}

func (t *BroadcastTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"message": map[string]any{
					"type":        "string",
					"description": "The message to broadcast to all agents",
				},
			},
			"required": []string{"message"},
		},
	}
}

func (t *BroadcastTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	message, _ := params["message"].(string)
	if message == "" {
		return &types.ToolResult{Output: "message is required", ExitCode: 1}, nil
	}

	if t.sys.BroadcastToAll == nil {
		return &types.ToolResult{Output: "broadcast not available", ExitCode: 1}, nil
	}

	n, err := t.sys.BroadcastToAll(ctx, t.agentID, message)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("broadcast failed: %v", err), ExitCode: 1}, nil
	}
	return &types.ToolResult{Output: fmt.Sprintf("broadcast sent to %d agents", n), ExitCode: 0}, nil
}
