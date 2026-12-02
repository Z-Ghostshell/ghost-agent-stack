package tools

import (
	"strings"
	"testing"
)

func TestExtractCursorResult_Success(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"abc","cwd":"/workspace/artifact-repo"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"Create a page"}]}}`,
		`{"type":"thinking","subtype":"delta","text":"Let me think..."}`,
		`{"type":"thinking","subtype":"delta","text":" about this task."}`,
		`{"type":"tool_call","subtype":"started","tool_call":{"readToolCall":{"args":{"path":"/workspace/artifact-repo/site/index.html"}}}}`,
		`{"type":"tool_call","subtype":"completed","tool_call":{"readToolCall":{"result":{"success":{"content":"<html>...</html>"}}}}}`,
		`{"type":"tool_call","subtype":"started","tool_call":{"readToolCall":{"args":{"path":"/workspace/artifact-repo/site/style.css"}}}}`,
		`{"type":"tool_call","subtype":"completed","tool_call":{"readToolCall":{}}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Creating the page now."}]}}`,
		`{"type":"tool_call","subtype":"started","tool_call":{"editToolCall":{"args":{"path":"/workspace/artifact-repo/site/technologies.html"}}}}`,
		`{"type":"tool_call","subtype":"completed","tool_call":{"editToolCall":{}}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Created technologies.html with matching layout.","duration_ms":13420,"usage":{"outputTokens":1028}}`,
	}, "\n")

	got := ExtractCursorResult(ndjson)

	if !strings.Contains(got, "completed successfully") {
		t.Errorf("expected 'completed successfully', got:\n%s", got)
	}
	if !strings.Contains(got, "13.4s") {
		t.Errorf("expected duration '13.4s', got:\n%s", got)
	}
	if !strings.Contains(got, "1028 output tokens") {
		t.Errorf("expected '1028 output tokens', got:\n%s", got)
	}
	if !strings.Contains(got, "site/index.html") {
		t.Errorf("expected 'site/index.html' in files read, got:\n%s", got)
	}
	if !strings.Contains(got, "site/style.css") {
		t.Errorf("expected 'site/style.css' in files read, got:\n%s", got)
	}
	if !strings.Contains(got, "site/technologies.html") {
		t.Errorf("expected 'site/technologies.html' in files written, got:\n%s", got)
	}
	if !strings.Contains(got, "Created technologies.html") {
		t.Errorf("expected result text, got:\n%s", got)
	}
	if strings.Contains(got, "thinking") || strings.Contains(got, "Let me think") {
		t.Errorf("thinking deltas should be filtered, got:\n%s", got)
	}
	if strings.Contains(got, "<html>") {
		t.Errorf("file contents should not appear in output, got:\n%s", got)
	}
}

func TestExtractCursorResult_Error(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"abc"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"Fix bugs"}]}}`,
		`{"type":"result","subtype":"error","is_error":true,"result":"Failed to parse input file.","duration_ms":2500}`,
	}, "\n")

	got := ExtractCursorResult(ndjson)

	if !strings.Contains(got, "failed") {
		t.Errorf("expected 'failed', got:\n%s", got)
	}
	if !strings.Contains(got, "2.5s") {
		t.Errorf("expected duration '2.5s', got:\n%s", got)
	}
	if !strings.Contains(got, "Failed to parse input file") {
		t.Errorf("expected error text in result, got:\n%s", got)
	}
}

func TestExtractCursorResult_Truncated(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"abc"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"Build page"}]}}`,
		`{"type":"tool_call","subtype":"started","tool_call":{"readToolCall":{"args":{"path":"/workspace/artifact-repo/site/index.html"}}}}`,
		`{"type":"tool_call","subtype":"completed","tool_call":{"readToolCall":{}}}`,
		`{"type":"tool_call","subtype":"started","tool_call":{"editToolCall":{"args":{"path":"/workspace/artifact-repo/site/new.html"}}}}`,
		`{"type":"thinking","subtype":"delta","text":"still writing..."}`,
	}, "\n")

	got := ExtractCursorResult(ndjson)

	if !strings.Contains(got, "no result event") {
		t.Errorf("expected truncation message, got:\n%s", got)
	}
	if !strings.Contains(got, "site/index.html") {
		t.Errorf("expected read file path, got:\n%s", got)
	}
	if !strings.Contains(got, "site/new.html") {
		t.Errorf("expected written file path, got:\n%s", got)
	}
}

