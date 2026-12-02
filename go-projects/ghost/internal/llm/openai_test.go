package llm

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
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
	if tools[0]["function"].(map[string]any)["strict"] != true {
		t.Fatalf("expected strict true on closed schema")
	}
}

func TestOpenAIBuildRequestBody_StrictToolParams_SkipsOpenMap(t *testing.T) {
	p := &OpenAIProvider{}
	headers := map[string]any{
		"type":        "object",
		"description": "HTTP headers as key-value string pairs",
	}
	req := &types.ChatRequest{
		StrictToolParams: true,
		Tools: []types.ToolSpec{
			{
				Name:        "tool.fetch",
				Description: "http",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"url":     map[string]any{"type": "string"},
						"headers": headers,
					},
					"required": []string{"url"},
				},
			},
		},
	}
	body, _ := p.buildRequestBody(req)
	tools := body["tools"].([]map[string]any)
	fn := tools[0]["function"].(map[string]any)
	if _, ok := fn["strict"]; ok {
		t.Fatalf("open-map tool must not set strict: %#v", fn["strict"])
	}
	params := fn["parameters"].(map[string]any)
	gotHeaders := params["properties"].(map[string]any)["headers"].(map[string]any)
	if _, ok := gotHeaders["additionalProperties"]; ok {
		t.Fatalf("headers schema was rewritten: %#v", gotHeaders)
	}
}

func TestOpenAIBuildRequestBody_StrictToolParams_SkipsSparseRequired(t *testing.T) {
	p := &OpenAIProvider{}
	props := map[string]any{}
	for _, name := range []string{
		"action", "index", "text", "url", "delta_y", "tab_id", "scope", "max_chars",
		"query", "wait_ms", "selector", "fields", "offset", "limit",
	} {
		props[name] = map[string]any{"type": "string"}
	}
	req := &types.ChatRequest{
		StrictToolParams: true,
		Tools: []types.ToolSpec{
			{
				Name:        "tool.browser_live",
				Description: "browser",
				Parameters: map[string]any{
					"type":       "object",
					"properties": props,
					"required":   []string{"action"},
				},
			},
		},
	}
	body, _ := p.buildRequestBody(req)
	fn := body["tools"].([]map[string]any)[0]["function"].(map[string]any)
	if _, ok := fn["strict"]; ok {
		t.Fatalf("sparse-required tool must not set strict: %#v", fn["strict"])
	}
}

