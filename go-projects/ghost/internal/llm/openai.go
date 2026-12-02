package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const defaultOpenAIChatCompletionsURL = "https://api.openai.com/v1/chat/completions"

// OpenAIChatCompletionsURL returns the Chat Completions endpoint URL.
// Precedence: OPENAI_BASE_URL (OpenAI-compatible API root, usually ending in /v1), else the
// llm-router origin with /v1 appended when configured, else the public OpenAI default.
// If the resolved base already ends with /chat/completions, it is returned as-is; otherwise
// /chat/completions is appended.
func OpenAIChatCompletionsURL() string {
	base := strings.TrimSpace(os.Getenv("OPENAI_BASE_URL"))
	if base == "" {
		if router := RouterBaseURL(); router != "" {
			base = router + "/v1"
		} else {
			return defaultOpenAIChatCompletionsURL
		}
	}
	b := strings.TrimRight(base, "/")
	if strings.HasSuffix(b, "/chat/completions") {
		return b
	}
	return b + "/chat/completions"
}

// openAIAPIKey returns the OpenAI credential: OPENAI_API_KEY when set, else the shared
// llm-router key as a fallback.
func openAIAPIKey() string {
	if k := strings.TrimSpace(os.Getenv("OPENAI_API_KEY")); k != "" {
		return k
	}
	return RouterAPIKey()
}

type OpenAIProvider struct {
	model  string
	client *http.Client
}

func NewOpenAIProvider(model string) *OpenAIProvider {
	return &OpenAIProvider{
		model:  model,
		client: &http.Client{Timeout: 120 * time.Second},
	}
}

func (p *OpenAIProvider) Name() string { return "openai" }

func (p *OpenAIProvider) effectiveModel(req *types.ChatRequest) string {
	if req.Model != "" {
		return req.Model
	}
	return p.model
}

func (p *OpenAIProvider) Chat(ctx context.Context, req *types.ChatRequest) (*types.ChatResponse, error) {
	if ChatRequestContainsAudio(req) {
		return nil, ErrAudioUnsupported("openai", p.effectiveModel(req))
	}
	body, wireToCanonical := p.buildRequestBody(req)
	jsonBody, err := json.Marshal(body)
	if err != nil {
		return nil, &LLMError{Provider: "openai", Model: p.effectiveModel(req), Kind: ErrKindBadRequest, Message: "marshal request failed", Cause: err}
	}

	model := p.effectiveModel(req)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, OpenAIChatCompletionsURL(), bytes.NewReader(jsonBody))
	if err != nil {
		return nil, &LLMError{Provider: "openai", Model: model, Kind: ErrKindUnknown, Message: "create request failed", Cause: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+openAIAPIKey())
	applyRouteAffinityHeader(ctx, httpReq.Header)

	start := time.Now()
	resp, err := p.client.Do(httpReq)
	elapsed := time.Since(start)
	if err != nil {
		llmErr := newTransportError("openai", model, fmt.Sprintf("request failed after %s", elapsed.Round(time.Millisecond)), err)
		slog.Error("llm request failed",
			"provider", "openai",
			"model", model,
			"error_kind", string(llmErr.Kind),
			"elapsed", elapsed,
			"request_bytes", len(jsonBody),
			"error", DiagnosticError(ctx, err),
		)
		return nil, llmErr
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, &LLMError{Provider: "openai", Model: model, Kind: ErrKindNetwork, Message: "read response body failed", Cause: err}
	}

	if resp.StatusCode != http.StatusOK {
		llmErr := newStatusError("openai", model, resp.StatusCode, string(respBody))
		slog.Error("llm request failed",
			"provider", "openai",
			"model", model,
			"error_kind", string(llmErr.Kind),
			"status_code", resp.StatusCode,
			"elapsed", elapsed,
			"request_bytes", len(jsonBody),
			"response_body", diagnosticBody(ctx, truncateBody(respBody)),
		)
		return nil, llmErr
	}

	return p.parseResponse(respBody, wireToCanonical)
}

