package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// WorkspaceWriter writes files to an agent workspace via a remote service.
type WorkspaceWriter interface {
	WriteFile(ctx context.Context, agentID, path, content string) (int, error)
}

// WriteFileTool writes files scoped to the agent's workspace.
// When a WorkspaceWriter is configured, file I/O is delegated to the
// toolbox-server. Otherwise it falls back to direct filesystem access.
type WriteFileTool struct {
	agentID    string
	remote     WorkspaceWriter
	baseDir    string            // used only when remote is nil
	sharedDirs map[string]string // used only when remote is nil
}

func NewWriteFileTool(baseDir string, sharedDirs map[string]string) *WriteFileTool {
	return &WriteFileTool{baseDir: baseDir, sharedDirs: sharedDirs}
}

// NewRemoteWriteFileTool creates a WriteFileTool backed by a remote workspace service.
func NewRemoteWriteFileTool(client WorkspaceWriter, agentID string) *WriteFileTool {
	return &WriteFileTool{remote: client, agentID: agentID}
}

func (t *WriteFileTool) Name() string { return "workspace.write" }
func (t *WriteFileTool) Description() string {
	return "Write content to a file in the agent's workspace"
}

func (t *WriteFileTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{
					"type":        "string",
					"description": "Path to the file, relative to the agent's workspace",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "Content to write to the file",
				},
			},
			"required": []string{"path", "content"},
		},
	}
}

func (t *WriteFileTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	path, ok := params["path"].(string)
	if !ok || path == "" {
		return nil, fmt.Errorf("workspace.write: 'path' parameter required")
	}
	content, ok := params["content"].(string)
	if !ok {
		return nil, fmt.Errorf("workspace.write: 'content' parameter required")
	}

	if t.remote != nil {
		return t.executeRemote(ctx, path, content)
	}
	return t.executeLocal(path, content)
}

func (t *WriteFileTool) executeRemote(ctx context.Context, path, content string) (*types.ToolResult, error) {
	n, err := t.remote.WriteFile(ctx, t.agentID, path, content)
	if err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("write error: %v", err),
			ExitCode: 1,
		}, nil
	}
	return &types.ToolResult{
		Output:   fmt.Sprintf("wrote %d bytes to %s", n, path),
		ExitCode: 0,
	}, nil
}

func (t *WriteFileTool) executeLocal(path, content string) (*types.ToolResult, error) {
	clean := filepath.Clean(path)

	for prefix, physDir := range t.sharedDirs {
		isShared := isUnderDir(clean, physDir)
		if !isShared {
			rel, err := filepath.Rel(prefix, clean)
			isShared = err == nil && !strings.HasPrefix(rel, "..")
		}
		if isShared {
			return &types.ToolResult{
				Output:   fmt.Sprintf("access denied: %q is a read-only shared resource", prefix),
				ExitCode: 1,
			}, nil
		}
	}

	resolved := filepath.Join(t.baseDir, clean)
	if !isUnderDir(resolved, t.baseDir) {
		return &types.ToolResult{
			Output:   fmt.Sprintf("access denied: path %q is outside workspace", path),
			ExitCode: 1,
		}, nil
	}

	if err := os.MkdirAll(filepath.Dir(resolved), 0o755); err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("mkdir error: %v", err),
			ExitCode: 1,
		}, nil
	}

	if err := os.WriteFile(resolved, []byte(content), 0o644); err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("write error: %v", err),
			ExitCode: 1,
		}, nil
	}

	return &types.ToolResult{
		Output:   fmt.Sprintf("wrote %d bytes to %s", len(content), path),
		ExitCode: 0,
	}, nil
}
