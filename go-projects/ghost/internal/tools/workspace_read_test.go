package tools_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

func TestReadFileTool_SharedDir(t *testing.T) {
	t.Parallel()

	workspace := t.TempDir()
	sharedDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(sharedDir, "foo.json"), []byte(`{"ok":true}`), 0o644); err != nil {
		t.Fatalf("setup: write foo.json: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(sharedDir, "sub"), 0o755); err != nil {
		t.Fatalf("setup: mkdir sub: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sharedDir, "sub", "bar.txt"), []byte("bar"), 0o644); err != nil {
		t.Fatalf("setup: write bar.txt: %v", err)
	}

	shared := map[string]string{"sites-template": sharedDir}
	tool := tools.NewReadFileTool(workspace, shared)

	tests := []struct {
		name     string
		path     string
		wantCode int
		wantSub  string
	}{
		{
			name:     "read shared file",
			path:     "sites-template/foo.json",
			wantCode: 0,
			wantSub:  `{"ok":true}`,
		},
		{
			name:     "read shared nested file",
			path:     "sites-template/sub/bar.txt",
			wantCode: 0,
			wantSub:  "bar",
		},
		{
			name:     "shared dir traversal blocked",
			path:     "sites-template/../../etc/passwd",
			wantCode: 1,
		},
		{
			name:     "shared file not found",
			path:     "sites-template/missing.json",
			wantCode: 1,
			wantSub:  "read error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := tool.Execute(context.Background(), map[string]any{"path": tt.path})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.ExitCode != tt.wantCode {
				t.Errorf("ExitCode = %d, want %d; output: %s", res.ExitCode, tt.wantCode, res.Output)
			}
			if tt.wantSub != "" && res.ExitCode == 0 {
				if res.Output != tt.wantSub {
					t.Errorf("Output = %q, want %q", res.Output, tt.wantSub)
				}
			}
		})
	}
}

func TestReadFileTool_WorkspaceStillWorks(t *testing.T) {
	t.Parallel()
	workspace := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspace, "agent.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("setup: write agent.txt: %v", err)
	}

	tool := tools.NewReadFileTool(workspace, nil)
	res, err := tool.Execute(context.Background(), map[string]any{"path": "agent.txt"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0; output: %s", res.ExitCode, res.Output)
	}
	if res.Output != "hello" {
		t.Errorf("Output = %q, want %q", res.Output, "hello")
	}
}

func TestReadFileTool_WorkspaceTraversalBlocked(t *testing.T) {
	t.Parallel()
	workspace := t.TempDir()
	tool := tools.NewReadFileTool(workspace, nil)
	res, err := tool.Execute(context.Background(), map[string]any{"path": "../../../etc/passwd"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode != 1 {
		t.Errorf("ExitCode = %d, want 1", res.ExitCode)
	}
}