func (p *OpenAIProvider) StreamChat(ctx context.Context, req *types.ChatRequest) (<-chan types.ChatChunk, error) {
	if ChatRequestContainsAudio(req) {
		return nil, ErrAudioUnsupported("openai", p.effectiveModel(req))
	}
	body, _ := p.buildRequestBody(req)
	body["stream"] = true
	jsonBody, err := json.Marshal(body)
	if err != nil {
		return nil, &LLMError{Provider: "openai", Model: p.effectiveModel(req), Kind: ErrKindBadRequest, Message: "marshal request failed", Cause: err}
	}

	model := p.effectiveModel(req)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, OpenAIChatCompletionsURL(), bytes.NewReader(jsonBody))
	if err != nil {
		return nil, &LLMError{Provider: "openai", Model: model, Kind: ErrKindUnknown, Message: "create request failed", Cause: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+openAIAPIKey())
	applyRouteAffinityHeader(ctx, httpReq.Header)

	start := time.Now()
	resp, err := p.client.Do(httpReq)
	elapsed := time.Since(start)
	if err != nil {
		llmErr := newTransportError("openai", model, fmt.Sprintf("stream request failed after %s", elapsed.Round(time.Millisecond)), err)
		slog.Error("llm request failed",
			"provider", "openai",
			"model", model,
			"error_kind", string(llmErr.Kind),
			"elapsed", elapsed,
			"request_bytes", len(jsonBody),
			"error", DiagnosticError(ctx, err),
		)
		return nil, llmErr
	}

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		llmErr := newStatusError("openai", model, resp.StatusCode, string(respBody))
		slog.Error("llm request failed",
			"provider", "openai",
			"model", model,
			"error_kind", string(llmErr.Kind),
			"status_code", resp.StatusCode,
			"elapsed", elapsed,
			"request_bytes", len(jsonBody),
			"response_body", diagnosticBody(ctx, truncateBody(respBody)),
		)
		return nil, llmErr
	}

	ch := make(chan types.ChatChunk, 64)
	go p.streamResponse(resp.Body, ch)
	return ch, nil
}

// openaiWireToolName maps internal tool names to OpenAI function.name values, which must
// match ^[a-zA-Z0-9_-]+$ (dots and other punctuation are rejected).
func openaiWireToolName(canonical string) string {
	return strings.ReplaceAll(canonical, ".", "_")
}

// openaiReasoningFamily reports whether the model is a gpt-5 / gpt-6 / o-series
// style model with Chat Completions quirks (max_completion_tokens, and
// temperature omitted unless reasoning effort is none).
func openaiReasoningFamily(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(m, "gpt-5"), strings.HasPrefix(m, "gpt-6"):
		return true
	case strings.HasPrefix(m, "o1"), strings.HasPrefix(m, "o3"), strings.HasPrefix(m, "o4"):
		return true
	default:
		return false
	}
}

// openaiChatToolsNeedEffortNone reports GPT-6 models whose Chat Completions
// function calling only works with reasoning_effort set to none. GPT-6 Astra
// does not support none; its tool calling requires the Responses API.
func openaiChatToolsNeedEffortNone(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if !strings.HasPrefix(m, "gpt-6") {
		return false
	}
	return !strings.HasPrefix(m, "gpt-6-astra")
}

// openaiUsesMaxCompletionTokens reports whether the Chat Completions API expects
// max_completion_tokens instead of max_tokens (e.g. gpt-5.*, gpt-6.*, o1, o3).
func openaiUsesMaxCompletionTokens(model string) bool {
	return openaiReasoningFamily(model)
}

// openaiFixedTemperature reports whether the model rejects non-default temperature
// (only temperature=1 / omit is allowed) at the default reasoning effort.
// Applies to gpt-5.*, gpt-6.*, and o-series. GPT-6 Sol and Luna with tools set
// reasoning_effort to none, which allows temperature again.
func openaiFixedTemperature(model string) bool {
	return openaiReasoningFamily(model)
}

