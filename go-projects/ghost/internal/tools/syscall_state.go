package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/world"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// WorldStateReadTool reads a key (or all keys) from the shared world state.
type WorldStateReadTool struct {
	state *world.State
}

func NewWorldStateReadTool(state *world.State) *WorldStateReadTool {
	return &WorldStateReadTool{state: state}
}

func (t *WorldStateReadTool) Name() string { return "syscall.state.read" }
func (t *WorldStateReadTool) Description() string {
	return "Read from shared world state. Omit key to get all state."
}

func (t *WorldStateReadTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"key": map[string]any{
					"type":        "string",
					"description": "Key to read. Omit to return all world state.",
				},
			},
		},
	}
}

func (t *WorldStateReadTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	key, _ := params["key"].(string)

	if key == "" {
		all := t.state.GetAll()
		raw, err := json.MarshalIndent(all, "", "  ")
		if err != nil {
			return &types.ToolResult{Output: fmt.Sprintf("error marshaling state: %v", err), ExitCode: 1}, nil
		}
		return &types.ToolResult{Output: string(raw), ExitCode: 0}, nil
	}

	val, ok := t.state.Get(key)
	if !ok {
		return &types.ToolResult{Output: fmt.Sprintf("key %q not found", key), ExitCode: 1}, nil
	}
	return &types.ToolResult{Output: val, ExitCode: 0}, nil
}

// WorldStateWriteTool writes a key-value pair to the shared world state.
type WorldStateWriteTool struct {
	state *world.State
}

func NewWorldStateWriteTool(state *world.State) *WorldStateWriteTool {
	return &WorldStateWriteTool{state: state}
}

func (t *WorldStateWriteTool) Name() string { return "syscall.state.write" }
func (t *WorldStateWriteTool) Description() string {
	return "Write a key-value pair to shared world state"
}

func (t *WorldStateWriteTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"key": map[string]any{
					"type":        "string",
					"description": "The key to set",
				},
				"value": map[string]any{
					"type":        "string",
					"description": "The value to store",
				},
			},
			"required": []string{"key", "value"},
		},
	}
}

func (t *WorldStateWriteTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	key, _ := params["key"].(string)
	value, _ := params["value"].(string)

	if key == "" {
		return &types.ToolResult{Output: "key is required", ExitCode: 1}, nil
	}

	if err := t.state.Set(key, value); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("error writing state: %v", err), ExitCode: 1}, nil
	}
	return &types.ToolResult{Output: fmt.Sprintf("set %q = %q", key, value), ExitCode: 0}, nil
}

// WorldStateClaimTool atomically creates a shared state key.
type WorldStateClaimTool struct {
	state *world.State
}

func NewWorldStateClaimTool(state *world.State) *WorldStateClaimTool {
	return &WorldStateClaimTool{state: state}
}

func (t *WorldStateClaimTool) Name() string { return "syscall.state.claim" }
func (t *WorldStateClaimTool) Description() string {
	return "Atomically create a shared world-state key only when it does not exist"
}

func (t *WorldStateClaimTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"key": map[string]any{
					"type":        "string",
					"description": "The key to create",
				},
				"value": map[string]any{
					"type":        "string",
					"description": "The initial value to store",
				},
			},
			"required": []string{"key", "value"},
		},
	}
}

func (t *WorldStateClaimTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	key, _ := params["key"].(string)
	value, _ := params["value"].(string)
	if key == "" {
		return &types.ToolResult{Output: "key is required", ExitCode: 1}, nil
	}

	created, err := t.state.SetIfAbsent(key, value)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("error claiming state: %v", err), ExitCode: 1}, nil
	}
	if !created {
		return &types.ToolResult{Output: fmt.Sprintf("key %q already exists; claim denied", key), ExitCode: 1}, nil
	}
	return &types.ToolResult{Output: fmt.Sprintf("claimed %q", key), ExitCode: 0}, nil
}
