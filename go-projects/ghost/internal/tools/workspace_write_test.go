package tools_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

func TestWriteFileTool_SharedDirRejected(t *testing.T) {
	t.Parallel()
	workspace := t.TempDir()
	shared := map[string]string{"sites-template": "/mnt/shared/sites-template"}
	tool := tools.NewWriteFileTool(workspace, shared)

	res, err := tool.Execute(context.Background(), map[string]any{
		"path":    "sites-template/style/test.json",
		"content": "should not write",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode != 1 {
		t.Errorf("ExitCode = %d, want 1", res.ExitCode)
	}
	if !strings.Contains(res.Output, "read-only shared resource") {
		t.Errorf("Output = %q, want substring 'read-only shared resource'", res.Output)
	}
}

func TestWriteFileTool_WorkspaceStillWorks(t *testing.T) {
	t.Parallel()
	workspace := t.TempDir()
	shared := map[string]string{"sites-template": "/mnt/shared/sites-template"}
	tool := tools.NewWriteFileTool(workspace, shared)

	res, err := tool.Execute(context.Background(), map[string]any{
		"path":    "output/result.txt",
		"content": "hello",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0; output: %s", res.ExitCode, res.Output)
	}

	data, _ := os.ReadFile(filepath.Join(workspace, "output", "result.txt"))
	if string(data) != "hello" {
		t.Errorf("file content = %q, want %q", string(data), "hello")
	}
}

func TestWriteFileTool_NilSharedDirs(t *testing.T) {
	t.Parallel()
	workspace := t.TempDir()
	tool := tools.NewWriteFileTool(workspace, nil)

	res, err := tool.Execute(context.Background(), map[string]any{
		"path":    "test.txt",
		"content": "works",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0; output: %s", res.ExitCode, res.Output)
	}
}

func TestWriteFileTool_TraversalBlocked(t *testing.T) {
	t.Parallel()
	workspace := t.TempDir()
	tool := tools.NewWriteFileTool(workspace, nil)
	res, err := tool.Execute(context.Background(), map[string]any{
		"path":    "../../../tmp/evil.txt",
		"content": "bad",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode != 1 {
		t.Errorf("ExitCode = %d, want 1", res.ExitCode)
	}
}