// ensureStrictJSONSchemaObjects returns a deep copy of schema with every JSON-Schema
// object node (type: object) setting additionalProperties: false. OpenAI requires this
// when function.strict is true (see StrictToolParams).
func ensureStrictJSONSchemaObjects(schema any) any {
	switch v := schema.(type) {
	case map[string]any:
		out := make(map[string]any, len(v)+1)
		for k, val := range v {
			out[k] = ensureStrictJSONSchemaObjects(val)
		}
		if jsonSchemaIsObject(out) {
			out["additionalProperties"] = false
			if props, ok := out["properties"].(map[string]any); ok && len(props) > 0 {
				keys := make([]string, 0, len(props))
				for k, sub := range props {
					if jsonSchemaStrictRequiredPropertyEligible(sub) {
						keys = append(keys, k)
					}
				}
				sort.Strings(keys)
				if len(keys) > 0 {
					out["required"] = keys
				}
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = ensureStrictJSONSchemaObjects(x)
		}
		return out
	default:
		return schema
	}
}

// jsonSchemaStrictRequiredPropertyEligible reports whether a property may appear in the
// parent object's "required" array for OpenAI strict function parameters. OpenAI rejects
// schemas when "required" lists a key whose schema is type "object" but has no non-empty
// "properties" map (e.g. fetch.headers as a free-form map).
func jsonSchemaStrictRequiredPropertyEligible(sub any) bool {
	m, ok := sub.(map[string]any)
	if !ok {
		return true
	}
	if !jsonSchemaIsObject(m) {
		return true
	}
	props, ok := m["properties"].(map[string]any)
	if !ok || len(props) == 0 {
		return false
	}
	return true
}

func jsonSchemaIsObject(m map[string]any) bool {
	t, ok := m["type"]
	if !ok {
		return false
	}
	switch x := t.(type) {
	case string:
		return x == "object"
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok && s == "object" {
				return true
			}
		}
	case []string:
		for _, s := range x {
			if s == "object" {
				return true
			}
		}
	}
	return false
}

// jsonSchemaHasOpenMap reports whether any object node declares a non-boolean
// additionalProperties (an intentional free-form map: collect.fields,
// fetch.headers) or is a type:object with no properties (the same shape).
// Strict mode cannot express such a node — forcing additionalProperties:false
// on an object with no "properties" yields an object that permits zero keys,
// so the model can only omit the parameter entirely.
func jsonSchemaHasOpenMap(schema any) bool {
	switch v := schema.(type) {
	case map[string]any:
		if jsonSchemaIsObject(v) && jsonSchemaObjectIsOpenMap(v) {
			return true
		}
		for _, val := range v {
			if jsonSchemaHasOpenMap(val) {
				return true
			}
		}
	case []any:
		for _, x := range v {
			if jsonSchemaHasOpenMap(x) {
				return true
			}
		}
	}
	return false
}

func jsonSchemaObjectIsOpenMap(m map[string]any) bool {
	if ap, ok := m["additionalProperties"]; ok {
		switch typed := ap.(type) {
		case bool:
			if typed {
				return true
			}
		default:
			if typed != nil {
				return true
			}
		}
	}
	props, hasProps := m["properties"].(map[string]any)
	if hasProps && len(props) > 0 {
		return false
	}
	// type:object with no properties (e.g. fetch.headers) is a free-form map.
	return true
}

// jsonSchemaHasSparseRequired reports tools whose Parameters list many
// optional properties but few required ones. OpenAI strict then force-lists
// every property in "required", which makes models fill dummy zeros for
// unused harvest knobs (browser_live).
func jsonSchemaHasSparseRequired(schema any) bool {
	m, ok := schema.(map[string]any)
	if !ok || !jsonSchemaIsObject(m) {
		return false
	}
	props, _ := m["properties"].(map[string]any)
	if len(props) < 8 {
		return false
	}
	return jsonSchemaRequiredCount(m)*2 < len(props)
}

