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

const defaultGeminiModelsBaseURL = "https://generativelanguage.googleapis.com/v1beta/models"

// GeminiModelsBaseURL returns the REST prefix before /{model}:generateContent (Generative Language API).
// Precedence: GEMINI_API_BASE (full models path prefix), else GEMINI_BASE_URL with /v1beta/models appended
// (unless GEMINI_BASE_URL already ends with /v1beta/models — avoids doubling when users paste the full Google prefix),
// else the llm-router origin with /v1beta/models appended when configured, else the public Google default.
func GeminiModelsBaseURL() string {
	if api := strings.TrimSpace(os.Getenv("GEMINI_API_BASE")); api != "" {
		return strings.TrimRight(api, "/")
	}
	if base := strings.TrimSpace(os.Getenv("GEMINI_BASE_URL")); base != "" {
		b := strings.TrimRight(base, "/")
		if strings.HasSuffix(b, "/v1beta/models") {
			return b
		}
		return b + "/v1beta/models"
	}
	if router := RouterBaseURL(); router != "" {
		return router + "/v1beta/models"
	}
	return defaultGeminiModelsBaseURL
}

// geminiAPIKey returns the Gemini credential: GOOGLE_API_KEY when set, else the shared
// llm-router key as a fallback.
func geminiAPIKey() string {
	if k := strings.TrimSpace(os.Getenv("GOOGLE_API_KEY")); k != "" {
		return k
	}
	return RouterAPIKey()
}

// geminiUsesRouterAuth reports whether the Gemini credential is being supplied by the
// llm-router fallback (GOOGLE_API_KEY empty, router key present). In that case the key
// must be sent as an Authorization: Bearer header, since the router's inbound auth does not
// accept Google's native ?key= query parameter. Direct-Google calls keep using ?key=.
func geminiUsesRouterAuth() bool {
	return strings.TrimSpace(os.Getenv("GOOGLE_API_KEY")) == "" && RouterAPIKey() != ""
}

// GeminiAPIKey is the exported form of geminiAPIKey, for tools that call the Gemini
// REST API directly (tool.google_search, tool.web_search) and must share the same
// credential resolution as the chat provider.
func GeminiAPIKey() string { return geminiAPIKey() }

// GeminiUsesRouterAuth is the exported form of geminiUsesRouterAuth. When true the
// credential came from the llm-router fallback and must be sent as
// Authorization: Bearer rather than Google's ?key= query parameter.
func GeminiUsesRouterAuth() bool { return geminiUsesRouterAuth() }

type GeminiProvider struct {
	model  string
	client *http.Client
}

func NewGeminiProvider(model string) *GeminiProvider {
	return &GeminiProvider{
		model:  model,
		client: &http.Client{Timeout: 120 * time.Second},
	}
}

func (p *GeminiProvider) Name() string { return "gemini" }

func (p *GeminiProvider) effectiveModel(req *types.ChatRequest) string {
	if req.Model != "" {
		return req.Model
	}
	return p.model
}