func TestExtractCursorResult_NonNDJSON(t *testing.T) {
	got := ExtractCursorResult("This is plain text output from claude-agent.\nNo JSON here.")
	if got != "" {
		t.Errorf("expected empty string for non-NDJSON, got: %q", got)
	}
}

func TestExtractCursorResult_Empty(t *testing.T) {
	got := ExtractCursorResult("")
	if got != "" {
		t.Errorf("expected empty string for empty input, got: %q", got)
	}
}

func TestExtractCursorResult_ShellCommands(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"abc"}`,
		`{"type":"tool_call","subtype":"started","tool_call":{"shellToolCall":{"args":{"command":"npm install"}}}}`,
		`{"type":"tool_call","subtype":"completed","tool_call":{"shellToolCall":{}}}`,
		`{"type":"tool_call","subtype":"started","tool_call":{"shellToolCall":{"args":{"command":"npm test"}}}}`,
		`{"type":"tool_call","subtype":"completed","tool_call":{"shellToolCall":{}}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"All tests pass.","duration_ms":8000,"usage":{"outputTokens":200}}`,
	}, "\n")

	got := ExtractCursorResult(ndjson)

	if !strings.Contains(got, "npm install") {
		t.Errorf("expected shell command 'npm install', got:\n%s", got)
	}
	if !strings.Contains(got, "npm test") {
		t.Errorf("expected shell command 'npm test', got:\n%s", got)
	}
	if !strings.Contains(got, "All tests pass") {
		t.Errorf("expected result text, got:\n%s", got)
	}
}

func TestExtractCursorResult_DeduplicatesFiles(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"abc"}`,
		`{"type":"tool_call","subtype":"started","tool_call":{"readToolCall":{"args":{"path":"/workspace/artifact-repo/site/index.html"}}}}`,
		`{"type":"tool_call","subtype":"started","tool_call":{"readToolCall":{"args":{"path":"/workspace/artifact-repo/site/index.html"}}}}`,
		`{"type":"tool_call","subtype":"started","tool_call":{"editToolCall":{"args":{"path":"/workspace/artifact-repo/site/index.html"}}}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Done.","duration_ms":5000}`,
	}, "\n")

	got := ExtractCursorResult(ndjson)

	readCount := strings.Count(got, "site/index.html")
	// Should appear once in reads and once in writes, not more
	if readCount > 2 {
		t.Errorf("expected deduplicated paths (at most 2 occurrences), found %d in:\n%s", readCount, got)
	}
}

func TestExtractCursorResult_WorkspacePathStripping(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"abc"}`,
		`{"type":"tool_call","subtype":"started","tool_call":{"readToolCall":{"args":{"path":"/workspace/artifact-repo/common/config.json"}}}}`,
		`{"type":"tool_call","subtype":"started","tool_call":{"editToolCall":{"args":{"path":"/workspace/myproject/src/main.go"}}}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Done.","duration_ms":1000}`,
	}, "\n")

	got := ExtractCursorResult(ndjson)

	if strings.Contains(got, "/workspace/artifact-repo/") {
		t.Errorf("should strip /workspace/artifact-repo/ prefix, got:\n%s", got)
	}
	if !strings.Contains(got, "common/config.json") {
		t.Errorf("expected 'common/config.json', got:\n%s", got)
	}
	if strings.Contains(got, "/workspace/myproject/") {
		t.Errorf("should strip /workspace/ prefix, got:\n%s", got)
	}
	if !strings.Contains(got, "myproject/src/main.go") {
		t.Errorf("expected 'myproject/src/main.go', got:\n%s", got)
	}
}

func TestIsCodingAgent(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"devtools.cursor-agent", true},
		{"devtools.claude-agent", true},
		{"devtools.repo-git", false},
		{"universe.multimodal-cli", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := isCodingAgent(tt.name); got != tt.want {
			t.Errorf("isCodingAgent(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}
