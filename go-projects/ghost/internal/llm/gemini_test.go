package llm

import (
	"reflect"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestGeminiParseResponse_ParallelSameFunctionUniqueIDs(t *testing.T) {
	p := &GeminiProvider{}
	raw := `{
  "candidates": [{
    "content": {
      "parts": [
        {"functionCall": {"name": "syscall.task.get", "args": {"id": "task-a"}}},
        {"functionCall": {"name": "syscall.task.get", "args": {"id": "task-b"}}}
      ]
    }
  }]
}`
	resp, err := p.parseResponse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) != 2 {
		t.Fatalf("tool calls: got %d want 2", len(resp.ToolCalls))
	}
	if got := resp.ToolCalls[0].ID; got != "call_syscall.task.get_0" {
		t.Errorf("first id: got %q want call_syscall.task.get_0", got)
	}
	if got := resp.ToolCalls[1].ID; got != "call_syscall.task.get_1" {
		t.Errorf("second id: got %q want call_syscall.task.get_1", got)
	}
	if resp.ToolCalls[0].Name != "syscall.task.get" || resp.ToolCalls[1].Name != "syscall.task.get" {
		t.Errorf("names: %#v", resp.ToolCalls)
	}
}

func TestGeminiParseResponse_UsesAPIFunctionCallIDs(t *testing.T) {
	p := &GeminiProvider{}
	raw := `{
  "candidates": [{
    "content": {
      "parts": [
        {"functionCall": {"id": "gemini-fc-1", "name": "syscall.knowledge.read", "args": {"id": "k1"}}},
        {"functionCall": {"id": "gemini-fc-2", "name": "syscall.task.get", "args": {"id": "t1"}}}
      ]
    }
  }]
}`
	resp, err := p.parseResponse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) != 2 {
		t.Fatalf("tool calls: got %d want 2", len(resp.ToolCalls))
	}
	if resp.ToolCalls[0].ID != "gemini-fc-1" {
		t.Errorf("first id: got %q want gemini-fc-1", resp.ToolCalls[0].ID)
	}
	if resp.ToolCalls[1].ID != "gemini-fc-2" {
		t.Errorf("second id: got %q want gemini-fc-2", resp.ToolCalls[1].ID)
	}
}

// TestGeminiBuildRequestBody_FunctionResponseGroupedAndUserRole verifies that
// parallel function responses (same assistant turn, multiple tool results) are
// combined into a single role:"user" content entry — not emitted as separate
// role:"function" entries. Gemini 3 requires this grouping and the correct role.
func TestGeminiBuildRequestBody_FunctionResponseGroupedAndUserRole(t *testing.T) {
	p := &GeminiProvider{}
	req := &types.ChatRequest{
		Messages: []types.Message{
			{Role: "user", Content: "hi"},
			{
				Role: "assistant",
				ToolCalls: []types.ToolCall{
					{ID: "gemini-fc-1", Name: "syscall.task.get", Params: map[string]any{"id": "a"}},
					{ID: "gemini-fc-2", Name: "syscall.task.get", Params: map[string]any{"id": "b"}},
				},
			},
			{Role: "tool", ToolName: "syscall.task.get", CallID: "gemini-fc-1", Content: "out-a"},
			{Role: "tool", ToolName: "syscall.task.get", CallID: "gemini-fc-2", Content: "out-b"},
		},
	}
	body := p.buildRequestBody(req)
	contents, ok := body["contents"].([]map[string]any)
	if !ok {
		t.Fatalf("contents not []map[string]any: %#v", body["contents"])
	}

	// Expect: user, model, user(grouped FRs) — exactly 3 entries.
	if len(contents) != 3 {
		t.Fatalf("expected 3 content entries (user, model, user-FRs), got %d: %#v", len(contents), contents)
	}

	frEntry := contents[2]
	if frEntry["role"] != "user" {
		t.Errorf("function-response entry role: got %q want \"user\"", frEntry["role"])
	}

	parts, ok := frEntry["parts"].([]map[string]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("expected 2 parts in grouped FR entry, got: %#v", frEntry["parts"])
	}

	// Verify both FRs are present by name, and that no "id" field is sent
	// (Gemini FunctionResponse schema does not have an id field).
	var gotNames []string
	for _, part := range parts {
		fr, ok := part["functionResponse"].(map[string]any)
		if !ok {
			t.Fatalf("part missing functionResponse: %#v", part)
		}
		if _, hasID := fr["id"]; hasID {
			t.Errorf("functionResponse must not contain 'id' field (not in Gemini schema): %#v", fr)
		}
		name, _ := fr["name"].(string)
		gotNames = append(gotNames, name)
	}
	wantNames := []string{"syscall.task.get", "syscall.task.get"}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Errorf("functionResponse names: got %#v want %#v", gotNames, wantNames)
	}
}

// TestGeminiBuildRequestBody_SequentialToolCallsOneEntryEach verifies that
// sequential tool calls (multi-step: each step has its own assistant+tool pair)
// produce one role:"user" content entry per step.
func TestGeminiBuildRequestBody_SequentialToolCallsOneEntryEach(t *testing.T) {
	p := &GeminiProvider{}
	req := &types.ChatRequest{
		Messages: []types.Message{
			{Role: "user", Content: "do stuff"},
			{
				Role:      "assistant",
				ToolCalls: []types.ToolCall{{ID: "fc-1", Name: "tool.a", Params: map[string]any{}}},
			},
			{Role: "tool", ToolName: "tool.a", CallID: "fc-1", Content: "result-a"},
			{
				Role:      "assistant",
				ToolCalls: []types.ToolCall{{ID: "fc-2", Name: "tool.b", Params: map[string]any{}}},
			},
			{Role: "tool", ToolName: "tool.b", CallID: "fc-2", Content: "result-b"},
		},
	}
	body := p.buildRequestBody(req)
	contents, ok := body["contents"].([]map[string]any)
	if !ok {
		t.Fatalf("contents not []map[string]any: %#v", body["contents"])
	}
	// user, model, user(FR-a), model, user(FR-b) = 5 entries
	if len(contents) != 5 {
		t.Fatalf("expected 5 content entries, got %d: %#v", len(contents), contents)
	}

	// entries 2 and 4 (0-indexed) are the tool-response entries
	for _, idx := range []int{2, 4} {
		c := contents[idx]
		if c["role"] != "user" {
			t.Errorf("contents[%d] role: got %q want \"user\"", idx, c["role"])
		}
		parts, ok := c["parts"].([]map[string]any)
		if !ok || len(parts) != 1 {
			t.Errorf("contents[%d] expected 1 FR part, got: %#v", idx, c["parts"])
		}
	}
}

// TestGeminiParseResponse_ThoughtPartFiltered verifies that parts with
// thought:true are not included in resp.Content (internal reasoning text
// must not be surfaced to the user).
func TestGeminiParseResponse_ThoughtPartFiltered(t *testing.T) {
	p := &GeminiProvider{}
	raw := `{
  "candidates": [{
    "content": {
      "parts": [
        {"text": "internal reasoning", "thought": true},
        {"text": "visible response"}
      ]
    }
  }]
}`
	resp, err := p.parseResponse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "visible response" {
		t.Errorf("content: got %q want %q", resp.Content, "visible response")
	}
}
