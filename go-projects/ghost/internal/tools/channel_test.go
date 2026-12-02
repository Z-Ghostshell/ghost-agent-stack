package tools_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

// stubWorkspaceFileReader stands in for the toolbox-server's /workspace/read.
type stubWorkspaceFileReader struct {
	content   string
	size      int
	err       error
	gotAgent  string
	gotPath   string
	callCount int
}

func (s *stubWorkspaceFileReader) ReadFileSized(_ context.Context, agentID, path string) (string, int, error) {
	s.callCount++
	s.gotAgent = agentID
	s.gotPath = path
	if s.err != nil {
		return "", 0, s.err
	}
	size := s.size
	if size == 0 {
		size = len(s.content)
	}
	return s.content, size, nil
}

func TestFileAttach_RemoteReadsThroughWorkspaceService(t *testing.T) {
	body := "author,body\nalice,hello\n"
	reader := &stubWorkspaceFileReader{content: body}
	tool := tools.NewRemoteChannelFileAttachTool(reader, "world5/ghostline")

	res, err := tool.Execute(context.Background(), map[string]any{
		"file_path": "/mnt/workspace/rows.csv",
		"filename":  "",
	})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, want 0: %s", res.ExitCode, res.Output)
	}
	// The mount prefix is the agent's view; the service is keyed on the relative path.
	if reader.gotPath != "rows.csv" {
		t.Fatalf("remote path = %q, want %q", reader.gotPath, "rows.csv")
	}
	if reader.gotAgent != "world5/ghostline" {
		t.Fatalf("agent id = %q", reader.gotAgent)
	}
	if len(res.Artifacts) != 1 {
		t.Fatalf("artifacts = %+v", res.Artifacts)
	}
	att := res.Artifacts[0]
	if string(att.Content) != body {
		t.Fatalf("inline content = %q, want %q", att.Content, body)
	}
	if att.FileName != "rows.csv" {
		t.Fatalf("file name = %q", att.FileName)
	}
	if att.FilePath != "/mnt/workspace/rows.csv" {
		t.Fatalf("file path = %q", att.FilePath)
	}
	if att.Size != int64(len(body)) {
		t.Fatalf("size = %d, want %d", att.Size, len(body))
	}
}

func TestFileAttach_RemoteAcceptsRelativePath(t *testing.T) {
	reader := &stubWorkspaceFileReader{content: "x"}
	tool := tools.NewRemoteChannelFileAttachTool(reader, "a1")

	res, err := tool.Execute(context.Background(), map[string]any{
		"file_path": "reports/rows.csv",
		"filename":  "table.csv",
	})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d: %s", res.ExitCode, res.Output)
	}
	if reader.gotPath != "reports/rows.csv" {
		t.Fatalf("remote path = %q", reader.gotPath)
	}
	if res.Artifacts[0].FileName != "table.csv" {
		t.Fatalf("filename override ignored: %+v", res.Artifacts[0])
	}
}

func TestFileAttach_RemoteReadErrorIsActionable(t *testing.T) {
	reader := &stubWorkspaceFileReader{err: fmt.Errorf("read error: no such file")}
	tool := tools.NewRemoteChannelFileAttachTool(reader, "a1")

	res, err := tool.Execute(context.Background(), map[string]any{
		"file_path": "missing.csv",
		"filename":  "",
	})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if res.ExitCode != 1 {
		t.Fatalf("exit = %d, want 1", res.ExitCode)
	}
	if !strings.Contains(res.Output, "workspace.write") {
		t.Fatalf("error does not point at workspace.write: %s", res.Output)
	}
	if len(res.Artifacts) != 0 {
		t.Fatalf("should not attach on error: %+v", res.Artifacts)
	}
}

// The workspace read endpoint truncates large files, so a partial read must be
// refused rather than attached as a silently clipped file.
func TestFileAttach_RemoteRefusesTruncatedRead(t *testing.T) {
	reader := &stubWorkspaceFileReader{content: "clipped...", size: 200_000}
	tool := tools.NewRemoteChannelFileAttachTool(reader, "a1")

	res, err := tool.Execute(context.Background(), map[string]any{
		"file_path": "big.csv",
		"filename":  "",
	})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if res.ExitCode != 1 {
		t.Fatalf("exit = %d, want 1: %s", res.ExitCode, res.Output)
	}
	if !strings.Contains(res.Output, "syscall.vault.write") {
		t.Fatalf("error does not offer the vault fallback: %s", res.Output)
	}
	if len(res.Artifacts) != 0 {
		t.Fatalf("should not attach a truncated file: %+v", res.Artifacts)
	}
}

func TestFileAttach_LocalRejectsPathOutsideWorkspace(t *testing.T) {
	res, err := tools.NewChannelFileAttachTool().Execute(context.Background(), map[string]any{
		"file_path": "/etc/passwd",
		"filename":  "",
	})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if res.ExitCode != 1 {
		t.Fatalf("exit = %d, want 1", res.ExitCode)
	}
	if !strings.Contains(res.Output, "/mnt/workspace/") {
		t.Fatalf("unexpected error: %s", res.Output)
	}
}
