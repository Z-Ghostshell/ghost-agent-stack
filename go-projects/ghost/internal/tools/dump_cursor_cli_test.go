package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/promptdebug"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestDumpCursorCLIPrompt_writesJSON(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	res := &sandbox.Result{
		Stdout:   `{"type":"result","result":"done"}` + "\n",
		Stderr:   "",
		ExitCode: 0,
		Duration: 1500 * time.Millisecond,
	}
	dumpCursorCLIPrompt("my-agent", "devtools.cursor-agent", root,
		map[string]any{"args": "fix the bug"},
		[]string{`{"type":"result","result":"done"}`},
		[]string{"✓ done"},
		res,
		"compact output",
		[]types.Attachment{{FilePath: "/tmp/x", FileName: "x", MimeType: "text/plain", Size: 3}},
	)

	matches, err := filepath.Glob(filepath.Join(root, promptdebug.CursorCLISubdir, "my-agent", "*", "*.json"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("glob: err=%v matches=%v", err, matches)
	}
	b, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		AgentID            string   `json:"agent_id"`
		ToolName           string   `json:"tool_name"`
		UserPrompt         string   `json:"user_prompt"`
		StreamRawLines     []string `json:"stream_raw_lines"`
		StreamProgress     []string `json:"stream_progress"`
		OrchestratorOutput string   `json:"orchestrator_output"`
		Sandbox            struct {
			ExitCode int `json:"exit_code"`
		} `json:"sandbox"`
		Artifacts []struct {
			FileName string `json:"file_name"`
		} `json:"artifacts"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.AgentID != "my-agent" || out.ToolName != "devtools.cursor-agent" {
		t.Fatalf("metadata: %+v", out)
	}
	if out.UserPrompt != "fix the bug" || out.OrchestratorOutput != "compact output" {
		t.Fatalf("prompt/output: %+v", out)
	}
	if out.Sandbox.ExitCode != 0 || len(out.StreamRawLines) != 1 || len(out.StreamProgress) != 1 {
		t.Fatalf("stream/sandbox: %#v", out)
	}
	if len(out.Artifacts) != 1 || out.Artifacts[0].FileName != "x" {
		t.Fatalf("artifacts: %+v", out.Artifacts)
	}
}
