package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const (
	// defaultSketchModel is a vision chat model (input_modalities: [text, image]
	// in the llm-router config). Overridable via GIS_SKETCH_MODEL.
	defaultSketchModel = "gpt-6-luna"
	// sketchTokenBudget bounds the generated HTML. Reasoning-family models spend
	// part of this on hidden reasoning before emitting output, so it is generous.
	sketchTokenBudget = 4096
	sketchRespMaxRead = 4 << 20 // 4 MB cap on the upstream response body
)

var sketchHTTPClient = &http.Client{Timeout: 120 * time.Second}

// sketchSystemPrompt instructs the vision model to transcribe a hand-drawn
// sketch into a self-contained HTML fragment. It must read the drawing/
// handwriting faithfully and never invent content the sketch does not contain.
const sketchSystemPrompt = "You transcribe a hand-drawn sketch into clean, semantic HTML. " +
	"Read all handwriting, diagrams, lists, tables, and arrows in the image and " +
	"represent them faithfully as an HTML fragment (headings, lists, tables, " +
	"paragraphs). Do NOT invent content that is not in the sketch. Do NOT include " +
	"<html>, <head>, <body>, backticks, or a Markdown code fence — reply with ONLY " +
	"the inner HTML fragment. If a region is illegible, wrap your best guess in " +
	"<mark>…</mark>."

func sketchModel() string {
	if m := strings.TrimSpace(os.Getenv("GIS_SKETCH_MODEL")); m != "" {
		return m
	}
	return defaultSketchModel
}

// SketchConfigured reports whether a chat-vision endpoint is reachable. Callers
// should surface a clear error (not a silent empty note) when this is false.
func SketchConfigured() bool {
	return RouterBaseURL() != "" || strings.TrimSpace(os.Getenv("OPENAI_BASE_URL")) != ""
}

// SketchToHTML sends a sketch image to a vision model and returns a self-
// contained HTML fragment transcribing it. It runs no agent turn and has no
// side effects — the caller writes the resulting note to the vault.
func SketchToHTML(ctx context.Context, img types.ImagePart) (string, error) {
	if strings.TrimSpace(img.Data) == "" {
		return "", fmt.Errorf("empty sketch image")
	}
	if !SketchConfigured() {
		return "", fmt.Errorf("sketch model not configured (set LLM_ROUTER_BASE_URL or OPENAI_BASE_URL)")
	}

	buf, err := json.Marshal(buildSketchRequestBody(sketchModel(), img))
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, OpenAIChatCompletionsURL(), bytes.NewReader(buf))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+openAIAPIKey())

	resp, err := sketchHTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("sketch upstream request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, sketchRespMaxRead))
	if err != nil {
		return "", fmt.Errorf("read sketch response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := string(respBody)
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		return "", fmt.Errorf("sketch HTTP %d: %s", resp.StatusCode, msg)
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("parse sketch response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", nil
	}
	return sanitizeSketchHTML(parsed.Choices[0].Message.Content), nil
}

// buildSketchRequestBody assembles a Chat Completions vision payload: a system
// instruction plus a user message carrying the image as a data URL (the same
// image_url encoding openaiEncodeChatMessages uses). gpt-5 / gpt-6 / o-series need
// max_completion_tokens and reject non-default temperature, so the token field
// and temperature are chosen by model family.
func buildSketchRequestBody(model string, img types.ImagePart) map[string]any {
	dataURL := "data:" + img.MimeType + ";base64," + img.Data
	reqBody := map[string]any{
		"model": model,
		"messages": []map[string]any{
			{"role": "system", "content": sketchSystemPrompt},
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": "Transcribe this sketch into an HTML fragment."},
					{"type": "image_url", "image_url": map[string]any{"url": dataURL}},
				},
			},
		},
	}
	if openaiReasoningFamily(model) {
		reqBody["max_completion_tokens"] = sketchTokenBudget
	} else {
		reqBody["temperature"] = 0.2
		reqBody["max_tokens"] = sketchTokenBudget
	}
	return reqBody
}

// sanitizeSketchHTML strips a Markdown code fence the model may add despite the
// instruction, and trims surrounding whitespace. It deliberately does not
// attempt HTML sanitization — the desktop viewer renders vault HTML inside a
// sandboxed iframe, which is the trust boundary.
func sanitizeSketchHTML(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		// Drop the opening fence line (``` or ```html) and a trailing fence.
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			s = s[nl+1:]
		}
		s = strings.TrimSuffix(strings.TrimRight(s, " \n"), "```")
	}
	return strings.TrimSpace(s)
}
