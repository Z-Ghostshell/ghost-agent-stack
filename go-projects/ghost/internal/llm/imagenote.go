package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const (
	// digestTokenBudget is generous: multi-image comprehensive notes need room
	// for reasoning-family hidden tokens plus the HTML body.
	digestTokenBudget = 8192
)

// digestSystemPrompt asks the vision model for a comprehensive note from one or
// more photos/screenshots — broader than the sketch-only transcription prompt.
const digestSystemPrompt = "You write a comprehensive note from one or more photos or screenshots. " +
	"Read all visible text, UI, diagrams, tables, and context across every image. " +
	"Produce a clear, well-structured HTML fragment (headings, lists, tables, " +
	"paragraphs) that captures the substance a human would want to keep. " +
	"Synthesize across images when they belong together; call out contradictions. " +
	"Do NOT invent facts that are not supported by the images. Do NOT include " +
	"<html>, <head>, <body>, backticks, or a Markdown code fence — reply with ONLY " +
	"the inner HTML fragment. If something is illegible, wrap your best guess in " +
	"<mark>…</mark>."

// DigestImagesToHTML sends one or more images to a vision model and returns a
// self-contained HTML fragment. No agent turn, no side effects.
func DigestImagesToHTML(ctx context.Context, images []types.ImagePart) (string, error) {
	if len(images) == 0 {
		return "", fmt.Errorf("no images to digest")
	}
	for i, img := range images {
		if strings.TrimSpace(img.Data) == "" {
			return "", fmt.Errorf("empty image at index %d", i)
		}
	}
	if !SketchConfigured() {
		return "", fmt.Errorf("vision model not configured (set LLM_ROUTER_BASE_URL or OPENAI_BASE_URL)")
	}

	buf, err := json.Marshal(buildDigestRequestBody(sketchModel(), images))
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
		return "", fmt.Errorf("digest upstream request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, sketchRespMaxRead))
	if err != nil {
		return "", fmt.Errorf("read digest response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := string(respBody)
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		return "", fmt.Errorf("digest HTTP %d: %s", resp.StatusCode, msg)
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("parse digest response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", nil
	}
	return sanitizeSketchHTML(parsed.Choices[0].Message.Content), nil
}

func buildDigestRequestBody(model string, images []types.ImagePart) map[string]any {
	userContent := make([]map[string]any, 0, 1+len(images))
	userContent = append(userContent, map[string]any{
		"type": "text",
		"text": "Write a comprehensive HTML note from these image(s).",
	})
	for _, img := range images {
		mime := strings.TrimSpace(img.MimeType)
		if mime == "" {
			mime = "image/png"
		}
		dataURL := "data:" + mime + ";base64," + img.Data
		userContent = append(userContent, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": dataURL},
		})
	}
	reqBody := map[string]any{
		"model": model,
		"messages": []map[string]any{
			{"role": "system", "content": digestSystemPrompt},
			{"role": "user", "content": userContent},
		},
	}
	if openaiReasoningFamily(model) {
		reqBody["max_completion_tokens"] = digestTokenBudget
	} else {
		reqBody["temperature"] = 0.2
		reqBody["max_tokens"] = digestTokenBudget
	}
	return reqBody
}
