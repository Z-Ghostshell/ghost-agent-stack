package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// WorkspaceReader reads files from an agent workspace via a remote service.
type WorkspaceReader interface {
	ReadFile(ctx context.Context, agentID, path string) (string, error)
}

// ReadFileTool reads files scoped to the agent's workspace.
// When a WorkspaceReader is configured, file I/O is delegated to the
// toolbox-server (which handles shared-dir resolution and per-agent isolation).
// Otherwise it falls back to direct filesystem access for local development.
type ReadFileTool struct {
	agentID    string
	remote     WorkspaceReader
	baseDir    string            // used only when remote is nil
	sharedDirs map[string]string // used only when remote is nil
}

func NewReadFileTool(baseDir string, sharedDirs map[string]string) *ReadFileTool {
	return &ReadFileTool{baseDir: baseDir, sharedDirs: sharedDirs}
}

// NewRemoteReadFileTool creates a ReadFileTool backed by a remote workspace service.
func NewRemoteReadFileTool(client WorkspaceReader, agentID string) *ReadFileTool {
	return &ReadFileTool{remote: client, agentID: agentID}
}

func (t *ReadFileTool) Name() string        { return "workspace.read" }
func (t *ReadFileTool) Description() string { return "Read a file from the agent's workspace" }

func (t *ReadFileTool) Spec() types.ToolSpec {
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
			},
			"required": []string{"path"},
		},
	}
}

const maxReadBytes = 65536

func (t *ReadFileTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	path, ok := params["path"].(string)
	if !ok || path == "" {
		return nil, fmt.Errorf("workspace.read: 'path' parameter required")
	}

	if t.remote != nil {
		return t.executeRemote(ctx, path)
	}
	return t.executeLocal(path)
}

func (t *ReadFileTool) executeRemote(ctx context.Context, path string) (*types.ToolResult, error) {
	content, err := t.remote.ReadFile(ctx, t.agentID, path)
	if err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("read error: %v", err),
			ExitCode: 1,
		}, nil
	}
	return &types.ToolResult{Output: content, ExitCode: 0}, nil
}

func (t *ReadFileTool) executeLocal(path string) (*types.ToolResult, error) {
	clean := filepath.Clean(path)

	if resolved, ok := t.resolveShared(clean); ok {
		return t.readFile(resolved)
	}

	resolved := filepath.Join(t.baseDir, clean)
	if !isUnderDir(resolved, t.baseDir) {
		return &types.ToolResult{
			Output:   fmt.Sprintf("access denied: path %q is outside workspace", path),
			ExitCode: 1,
		}, nil
	}

	return t.readFile(resolved)
}

// resolveShared checks whether a cleaned path matches any shared directory,
// either by virtual prefix (e.g. "site-templates/foo") or by absolute physical
// path (e.g. "/mnt/shared-readonly/site-templates/foo").
func (t *ReadFileTool) resolveShared(clean string) (string, bool) {
	for prefix, physDir := range t.sharedDirs {
		if isUnderDir(clean, physDir) {
			return clean, true
		}
		rel, err := filepath.Rel(prefix, clean)
		if err == nil && !strings.HasPrefix(rel, "..") {
			resolved := filepath.Join(physDir, rel)
			if isUnderDir(resolved, physDir) {
				return resolved, true
			}
		}
	}
	return "", false
}

func (t *ReadFileTool) readFile(resolved string) (*types.ToolResult, error) {
	data, err := os.ReadFile(resolved)
	if err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("read error: %v", err),
			ExitCode: 1,
		}, nil
	}
	content := string(data)
	if len(content) > maxReadBytes {
		content = content[:maxReadBytes] + "\n... (truncated)"
	}
	return &types.ToolResult{Output: content, ExitCode: 0}, nil
}

func isUnderDir(resolved, dir string) bool {
	cleanDir := filepath.Clean(dir)
	return resolved == cleanDir || strings.HasPrefix(resolved, cleanDir+string(filepath.Separator))
}