func TestJsonSchemaHasOpenMap(t *testing.T) {
	if !jsonSchemaHasOpenMap(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"fields": map[string]any{
				"type":                 "object",
				"additionalProperties": map[string]any{"type": "string"},
			},
		},
	}) {
		t.Fatal("expected open map via additionalProperties schema")
	}
	if jsonSchemaHasOpenMap(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name": map[string]any{"type": "string"},
		},
		"required":             []string{"name"},
		"additionalProperties": false,
	}) {
		t.Fatal("closed object must not be an open map")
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

func TestOpenAIBuildRequestBody_GPT6ToolsUseEffortNone(t *testing.T) {
	p := &OpenAIProvider{}
	req := &types.ChatRequest{
		Model:       "gpt-6-luna",
		Temperature: 0.25,
		MaxTokens:   1024,
		Tools: []types.ToolSpec{
			{Name: "tool.fetch", Description: "fetch", Parameters: map[string]any{"type": "object"}},
		},
	}
	body, _ := p.buildRequestBody(req)
	if got := body["reasoning_effort"]; got != "none" {
		t.Fatalf("reasoning_effort: got %#v want none", got)
	}
	if got := body["temperature"]; got != 0.25 {
		t.Fatalf("temperature should be kept at effort none: got %#v", got)
	}
	if _, ok := body["max_tokens"]; ok {
		t.Fatalf("gpt-6 model should not set max_tokens: %#v", body["max_tokens"])
	}
	if got := body["max_completion_tokens"]; got != 1024 {
		t.Fatalf("max_completion_tokens: got %#v want 1024", got)
	}

	astra := &types.ChatRequest{
		Model:       "gpt-6-astra",
		Temperature: 0.25,
		Tools: []types.ToolSpec{
			{Name: "tool.fetch", Description: "fetch", Parameters: map[string]any{"type": "object"}},
		},
	}
	astraBody, _ := p.buildRequestBody(astra)
	if _, ok := astraBody["reasoning_effort"]; ok {
		t.Fatalf("gpt-6-astra does not support reasoning_effort none: %#v", astraBody["reasoning_effort"])
	}
	if _, ok := astraBody["temperature"]; ok {
		t.Fatalf("gpt-6-astra should omit temperature: %#v", astraBody["temperature"])
	}

	noTools := &types.ChatRequest{
		Model:       "gpt-6-luna",
		Temperature: 0.25,
	}
	noToolsBody, _ := p.buildRequestBody(noTools)
	if _, ok := noToolsBody["reasoning_effort"]; ok {
		t.Fatalf("effort none is only for tool calls: %#v", noToolsBody["reasoning_effort"])
	}
	if _, ok := noToolsBody["temperature"]; ok {
		t.Fatalf("gpt-6 without tools should omit temperature: %#v", noToolsBody["temperature"])
	}
}

func TestOpenAIBuildRequestBody_OmitsTemperatureForGPT5(t *testing.T) {
	p := &OpenAIProvider{model: "gpt-4o"}
	req := &types.ChatRequest{
		Model:       "gpt-5.6-terra",
		Temperature: 0.1,
	}
	body, _ := p.buildRequestBody(req)
	if _, ok := body["temperature"]; ok {
		t.Fatalf("gpt-5 model should omit temperature: %#v", body["temperature"])
	}

	req4 := &types.ChatRequest{
		Model:       "gpt-4o",
		Temperature: 0.2,
	}
	body4, _ := p.buildRequestBody(req4)
	if got := body4["temperature"]; got != 0.2 {
		t.Fatalf("gpt-4o should keep temperature: got %#v want 0.2", got)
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

func TestOpenAIParseResponse_FinishReasonLength(t *testing.T) {
	p := &OpenAIProvider{}
	data := []byte(`{
  "choices": [{
    "message": {"content": "partial"},
    "finish_reason": "length"
  }],
  "usage": {"prompt_tokens": 1, "completion_tokens": 2}
}`)
	resp, err := p.parseResponse(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.FinishReason != "length" {
		t.Fatalf("FinishReason = %q, want length", resp.FinishReason)
	}
}

// TestOpenAIParseResponse_RawModelTurnPreserved verifies that parseResponse sets
// RawModelTurn to the raw choices[0].message map so provider extension fields
// (e.g. Gemini thought signatures via extra_content) are retained for replay.
func TestOpenAIParseResponse_RawModelTurnPreserved(t *testing.T) {
	p := &OpenAIProvider{}
	data := []byte(`{
  "choices": [{
    "message": {
      "role": "assistant",
      "content": null,
      "tool_calls": [{
        "id": "fc-1",
        "type": "function",
        "function": {"name": "syscall_task_get", "arguments": "{}"},
        "extra_content": {"google": {"thought_signature": "SIG_ABC"}}
      }]
    }
  }],
  "usage": {"prompt_tokens": 10, "completion_tokens": 5}
}`)
	resp, err := p.parseResponse(data, map[string]string{"syscall_task_get": "syscall.task.get"})
	if err != nil {
		t.Fatal(err)
	}
	rawMsg, ok := resp.RawModelTurn.(map[string]any)
	if !ok || rawMsg == nil {
		t.Fatalf("RawModelTurn not set: %#v", resp.RawModelTurn)
	}
	// Verify the thought_signature survives in the raw message
	toolCalls, ok := rawMsg["tool_calls"].([]any)
	if !ok || len(toolCalls) == 0 {
		t.Fatalf("raw message tool_calls missing: %#v", rawMsg)
	}
	tc0, ok := toolCalls[0].(map[string]any)
	if !ok {
		t.Fatalf("raw tool_call[0] not a map: %#v", toolCalls[0])
	}
	extra, ok := tc0["extra_content"].(map[string]any)
	if !ok {
		t.Fatalf("extra_content missing in raw tool_call: %#v", tc0)
	}
	google, ok := extra["google"].(map[string]any)
	if !ok {
		t.Fatalf("extra_content.google missing: %#v", extra)
	}
	if got := google["thought_signature"]; got != "SIG_ABC" {
		t.Errorf("thought_signature: got %q want SIG_ABC", got)
	}
}

// TestOpenAIEncodeChatMessages_RawModelTurnReplayedVerbatim verifies that when an
// assistant message has RawModelTurn set, it is replayed as-is (preserving all
// provider extension fields) rather than being rebuilt from ToolCalls.
func TestOpenAIEncodeChatMessages_RawModelTurnReplayedVerbatim(t *testing.T) {
	rawMsg := map[string]any{
		"role":    "assistant",
		"content": nil,
		"tool_calls": []any{
			map[string]any{
				"id":   "fc-1",
				"type": "function",
				"function": map[string]any{
					"name":      "syscall_task_get",
					"arguments": `{"id":"t1"}`,
				},
				"extra_content": map[string]any{
					"google": map[string]any{"thought_signature": "SIG_XYZ"},
				},
			},
		},
	}
	messages := []types.Message{
		{Role: "user", Content: "go"},
		{
			Role:         "assistant",
			ToolCalls:    []types.ToolCall{{ID: "fc-1", Name: "syscall.task.get", Params: map[string]any{"id": "t1"}}},
			RawModelTurn: rawMsg,
		},
	}
	encoded := openaiEncodeChatMessages(messages)
	if len(encoded) != 2 {
		t.Fatalf("encoded len: %d", len(encoded))
	}
	assistant := encoded[1]
	// Must be the raw map verbatim, not a rebuilt one
	tcs, ok := assistant["tool_calls"].([]any)
	if !ok || len(tcs) == 0 {
		t.Fatalf("tool_calls missing or wrong type: %#v", assistant["tool_calls"])
	}
	tc0, ok := tcs[0].(map[string]any)
	if !ok {
		t.Fatalf("tool_calls[0] not map: %#v", tcs[0])
	}
	extra, ok := tc0["extra_content"].(map[string]any)
	if !ok {
		t.Fatalf("extra_content not preserved in replay: %#v", tc0)
	}
	google, ok := extra["google"].(map[string]any)
	if !ok || google["thought_signature"] != "SIG_XYZ" {
		t.Errorf("thought_signature not preserved: %#v", extra)
	}
}
