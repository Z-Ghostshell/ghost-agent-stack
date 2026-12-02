package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Voice-capture intents. A single spoken clip is either a note to file away or
// an actionable request meant for the agent. The classifier defaults to
// IntentNote when unsure — notes are reversible and side-effect free, so a
// misroute costs the user one tap, not a stray agent action.
const (
	IntentNote  = "note"
	IntentAgent = "agent"
)

// TitleIntent bundles the two cheap LLM judgments the voice-capture hot path
// needs — a display title and a route — into one result so the client makes a
// single round trip. Confidence is 0..1; a low value tells the client to keep
// the safe default (note) and surface a one-tap reroute.
type TitleIntent struct {
	Title      string
	Intent     string
	Confidence float64
}

// normalizeIntent coerces arbitrary model output to a known intent, falling
// back to the safe default. Only an explicit, confident "agent" flips the route.
func normalizeIntent(s string) string {
	if strings.EqualFold(strings.TrimSpace(s), IntentAgent) {
		return IntentAgent
	}
	return IntentNote
}

// clampConfidence keeps the score in [0,1]; models occasionally emit >1 or
// negatives.
func clampConfidence(c float64) float64 {
	switch {
	case c < 0:
		return 0
	case c > 1:
		return 1
	default:
		return c
	}
}

// GenerateTitleAndIntent asks a small chat model to both title a captured
// transcript AND classify whether it is a note or an actionable agent request,
// in one JSON response. It never rewrites the body. Like GenerateTitle it is
// best-effort from the caller's view: on any error the caller should fall back
// to a timestamp title and the safe IntentNote default, so capture never fails
// on this. Returns a zero TitleIntent (no error) for blank input.
func GenerateTitleAndIntent(ctx context.Context, text string) (TitleIntent, error) {
	body := strings.TrimSpace(text)
	if body == "" {
		return TitleIntent{Intent: IntentNote}, nil
	}
	if !TitleConfigured() {
		return TitleIntent{}, fmt.Errorf("title model not configured (set LLM_ROUTER_BASE_URL or OPENAI_BASE_URL)")
	}
	if r := []rune(body); len(r) > titleMaxInputRunes {
		body = string(r[:titleMaxInputRunes])
	}

	buf, err := json.Marshal(buildTitleIntentRequestBody(titleModel(), body))
	if err != nil {
		return TitleIntent{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, OpenAIChatCompletionsURL(), bytes.NewReader(buf))
	if err != nil {
		return TitleIntent{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+openAIAPIKey())

	resp, err := titleHTTPClient.Do(req)
	if err != nil {
		return TitleIntent{}, fmt.Errorf("title/intent upstream request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return TitleIntent{}, fmt.Errorf("read title/intent response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := string(respBody)
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		return TitleIntent{}, fmt.Errorf("title/intent HTTP %d: %s", resp.StatusCode, msg)
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return TitleIntent{}, fmt.Errorf("parse title/intent response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return TitleIntent{Intent: IntentNote}, nil
	}
	return parseTitleIntentContent(parsed.Choices[0].Message.Content), nil
}

// parseTitleIntentContent decodes the model's JSON object. The model is asked
// for {title, intent, confidence}; anything malformed degrades to a usable
// result (empty title, safe note default) rather than an error, so a chatty or
// broken model never sinks the capture.
func parseTitleIntentContent(content string) TitleIntent {
	raw := extractJSONObject(content)
	if raw == "" {
		// Non-JSON reply: treat the whole thing as a title, route as note.
		return TitleIntent{Title: sanitizeTitle(content), Intent: IntentNote}
	}
	var obj struct {
		Title      string  `json:"title"`
		Intent     string  `json:"intent"`
		Confidence float64 `json:"confidence"`
	}
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return TitleIntent{Title: sanitizeTitle(content), Intent: IntentNote}
	}
	return TitleIntent{
		Title:      sanitizeTitle(obj.Title),
		Intent:     normalizeIntent(obj.Intent),
		Confidence: clampConfidence(obj.Confidence),
	}
}

// extractJSONObject pulls the first {...} span from a model reply, tolerating
// leading prose or ```json fences that non-strict models wrap around JSON.
func extractJSONObject(s string) string {
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start < 0 || end <= start {
		return ""
	}
	return s[start : end+1]
}

// buildTitleIntentRequestBody assembles the Chat Completions payload for the
// combined title+intent request. Mirrors buildTitleRequestBody's model-family
// handling (reasoning models reject temperature and want
// max_completion_tokens), but asks for a JSON object instead of a bare title.
func buildTitleIntentRequestBody(model, body string) map[string]any {
	system := "You process a captured voice transcript. Reply with ONLY a JSON object, no prose, " +
		"no markdown fences, with exactly these keys:\n" +
		`  "title": a short 3-8 word title summarizing the transcript (no trailing punctuation),` + "\n" +
		`  "intent": "agent" if the transcript is an actionable request, command, or question directed at an assistant ` +
		`(e.g. "find...", "email...", "remind me to...", "what is...", "schedule..."); otherwise "note" for a reflection, ` +
		`idea, observation, list, or note-to-self,` + "\n" +
		`  "confidence": a number from 0 to 1 for how sure you are of the intent.` + "\n" +
		`When in doubt, use "note".`
	reqBody := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": body},
		},
		"response_format": map[string]string{"type": "json_object"},
	}
	if openaiReasoningFamily(model) {
		reqBody["max_completion_tokens"] = titleTokenBudget
	} else {
		reqBody["temperature"] = 0.2
		reqBody["max_tokens"] = titleTokenBudget
	}
	return reqBody
}
