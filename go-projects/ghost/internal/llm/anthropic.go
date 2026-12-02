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
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const defaultAnthropicMessagesURL = "https://api.anthropic.com/v1/messages"

// AnthropicMessagesURL returns the Messages API endpoint URL.
// Precedence: ANTHROPIC_BASE_URL (API origin or prefix), else the llm-router origin
// with /v1 appended when configured, else the public Anthropic default. Builds /v1/messages
// under the base, or /messages if the base already ends with /v1. If the value already ends
// with /messages, it is returned as-is (full URL override).
func AnthropicMessagesURL() string {
	base := strings.TrimSpace(os.Getenv("ANTHROPIC_BASE_URL"))
	if base == "" {
		if router := RouterBaseURL(); router != "" {
			base = router + "/v1"
		} else {
			return defaultAnthropicMessagesURL
		}
	}
	b := strings.TrimRight(base, "/")
	if strings.HasSuffix(b, "/messages") {
		return b
	}
	if strings.HasSuffix(b, "/v1") {
		return b + "/messages"
	}
	return b + "/v1/messages"
}

// anthropicAPIKey returns the Anthropic credential: ANTHROPIC_API_KEY when set, else the
// shared llm-router key as a fallback. The router accepts this same key via x-api-key.
func anthropicAPIKey() string {
	if k := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")); k != "" {
		return k
	}
	return RouterAPIKey()
}

type AnthropicProvider struct {
	model  string
	client *http.Client
}

func NewAnthropicProvider(model string) *AnthropicProvider {
	return &AnthropicProvider{
		model:  model,
		client: &http.Client{Timeout: 120 * time.Second},
	}
}

func (p *AnthropicProvider) Name() string { return "anthropic" }

func (p *AnthropicProvider) effectiveModel(req *types.ChatRequest) string {
	if req.Model != "" {
		return req.Model
	}
	return p.model
}

