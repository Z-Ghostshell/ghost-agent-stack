package llm

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Z-Ghostshell/ghost/pkg/types"
)

func TestOpenAIBuildRequestBody_WireToolNames(t *testing.T) {
	p := &OpenAIProvider{}
	req := &types.ChatRequest{
		Tools: []types.ToolSpec{
			{
				Name:        "syscall.task.get",
				Description: "get task",
				Parameters:  map[string]any{"type": "object"},
			},
			{Name: "tool.fetch", Description: "http", Parameters: map[string]any{"type": "object"}},
		},
	}
	body, wireToCanonical := p.buildRequestBody(req)
	raw, err := json.Marshal(body["tools"])
	if err != nil {
		t.Fatal(err)
	}
	var tools []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &tools); err != nil {
		t.Fatal(err)
	}
	if len(tools) != 2 {
		t.Fatalf("tools len: %d", len(tools))
	}
	if got := tools[0].Function.Name; got != "syscall_task_get" {
		t.Errorf("first tool wire name: got %q want syscall_task_get", got)
	}
	if got := tools[1].Function.Name; got != "tool_fetch" {
		t.Errorf("second tool wire name: got %q want tool_fetch", got)
	}
	if wireToCanonical["syscall_task_get"] != "syscall.task.get" {
		t.Errorf("wire map: %#v", wireToCanonical)
	}
	if wireToCanonical["tool_fetch"] != "tool.fetch" {
		t.Errorf("wire map tool_fetch: %#v", wireToCanonical)
	}
}

func TestEnsureStrictJSONSchemaObjects_AdditionalPropertiesFalse(t *testing.T) {
	raw := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name": map[string]any{"type": "string"},
			"nested": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"inner": map[string]any{"type": "string"},
				},
			},
		},
		"required": []string{"name"},
	}
	out := ensureStrictJSONSchemaObjects(raw).(map[string]any)
	if out["additionalProperties"] != false {
		t.Fatalf("root additionalProperties: got %#v", out["additionalProperties"])
	}
	nested := out["properties"].(map[string]any)["nested"].(map[string]any)
	if nested["additionalProperties"] != false {
		t.Fatalf("nested additionalProperties: got %#v", nested["additionalProperties"])
	}

	wantRootReq := []string{"name", "nested"}
	if gotReq, ok := out["required"].([]string); !ok || !reflect.DeepEqual(gotReq, wantRootReq) {
		t.Fatalf("root required: got %#v want %v", out["required"], wantRootReq)
	}
	wantNestedReq := []string{"inner"}
	if gotReq, ok := nested["required"].([]string); !ok || !reflect.DeepEqual(gotReq, wantNestedReq) {
		t.Fatalf("nested required: got %#v want %v", nested["required"], wantNestedReq)
	}
}

func TestEnsureStrictJSONSchemaObjects_RequiredAutoFilled(t *testing.T) {
	t.Run("no required field", func(t *testing.T) {
		raw := map[string]any{
			"type": "object",
			"properties": map[string]any{
				"key": map[string]any{"type": "string"},
			},
		}
		out := ensureStrictJSONSchemaObjects(raw).(map[string]any)
		got, ok := out["required"].([]string)
		if !ok || !reflect.DeepEqual(got, []string{"key"}) {
			t.Fatalf("required: got %#v want [key]", out["required"])
		}
	})

	t.Run("partial required overwritten", func(t *testing.T) {
		raw := map[string]any{
			"type": "object",
			"properties": map[string]any{
				"a": map[string]any{"type": "string"},
				"b": map[string]any{"type": "string"},
				"c": map[string]any{"type": "string"},
			},
			"required": []string{"a"},
		}
		out := ensureStrictJSONSchemaObjects(raw).(map[string]any)
		got, ok := out["required"].([]string)
		if !ok || !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
			t.Fatalf("required: got %#v want [a b c]", out["required"])
		}
	})

	t.Run("empty properties no required", func(t *testing.T) {
		raw := map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		}
		out := ensureStrictJSONSchemaObjects(raw).(map[string]any)
		if _, exists := out["required"]; exists {
			t.Fatalf("required should not be set on empty properties: got %#v", out["required"])
		}
	})

	t.Run("object without properties untouched", func(t *testing.T) {
		raw := map[string]any{
			"type": "object",
		}
		out := ensureStrictJSONSchemaObjects(raw).(map[string]any)
		if _, exists := out["required"]; exists {
			t.Fatalf("required should not be set without properties: got %#v", out["required"])
		}
	})

	t.Run("open_object_property_omitted_from_required", func(t *testing.T) {
		// Matches fetch tool: headers is type object without properties — OpenAI strict
		// rejects listing it in "required" ("Extra required key 'headers'").
		raw := map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{"type": "string"},
				"headers": map[string]any{
					"type":        "object",
					"description": "HTTP headers as key-value string pairs",
				},
			},
		}
		out := ensureStrictJSONSchemaObjects(raw).(map[string]any)
		got, ok := out["required"].([]string)
		if !ok || !reflect.DeepEqual(got, []string{"url"}) {
			t.Fatalf("required: got %#v want [url]", out["required"])
		}
	})
}

