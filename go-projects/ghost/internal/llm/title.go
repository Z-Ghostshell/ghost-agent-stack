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
)

const (
	defaultTitleModel  = "gpt-6-luna"
	titleMaxInputRunes = 4000
	titleMaxOutputLen  = 80
	// titleTokenBudget caps output tokens. Reasoning-family models (gpt-5/gpt-6/o-series)
	// spend part of this budget on hidden reasoning before emitting the title, so
	// it is set well above the handful of tokens a title needs.
	titleTokenBudget = 256
)

var titleHTTPClient = &http.Client{Timeout: 30 * time.Second}

func titleModel() string {
	if m := strings.TrimSpace(os.Getenv("GIS_TITLE_MODEL")); m != "" {
		return m
	}
	return defaultTitleModel
}

// TitleConfigured reports whether a chat endpoint is reachable for title
// generation. Callers should fall back to a non-LLM title when this is false.
func TitleConfigured() bool {
	return RouterBaseURL() != "" || strings.TrimSpace(os.Getenv("OPENAI_BASE_URL")) != ""
}

// GenerateTitle asks a small chat model for a short, plain-text title
// summarizing text. It never rewrites or returns the body — only a title.
// Returns an empty string (no error) when the input is blank; callers should
// fall back to a timestamp-based title on error so capture never fails on this.
func GenerateTitle(ctx context.Context, text string) (string, error) {
	body := strings.TrimSpace(text)
	if body == "" {
		return "", nil
	}
	if !TitleConfigured() {
		return "", fmt.Errorf("title model not configured (set LLM_ROUTER_BASE_URL or OPENAI_BASE_URL)")
	}
	if r := []rune(body); len(r) > titleMaxInputRunes {
		body = string(r[:titleMaxInputRunes])
	}

	buf, err := json.Marshal(buildTitleRequestBody(titleModel(), body))
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, OpenAIChatCompletionsURL(), bytes.NewReader(buf))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+openAIAPIKey())

	resp, err := titleHTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("title upstream request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read title response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := string(respBody)
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		return "", fmt.Errorf("title HTTP %d: %s", resp.StatusCode, msg)
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("parse title response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", nil
	}
	return sanitizeTitle(parsed.Choices[0].Message.Content), nil
}

// buildTitleRequestBody assembles the Chat Completions payload for a title
// request. gpt-5 / gpt-6 / o-series reject non-default temperature and expect
// max_completion_tokens instead of max_tokens (see openai.go), so the token
// field and temperature are selected by model family — the default
// (gpt-6-luna) and any classic GIS_TITLE_MODEL override both produce a valid
// request.
func buildTitleRequestBody(model, body string) map[string]any {
	reqBody := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{
				"role": "system",
				"content": "You write a single short title (3-8 words) summarizing a voice note. " +
					"Reply with ONLY the title text: no quotes, no punctuation at the end, no preamble.",
			},
			{"role": "user", "content": body},
		},
	}
	if openaiReasoningFamily(model) {
		reqBody["max_completion_tokens"] = titleTokenBudget
	} else {
		reqBody["temperature"] = 0.2
		reqBody["max_tokens"] = titleTokenBudget
	}
	return reqBody
}

// sanitizeTitle strips wrapping quotes/whitespace, collapses to one line, and
// caps the length so a misbehaving model can't return a body-length "title".
func sanitizeTitle(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	s = strings.Trim(s, "\"'` ")
	if r := []rune(s); len(r) > titleMaxOutputLen {
		s = strings.TrimSpace(string(r[:titleMaxOutputLen]))
	}
	return s
}