func jsonSchemaRequiredCount(m map[string]any) int {
	switch req := m["required"].(type) {
	case []string:
		return len(req)
	case []any:
		return len(req)
	default:
		return 0
	}
}

func jsonSchemaUnsuitableForStrict(schema any) bool {
	return jsonSchemaHasOpenMap(schema) || jsonSchemaHasSparseRequired(schema)
}

// openaiEncodeChatMessages converts internal messages to OpenAI Chat Completions format.
// Assistant turns with tool calls must include tool_calls; each tool result must use
// tool_call_id (stricter models such as gpt-5 reject tool-only {role,content}).
func openaiEncodeChatMessages(messages []types.Message) []map[string]any {
	out := make([]map[string]any, 0, len(messages))
	for _, m := range messages {
		switch m.Role {
		case "assistant":
			// If the raw API message was preserved (e.g. contains extra_content.google.thought_signature
			// from Gemini-via-OpenAI-compat endpoints), replay it verbatim so provider-specific
			// extension fields are not lost between turns.
			if rawMsg, ok := m.RawModelTurn.(map[string]any); ok {
				out = append(out, rawMsg)
			} else if len(m.ToolCalls) > 0 {
				toolCalls := make([]map[string]any, len(m.ToolCalls))
				for i, tc := range m.ToolCalls {
					wire := openaiWireToolName(tc.Name)
					argBytes, err := json.Marshal(tc.Params)
					if err != nil || len(argBytes) == 0 || string(argBytes) == "null" {
						argBytes = []byte("{}")
					}
					toolCalls[i] = map[string]any{
						"id":   tc.ID,
						"type": "function",
						"function": map[string]any{
							"name":      wire,
							"arguments": string(argBytes),
						},
					}
				}
				msg := map[string]any{
					"role":       "assistant",
					"tool_calls": toolCalls,
				}
				if m.Content != "" {
					msg["content"] = m.Content
				} else {
					msg["content"] = nil
				}
				out = append(out, msg)
			} else {
				out = append(out, map[string]any{"role": "assistant", "content": m.Content})
			}
		case "tool":
			out = append(out, map[string]any{
				"role":         "tool",
				"tool_call_id": m.CallID,
				"content":      m.Content,
			})
		default:
			if len(m.Images) > 0 {
				parts := []map[string]any{{"type": "text", "text": m.Content}}
				for _, img := range m.Images {
					parts = append(parts, map[string]any{
						"type": "image_url",
						"image_url": map[string]any{
							"url": "data:" + img.MimeType + ";base64," + img.Data,
						},
					})
				}
				out = append(out, map[string]any{"role": m.Role, "content": parts})
			} else {
				out = append(out, map[string]any{"role": m.Role, "content": m.Content})
			}
		}
	}
	return out
}