func (p *AnthropicProvider) Chat(ctx context.Context, req *types.ChatRequest) (*types.ChatResponse, error) {
	if ChatRequestContainsAudio(req) {
		return nil, ErrAudioUnsupported("anthropic", p.effectiveModel(req))
	}
	body := p.buildRequestBody(req)
	jsonBody, err := json.Marshal(body)
	if err != nil {
		return nil, &LLMError{Provider: "anthropic", Model: p.effectiveModel(req), Kind: ErrKindBadRequest, Message: "marshal request failed", Cause: err}
	}

	model := p.effectiveModel(req)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, AnthropicMessagesURL(), bytes.NewReader(jsonBody))
	if err != nil {
		return nil, &LLMError{Provider: "anthropic", Model: model, Kind: ErrKindUnknown, Message: "create request failed", Cause: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", anthropicAPIKey())
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	applyRouteAffinityHeader(ctx, httpReq.Header)

	start := time.Now()
	resp, err := p.client.Do(httpReq)
	elapsed := time.Since(start)
	if err != nil {
		llmErr := newTransportError("anthropic", model, fmt.Sprintf("request failed after %s", elapsed.Round(time.Millisecond)), err)
		slog.Error("llm request failed",
			"provider", "anthropic",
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
		return nil, &LLMError{Provider: "anthropic", Model: model, Kind: ErrKindNetwork, Message: "read response body failed", Cause: err}
	}

	if resp.StatusCode != http.StatusOK {
		llmErr := newStatusError("anthropic", model, resp.StatusCode, string(respBody))
		slog.Error("llm request failed",
			"provider", "anthropic",
			"model", model,
			"error_kind", string(llmErr.Kind),
			"status_code", resp.StatusCode,
			"elapsed", elapsed,
			"request_bytes", len(jsonBody),
			"response_body", diagnosticBody(ctx, truncateBody(respBody)),
		)
		return nil, llmErr
	}

	return p.parseResponse(respBody)
}

func (p *AnthropicProvider) StreamChat(ctx context.Context, req *types.ChatRequest) (<-chan types.ChatChunk, error) {
	if ChatRequestContainsAudio(req) {
		return nil, ErrAudioUnsupported("anthropic", p.effectiveModel(req))
	}
	body := p.buildRequestBody(req)
	body["stream"] = true
	jsonBody, err := json.Marshal(body)
	if err != nil {
		return nil, &LLMError{Provider: "anthropic", Model: p.effectiveModel(req), Kind: ErrKindBadRequest, Message: "marshal request failed", Cause: err}
	}

	model := p.effectiveModel(req)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, AnthropicMessagesURL(), bytes.NewReader(jsonBody))
	if err != nil {
		return nil, &LLMError{Provider: "anthropic", Model: model, Kind: ErrKindUnknown, Message: "create request failed", Cause: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", anthropicAPIKey())
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	applyRouteAffinityHeader(ctx, httpReq.Header)

	start := time.Now()
	resp, err := p.client.Do(httpReq)
	elapsed := time.Since(start)
	if err != nil {
		llmErr := newTransportError("anthropic", model, fmt.Sprintf("stream request failed after %s", elapsed.Round(time.Millisecond)), err)
		slog.Error("llm request failed",
			"provider", "anthropic",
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
		llmErr := newStatusError("anthropic", model, resp.StatusCode, string(respBody))
		slog.Error("llm request failed",
			"provider", "anthropic",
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

func (p *AnthropicProvider) buildRequestBody(req *types.ChatRequest) map[string]any {
	messages := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		if len(m.Images) > 0 {
			blocks := make([]map[string]any, 0, len(m.Images)+1)
			for _, img := range m.Images {
				blocks = append(blocks, map[string]any{
					"type": "image",
					"source": map[string]any{
						"type":       "base64",
						"media_type": img.MimeType,
						"data":       img.Data,
					},
				})
			}
			blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			messages = append(messages, map[string]any{"role": m.Role, "content": blocks})
		} else {
			messages = append(messages, map[string]any{"role": m.Role, "content": m.Content})
		}
	}

	model := p.model
	if req.Model != "" {
		model = req.Model
	}
	body := map[string]any{
		"model":    model,
		"messages": messages,
	}
	maxTok := req.MaxTokens
	if maxTok == 0 {
		maxTok = 4096
	}
	body["max_tokens"] = maxTok

	if req.Temperature > 0 {
		body["temperature"] = req.Temperature
	}

	if len(req.Tools) > 0 {
		tools := make([]map[string]any, len(req.Tools))
		for i, t := range req.Tools {
			tool := map[string]any{
				"name":         t.Name,
				"description":  t.Description,
				"input_schema": t.Parameters,
			}
			if req.StrictToolParams {
				tool["strict"] = true
			}
			tools[i] = tool
		}
		body["tools"] = tools
	}

	if req.ResponseFormat != nil && req.ResponseFormat.JSONSchema != nil {
		body["output_config"] = map[string]any{
			"format": map[string]any{
				"type":   "json_schema",
				"schema": req.ResponseFormat.JSONSchema,
			},
		}
	}

	return body
}

func (p *AnthropicProvider) parseResponse(data []byte) (*types.ChatResponse, error) {
	var raw struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text,omitempty"`
			ID    string          `json:"id,omitempty"`
			Name  string          `json:"name,omitempty"`
			Input json.RawMessage `json:"input,omitempty"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("anthropic: parse response: %w", err)
	}

	resp := &types.ChatResponse{FinishReason: raw.StopReason}
	for _, block := range raw.Content {
		switch block.Type {
		case "text":
			resp.Content += block.Text
		case "tool_use":
			var params map[string]any
			if len(block.Input) > 0 {
				_ = json.Unmarshal(block.Input, &params)
			}
			resp.ToolCalls = append(resp.ToolCalls, types.ToolCall{
				ID:     block.ID,
				Name:   block.Name,
				Params: params,
			})
		}
	}

	if raw.Usage.InputTokens > 0 || raw.Usage.OutputTokens > 0 {
		resp.Usage = &types.TokenUsage{
			InputTokens:  raw.Usage.InputTokens,
			OutputTokens: raw.Usage.OutputTokens,
		}
	}

	return resp, nil
}

func (p *AnthropicProvider) streamResponse(body io.ReadCloser, ch chan<- types.ChatChunk) {
	defer func() { _ = body.Close() }()
	defer close(ch)

	decoder := json.NewDecoder(body)
	for decoder.More() {
		var event struct {
			Type  string `json:"type"`
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		}
		if err := decoder.Decode(&event); err != nil {
			if err != io.EOF {
				ch <- types.ChatChunk{Err: err, Done: true}
			}
			return
		}
		if event.Type == "content_block_delta" && event.Delta.Text != "" {
			ch <- types.ChatChunk{Content: event.Delta.Text}
		}
		if event.Type == "message_stop" {
			ch <- types.ChatChunk{Done: true}
			return
		}
	}
	ch <- types.ChatChunk{Done: true}
}
