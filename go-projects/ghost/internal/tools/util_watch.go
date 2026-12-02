package tools

import (
	"context"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// WatchFileTool registers a file-watch condition on the agent's tick loop.
// Stub: requires condition registry and fsnotify integration.
type WatchFileTool struct{}

func NewWatchFileTool() *WatchFileTool { return &WatchFileTool{} }

func (t *WatchFileTool) Name() string        { return "util.watch" }
func (t *WatchFileTool) Description() string { return "Watch a file or directory for changes" }

func (t *WatchFileTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{
					"type":        "string",
					"description": "Path to the file or directory to watch",
				},
			},
			"required": []string{"path"},
		},
	}
}

func (t *WatchFileTool) Execute(_ context.Context, _ map[string]any) (*types.ToolResult, error) {
	return &types.ToolResult{
		Output:   "util.watch: not yet implemented (requires condition registry)",
		ExitCode: 1,
	}, nil
}