func (p *OpenAIProvider) buildRequestBody(req *types.ChatRequest) (map[string]any, map[string]string) {
	wireToCanonical := make(map[string]string)

	messages := openaiEncodeChatMessages(req.Messages)

	model := p.model
	if req.Model != "" {
		model = req.Model
	}
	body := map[string]any{
		"model":    model,
		"messages": messages,
	}
	// GPT-6 Sol and Luna accept function tools on Chat Completions only when
	// reasoning_effort is none. That effort also allows a non-default temperature.
	effortNone := len(req.Tools) > 0 && openaiChatToolsNeedEffortNone(model)
	if effortNone {
		body["reasoning_effort"] = "none"
	}
	if req.MaxTokens > 0 {
		if openaiUsesMaxCompletionTokens(model) {
			body["max_completion_tokens"] = req.MaxTokens
		} else {
			body["max_tokens"] = req.MaxTokens
		}
	}
	// gpt-5 / gpt-6 / o-series only allow the default temperature (1) unless
	// reasoning effort is none. Sending 0.1/0.2 from agent.md otherwise yields
	// HTTP 400 unsupported_value. Omit so the API default applies.
	if req.Temperature > 0 && (!openaiFixedTemperature(model) || effortNone) {
		body["temperature"] = req.Temperature
	}

	if len(req.Tools) > 0 {
		tools := make([]map[string]any, len(req.Tools))
		for i, t := range req.Tools {
			wireName := openaiWireToolName(t.Name)
			if wireName != t.Name {
				wireToCanonical[wireName] = t.Name
			}
			params := t.Parameters
			strictOK := req.StrictToolParams && !jsonSchemaUnsuitableForStrict(params)
			if strictOK && params != nil {
				if normalized, ok := ensureStrictJSONSchemaObjects(params).(map[string]any); ok {
					params = normalized
				}
			}
			fn := map[string]any{
				"name":        wireName,
				"description": t.Description,
				"parameters":  params,
			}
			if strictOK {
				fn["strict"] = true
			}
			tools[i] = map[string]any{
				"type":     "function",
				"function": fn,
			}
		}
		body["tools"] = tools
	}

	if req.ResponseFormat != nil && req.ResponseFormat.JSONSchema != nil {
		body["response_format"] = map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "response",
				"strict": true,
				"schema": req.ResponseFormat.JSONSchema,
			},
		}
	}

	return body, wireToCanonical
}

func (p *OpenAIProvider) parseResponse(data []byte, wireToCanonical map[string]string) (*types.ChatResponse, error) {
	var raw struct {
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("openai: parse response: %w", err)
	}

	if len(raw.Choices) == 0 {
		return nil, fmt.Errorf("openai: no choices in response")
	}

	choice := raw.Choices[0]
	resp := &types.ChatResponse{Content: choice.Message.Content, FinishReason: choice.FinishReason}

	for _, tc := range choice.Message.ToolCalls {
		var params map[string]any
		if tc.Function.Arguments != "" {
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &params)
		}
		name := tc.Function.Name
		if canon, ok := wireToCanonical[name]; ok {
			name = canon
		}
		resp.ToolCalls = append(resp.ToolCalls, types.ToolCall{
			ID:     tc.ID,
			Name:   name,
			Params: params,
		})
	}

	if raw.Usage.PromptTokens > 0 || raw.Usage.CompletionTokens > 0 {
		resp.Usage = &types.TokenUsage{
			InputTokens:  raw.Usage.PromptTokens,
			OutputTokens: raw.Usage.CompletionTokens,
		}
	}

	// Preserve the raw assistant message for verbatim replay in subsequent turns.
	// This retains any provider-specific extension fields (e.g. Gemini thought signatures
	// carried in extra_content.google.thought_signature on OpenAI-compat endpoints).
	var rawFull map[string]any
	if json.Unmarshal(data, &rawFull) == nil {
		if choices, ok := rawFull["choices"].([]any); ok && len(choices) > 0 {
			if choice, ok := choices[0].(map[string]any); ok {
				if msg, ok := choice["message"].(map[string]any); ok {
					resp.RawModelTurn = msg
				}
			}
		}
	}

	return resp, nil
}

func (p *OpenAIProvider) streamResponse(body io.ReadCloser, ch chan<- types.ChatChunk) {
	defer func() { _ = body.Close() }()
	defer close(ch)

	decoder := json.NewDecoder(body)
	for decoder.More() {
		var event struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := decoder.Decode(&event); err != nil {
			if err != io.EOF {
				ch <- types.ChatChunk{Err: err, Done: true}
			}
			return
		}
		if len(event.Choices) > 0 {
			delta := event.Choices[0]
			if delta.Delta.Content != "" {
				ch <- types.ChatChunk{Content: delta.Delta.Content}
			}
			if delta.FinishReason != nil {
				ch <- types.ChatChunk{Done: true}
				return
			}
		}
	}
	ch <- types.ChatChunk{Done: true}
}