func (p *GeminiProvider) Chat(ctx context.Context, req *types.ChatRequest) (*types.ChatResponse, error) {
	body := p.buildRequestBody(req)
	jsonBody, err := json.Marshal(body)
	if err != nil {
		return nil, &LLMError{Provider: "gemini", Model: p.effectiveModel(req), Kind: ErrKindBadRequest, Message: "marshal request failed", Cause: err}
	}

	model := p.effectiveModel(req)
	key := geminiAPIKey()
	useBearer := geminiUsesRouterAuth()
	reqURL := fmt.Sprintf("%s/%s:generateContent", GeminiModelsBaseURL(), model)
	if !useBearer {
		reqURL += "?key=" + key
	}

	slog.Debug("gemini: sending request", "model", model, "body_bytes", len(jsonBody))

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(jsonBody))
	if err != nil {
		return nil, &LLMError{Provider: "gemini", Model: model, Kind: ErrKindUnknown, Message: "create request failed", Cause: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if useBearer {
		httpReq.Header.Set("Authorization", "Bearer "+key)
	}
	applyRouteAffinityHeader(ctx, httpReq.Header)

	start := time.Now()
	resp, err := p.client.Do(httpReq)
	elapsed := time.Since(start)
	if err != nil {
		llmErr := newTransportError("gemini", model, fmt.Sprintf("request failed after %s", elapsed.Round(time.Millisecond)), err)
		slog.Error("llm request failed",
			"provider", "gemini",
			"model", model,
			"error_kind", string(llmErr.Kind),
			"elapsed", elapsed,
			"request_bytes", len(jsonBody),
			"url", redactURL(reqURL),
			"error", DiagnosticError(ctx, err),
		)
		return nil, llmErr
	}
	defer func() { _ = resp.Body.Close() }()

	slog.Debug("gemini: response received", "status", resp.StatusCode, "elapsed", elapsed)

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, &LLMError{Provider: "gemini", Model: model, Kind: ErrKindNetwork, Message: "read response body failed", Cause: err}
	}

	if resp.StatusCode != http.StatusOK {
		llmErr := newStatusError("gemini", model, resp.StatusCode, string(respBody))
		slog.Error("llm request failed",
			"provider", "gemini",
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

func (p *GeminiProvider) StreamChat(ctx context.Context, req *types.ChatRequest) (<-chan types.ChatChunk, error) {
	body := p.buildRequestBody(req)
	jsonBody, err := json.Marshal(body)
	if err != nil {
		return nil, &LLMError{Provider: "gemini", Model: p.effectiveModel(req), Kind: ErrKindBadRequest, Message: "marshal request failed", Cause: err}
	}

	model := p.effectiveModel(req)
	key := geminiAPIKey()
	useBearer := geminiUsesRouterAuth()
	reqURL := fmt.Sprintf("%s/%s:streamGenerateContent?alt=sse", GeminiModelsBaseURL(), model)
	if !useBearer {
		reqURL = fmt.Sprintf("%s/%s:streamGenerateContent?key=%s&alt=sse", GeminiModelsBaseURL(), model, key)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(jsonBody))
	if err != nil {
		return nil, &LLMError{Provider: "gemini", Model: model, Kind: ErrKindUnknown, Message: "create request failed", Cause: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if useBearer {
		httpReq.Header.Set("Authorization", "Bearer "+key)
	}
	applyRouteAffinityHeader(ctx, httpReq.Header)

	start := time.Now()
	resp, err := p.client.Do(httpReq)
	elapsed := time.Since(start)
	if err != nil {
		llmErr := newTransportError("gemini", model, fmt.Sprintf("stream request failed after %s", elapsed.Round(time.Millisecond)), err)
		slog.Error("llm request failed",
			"provider", "gemini",
			"model", model,
			"error_kind", string(llmErr.Kind),
			"elapsed", elapsed,
			"request_bytes", len(jsonBody),
			"url", redactURL(reqURL),
			"error", DiagnosticError(ctx, err),
		)
		return nil, llmErr
	}

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		llmErr := newStatusError("gemini", model, resp.StatusCode, string(respBody))
		slog.Error("llm request failed",
			"provider", "gemini",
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

func (p *GeminiProvider) buildRequestBody(req *types.ChatRequest) map[string]any {
	// Gemini uses a different message format:
	// - system instruction is separate from contents
	// - roles are "user" and "model" (not "assistant")
	// - messages are wrapped in parts[]{text: "..."}

	body := map[string]any{}

	var contents []map[string]any
	for i := 0; i < len(req.Messages); i++ {
		m := req.Messages[i]
		role := m.Role
		switch role {
		case "system":
			// System messages go into systemInstruction
			body["systemInstruction"] = map[string]any{
				"parts": []map[string]any{
					{"text": m.Content},
				},
			}
			continue
		case "assistant":
			role = "model"
			// If we have the raw model turn (with thought signatures), replay it verbatim
			if rawTurn, ok := m.RawModelTurn.(map[string]any); ok {
				contents = append(contents, rawTurn)
				continue
			}
			if len(m.ToolCalls) > 0 {
				parts := make([]map[string]any, 0, len(m.ToolCalls)+1)
				if m.Content != "" {
					parts = append(parts, map[string]any{"text": m.Content})
				}
				for _, tc := range m.ToolCalls {
					parts = append(parts, map[string]any{
						"functionCall": map[string]any{
							"name": tc.Name,
							"args": tc.Params,
						},
					})
				}
				contents = append(contents, map[string]any{
					"role":  "model",
					"parts": parts,
				})
				continue
			}
		case "tool":
			// Collect all consecutive tool results into a single role:"user" content entry.
			// Gemini requires parallel function responses to be grouped in one content block,
			// and sequential responses (one per step) also work as single-part blocks.
			// Using role:"user" matches the Gemini REST API spec (not "function").
			var frParts []map[string]any
			for i < len(req.Messages) && req.Messages[i].Role == "tool" {
				tm := req.Messages[i]
				toolName := tm.ToolName
				if toolName == "" {
					toolName = "unknown"
				}
				fr := map[string]any{
					"name":     toolName,
					"response": map[string]any{"result": tm.Content},
				}
				frParts = append(frParts, map[string]any{"functionResponse": fr})
				i++
			}
			i-- // compensate for the outer loop's i++
			contents = append(contents, map[string]any{
				"role":  "user",
				"parts": frParts,
			})
			continue
		}
		parts := []map[string]any{{"text": m.Content}}
		for _, img := range m.Images {
			parts = append(parts, map[string]any{
				"inlineData": map[string]any{
					"mimeType": img.MimeType,
					"data":     img.Data,
				},
			})
		}
		for _, aud := range m.Audio {
			parts = append(parts, map[string]any{
				"inlineData": map[string]any{
					"mimeType": aud.MimeType,
					"data":     aud.Data,
				},
			})
		}
		contents = append(contents, map[string]any{
			"role":  role,
			"parts": parts,
		})
	}
	body["contents"] = contents

	genConfig := map[string]any{}
	if req.MaxTokens > 0 {
		genConfig["maxOutputTokens"] = req.MaxTokens
	}
	if req.Temperature > 0 {
		genConfig["temperature"] = req.Temperature
	}
	if req.ResponseFormat != nil && req.ResponseFormat.JSONSchema != nil {
		genConfig["responseMimeType"] = "application/json"
		genConfig["responseSchema"] = geminiStripUnsupportedSchema(req.ResponseFormat.JSONSchema)
	}
	if req.GeminiThinkingBudget != nil {
		genConfig["thinkingConfig"] = map[string]any{
			"thinkingBudget": *req.GeminiThinkingBudget,
		}
	}
	if len(genConfig) > 0 {
		body["generationConfig"] = genConfig
	}

	if len(req.Tools) > 0 {
		funcDecls := make([]map[string]any, len(req.Tools))
		for i, t := range req.Tools {
			funcDecls[i] = map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"parameters":  t.Parameters,
			}
		}
		body["tools"] = []map[string]any{
			{"functionDeclarations": funcDecls},
		}
	}

	return body
}

func (p *GeminiProvider) parseResponse(data []byte) (*types.ChatResponse, error) {
	// Parse into typed struct for extracting content
	var raw geminiResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("gemini: parse response: %w (body: %s)", err, truncateBody(data))
	}

	if len(raw.Candidates) == 0 {
		return nil, fmt.Errorf("gemini: no candidates in response: %s", truncateBody(data))
	}

	resp := &types.ChatResponse{FinishReason: raw.Candidates[0].FinishReason}
	fcOrdinal := 0
	resp.Content = geminiVisibleTextFromParts(raw.Candidates[0].Content.Parts)
	for _, part := range raw.Candidates[0].Content.Parts {
		if part.FunctionCall != nil {
			fc := part.FunctionCall
			id := strings.TrimSpace(fc.ID)
			if id == "" {
				// Gemini 3 parallel calls often use the same function name; IDs must stay unique.
				id = fmt.Sprintf("call_%s_%d", fc.Name, fcOrdinal)
			}
			fcOrdinal++
			resp.ToolCalls = append(resp.ToolCalls, types.ToolCall{
				ID:     id,
				Name:   fc.Name,
				Params: fc.Args,
			})
		}
	}

	// Preserve the full raw content object (including thought_signature fields)
	// for verbatim replay in multi-turn conversations
	var rawFull map[string]any
	if json.Unmarshal(data, &rawFull) == nil {
		if candidates, ok := rawFull["candidates"].([]any); ok && len(candidates) > 0 {
			if candidate, ok := candidates[0].(map[string]any); ok {
				if content, ok := candidate["content"].(map[string]any); ok {
					resp.RawModelTurn = content
				}
			}
		}
	}

	if raw.UsageMetadata != nil {
		resp.Usage = &types.TokenUsage{
			InputTokens:  raw.UsageMetadata.PromptTokenCount,
			OutputTokens: raw.UsageMetadata.CandidatesTokenCount,
		}
	}

	return resp, nil
}

// geminiVisibleTextFromParts concatenates model text. Non-thought parts are preferred;
// if the model emitted only thought parts (seen with some Gemini 3 / preview models),
// those are used so callers do not get an empty string despite nonzero output token counts.
func geminiVisibleTextFromParts(parts []struct {
	Text         string        `json:"text,omitempty"`
	Thought      bool          `json:"thought,omitempty"`
	FunctionCall *geminiFnCall `json:"functionCall,omitempty"`
}) string {
	var visible, thought strings.Builder
	for _, part := range parts {
		if part.Text == "" {
			continue
		}
		if part.Thought {
			thought.WriteString(part.Text)
		} else {
			visible.WriteString(part.Text)
		}
	}
	if visible.Len() > 0 {
		return visible.String()
	}
	return thought.String()
}

type geminiResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text         string        `json:"text,omitempty"`
				Thought      bool          `json:"thought,omitempty"`
				FunctionCall *geminiFnCall `json:"functionCall,omitempty"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata *geminiUsageMetadata `json:"usageMetadata,omitempty"`
}

type geminiUsageMetadata struct {
	PromptTokenCount     int `json:"promptTokenCount"`
	CandidatesTokenCount int `json:"candidatesTokenCount"`
}

type geminiFnCall struct {
	ID   string         `json:"id,omitempty"`
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

func (p *GeminiProvider) streamResponse(body io.ReadCloser, ch chan<- types.ChatChunk) {
	defer func() { _ = body.Close() }()
	defer close(ch)

	decoder := json.NewDecoder(body)
	for decoder.More() {
		var raw geminiResponse
		if err := decoder.Decode(&raw); err != nil {
			if err != io.EOF {
				ch <- types.ChatChunk{Err: err, Done: true}
			}
			return
		}
		if len(raw.Candidates) > 0 {
			fcOrdinal := 0
			parts := raw.Candidates[0].Content.Parts
			hasVisibleText := false
			for _, part := range parts {
				if part.Text != "" && !part.Thought {
					hasVisibleText = true
					break
				}
			}
			for _, part := range parts {
				if part.Text != "" {
					if part.Thought {
						if !hasVisibleText {
							ch <- types.ChatChunk{Content: part.Text}
						}
					} else {
						ch <- types.ChatChunk{Content: part.Text}
					}
				}
				if part.FunctionCall != nil {
					fc := part.FunctionCall
					id := strings.TrimSpace(fc.ID)
					if id == "" {
						id = fmt.Sprintf("call_%s_%d", fc.Name, fcOrdinal)
					}
					fcOrdinal++
					ch <- types.ChatChunk{
						ToolCall: &types.ToolCall{
							ID:     id,
							Name:   fc.Name,
							Params: fc.Args,
						},
					}
				}
			}
		}
	}
	ch <- types.ChatChunk{Done: true}
}

func truncateBody(data []byte) string {
	if len(data) > 500 {
		return string(data[:500]) + "..."
	}
	return string(data)
}

// geminiStripUnsupportedSchema deep-copies a JSON schema map and removes keys
// that Gemini's response_schema does not support (e.g. additionalProperties).
func geminiStripUnsupportedSchema(schema map[string]any) map[string]any {
	unsupported := map[string]bool{
		"additionalProperties": true,
	}
	out := make(map[string]any, len(schema))
	for k, v := range schema {
		if unsupported[k] {
			continue
		}
		if nested, ok := v.(map[string]any); ok {
			out[k] = geminiStripUnsupportedSchema(nested)
		} else {
			out[k] = v
		}
	}
	return out
}