func TestOpenAIBuildRequestBody_StrictToolParams_NormalizesSchema(t *testing.T) {
	p := &OpenAIProvider{}
	req := &types.ChatRequest{
		StrictToolParams: true,
		Tools: []types.ToolSpec{
			{
				Name:        "schedule.at",
				Description: "schedule a one-time wake-up",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name":     map[string]any{"type": "string"},
						"duration": map[string]any{"type": "string"},
					},
					"required": []string{"name", "duration"},
				},
			},
		},
	}
	body, _ := p.buildRequestBody(req)
	tools := body["tools"].([]map[string]any)
	params := tools[0]["function"].(map[string]any)["parameters"].(map[string]any)
	if params["additionalProperties"] != false {
		t.Fatalf("strict params missing additionalProperties false: %#v", params["additionalProperties"])
	}
}

func TestOpenAIBuildRequestBody_MaxCompletionTokensForGPT5(t *testing.T) {
	p := &OpenAIProvider{model: "gpt-4o"}
	req := &types.ChatRequest{
		Model:     "gpt-5.4",
		MaxTokens: 4096,
	}
	body, _ := p.buildRequestBody(req)
	if _, ok := body["max_tokens"]; ok {
		t.Fatalf("gpt-5 model should not set max_tokens: %#v", body["max_tokens"])
	}
	if got := body["max_completion_tokens"]; got != 4096 {
		t.Fatalf("max_completion_tokens: got %#v want 4096", got)
	}
}

func TestOpenAIBuildRequestBody_EncodesToolMessages(t *testing.T) {
	p := &OpenAIProvider{}
	req := &types.ChatRequest{
		Messages: []types.Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "hi"},
			{
				Role:    "assistant",
				Content: "",
				ToolCalls: []types.ToolCall{
					{ID: "call_1", Name: "tool.fetch", Params: map[string]any{"url": "https://x"}},
				},
			},
			{Role: "tool", CallID: "call_1", Content: "ok", ToolName: "tool.fetch"},
		},
	}
	body, _ := p.buildRequestBody(req)
	msgs := body["messages"].([]map[string]any)
	if len(msgs) != 4 {
		t.Fatalf("messages len: %d", len(msgs))
	}
	assistant := msgs[2]
	if assistant["role"] != "assistant" {
		t.Fatalf("assistant role: %#v", assistant["role"])
	}
	toolCalls, ok := assistant["tool_calls"].([]map[string]any)
	if !ok || len(toolCalls) != 1 {
		t.Fatalf("tool_calls: %#v", assistant["tool_calls"])
	}
	fn := toolCalls[0]["function"].(map[string]any)
	if fn["name"] != "tool_fetch" {
		t.Fatalf("wire name: %#v", fn["name"])
	}
	toolMsg := msgs[3]
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "call_1" {
		t.Fatalf("tool message: %#v", toolMsg)
	}
}

func TestOpenAIBuildRequestBody_MaxTokensForGPT4(t *testing.T) {
	p := &OpenAIProvider{model: "gpt-4o"}
	req := &types.ChatRequest{
		Model:     "gpt-4o",
		MaxTokens: 2048,
	}
	body, _ := p.buildRequestBody(req)
	if _, ok := body["max_completion_tokens"]; ok {
		t.Fatalf("gpt-4o should not set max_completion_tokens")
	}
	if got := body["max_tokens"]; got != 2048 {
		t.Fatalf("max_tokens: got %#v want 2048", got)
	}
}

func TestOpenAIParseResponse_UnwireToolName(t *testing.T) {
	p := &OpenAIProvider{}
	data := []byte(`{
  "choices": [{
    "message": {
      "content": "",
      "tool_calls": [{
        "id": "call_1",
        "function": {"name": "syscall_task_get", "arguments": "{}"}
      }]
    }
  }],
  "usage": {"prompt_tokens": 1, "completion_tokens": 2}
}`)
	resp, err := p.parseResponse(data, map[string]string{"syscall_task_get": "syscall.task.get"})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "syscall.task.get" {
		t.Fatalf("tool calls: %+v", resp.ToolCalls)
	}
}
