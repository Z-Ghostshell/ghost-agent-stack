package tools

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/promptdebug"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// maxCursorCLIPromptDebugStdout is the max size of sandbox.stdout stored in the JSON dump.
const maxCursorCLIPromptDebugStdout = 2 << 20 // 2 MiB

type cursorCLIPromptDump struct {
	AgentID            string           `json:"agent_id"`
	ToolName           string           `json:"tool_name"`
	Timestamp          time.Time        `json:"timestamp"`
	Status             string           `json:"status"` // SUC or FAILED
	Input              map[string]any   `json:"input"`
	UserPrompt         string           `json:"user_prompt,omitempty"`
	StreamRawLines     []string         `json:"stream_raw_lines"`
	StreamProgress     []string         `json:"stream_progress"`
	Sandbox            cursorCLISandbox `json:"sandbox"`
	OrchestratorOutput string           `json:"orchestrator_output"`
	Artifacts          []cursorCLIArt   `json:"artifacts,omitempty"`
	SandboxStdoutTrunc bool             `json:"sandbox_stdout_truncated,omitempty"`
}

type cursorCLISandbox struct {
	ExitCode    int    `json:"exit_code"`
	DurationMs  int64  `json:"duration_ms,omitempty"`
	Stderr      string `json:"stderr,omitempty"`
	Stdout      string `json:"stdout,omitempty"`
	StdoutBytes int    `json:"stdout_bytes,omitempty"`
}

type cursorCLIArt struct {
	Path     string `json:"path"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

func dumpCursorCLIPrompt(
	agentID, toolName, promptDebugRoot string,
	params map[string]any,
	streamRaw, streamProgress []string,
	result *sandbox.Result,
	orchestratorOutput string,
	artifacts []types.Attachment,
) {
	if promptDebugRoot == "" || agentID == "" || result == nil {
		return
	}
	now := time.Now()
	ts := now.Format("20060102-150405.000")
	dayKey := ts[:8]
	if len(dayKey) != 8 {
		dayKey = now.Format("20060102")
	}
	dir := filepath.Join(promptDebugRoot, promptdebug.CursorCLISubdir, agentID, dayKey)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		slog.Error("cursor-cli prompt debug: mkdir failed", "error", err)
		return
	}

	status := "SUC"
	if result.ExitCode != 0 {
		status = "FAILED"
	}
	filename := ts + "-" + status + ".json"

	userPrompt, _ := params["args"].(string)

	inputCopy := make(map[string]any, len(params))
	for k, v := range params {
		inputCopy[k] = v
	}

	stdout := result.Stdout
	trunc := false
	if len(stdout) > maxCursorCLIPromptDebugStdout {
		stdout = stdout[:maxCursorCLIPromptDebugStdout]
		trunc = true
	}

	dump := cursorCLIPromptDump{
		AgentID:            agentID,
		ToolName:           toolName,
		Timestamp:          now,
		Status:             status,
		Input:              inputCopy,
		UserPrompt:         userPrompt,
		StreamRawLines:     streamRaw,
		StreamProgress:     streamProgress,
		OrchestratorOutput: orchestratorOutput,
		Sandbox: cursorCLISandbox{
			ExitCode:    result.ExitCode,
			DurationMs:  result.Duration.Milliseconds(),
			Stderr:      result.Stderr,
			Stdout:      stdout,
			StdoutBytes: len(result.Stdout),
		},
		SandboxStdoutTrunc: trunc,
	}
	for _, a := range artifacts {
		dump.Artifacts = append(dump.Artifacts, cursorCLIArt{
			Path:     a.FilePath,
			FileName: a.FileName,
			MimeType: a.MimeType,
			Size:     a.Size,
		})
	}

	data, err := json.MarshalIndent(dump, "", "  ")
	if err != nil {
		slog.Error("cursor-cli prompt debug: marshal failed", "error", err)
		return
	}
	path := filepath.Join(dir, filename)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		slog.Error("cursor-cli prompt debug: write failed", "error", err)
	}
}

// splitStdoutLines splits s into lines for non-streaming cursor output (progress extraction).
func splitStdoutLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
