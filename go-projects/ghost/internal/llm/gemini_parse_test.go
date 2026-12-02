package llm

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestGeminiProvider_parseResponse_thoughtOnlyText(t *testing.T) {
	p := NewGeminiProvider("test")
	raw := `{
  "candidates": [{
    "content": {
      "parts": [
        {"text": "WAKE Process your TODO queue.", "thought": true}
      ]
    }
  }],
  "usageMetadata": {"promptTokenCount": 1, "candidatesTokenCount": 12}
}`
	got, err := p.parseResponse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "WAKE Process your TODO queue." {
		t.Fatalf("content: got %q", got.Content)
	}
	if got.Usage == nil || got.Usage.OutputTokens != 12 {
		t.Fatalf("usage: %+v", got.Usage)
	}
}

func TestGeminiProvider_parseResponse_visiblePreferredOverThought(t *testing.T) {
	p := NewGeminiProvider("test")
	raw := `{
  "candidates": [{
    "content": {
      "parts": [
        {"text": "internal", "thought": true},
        {"text": "SLEEP", "thought": false}
      ]
    }
  }]
}`
	got, err := p.parseResponse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "SLEEP" {
		t.Fatalf("content: got %q want visible only", got.Content)
	}
}

func TestGeminiProvider_parseResponse_emptyParts(t *testing.T) {
	p := NewGeminiProvider("test")
	raw := `{
  "candidates": [{
    "content": {
      "parts": [
        {"thought": true},
        {"text": "", "thought": false}
      ]
    }
  }],
  "usageMetadata": {"promptTokenCount": 1, "candidatesTokenCount": 3}
}`
	got, err := p.parseResponse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "" {
		t.Fatalf("content: got %q want empty", got.Content)
	}
}

func TestGeminiProvider_parseResponse_functionCallIDs(t *testing.T) {
	p := NewGeminiProvider("test")
	raw := `{
  "candidates": [{
    "content": {
      "parts": [
        {"functionCall": {"name": "fn", "args": {}}},
        {"functionCall": {"name": "fn", "args": {"x": 1}}}
      ]
    }
  }]
}`
	got, err := p.parseResponse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ToolCalls) != 2 {
		t.Fatalf("tool calls: %d", len(got.ToolCalls))
	}
	if got.ToolCalls[0].ID == got.ToolCalls[1].ID {
		t.Fatalf("duplicate ids: %q %q", got.ToolCalls[0].ID, got.ToolCalls[1].ID)
	}
	if got.ToolCalls[0].Name != "fn" || got.ToolCalls[1].Name != "fn" {
		t.Fatalf("names: %+v", got.ToolCalls)
	}
}

func TestGeminiProvider_buildRequestBody_thinkingBudget(t *testing.T) {
	p := NewGeminiProvider("gemini-pro")
	budget := 0
	body := p.buildRequestBody(&types.ChatRequest{
		Messages: []types.Message{
			{Role: "user", Content: "hi"},
		},
		MaxTokens:            100,
		Temperature:          0.2,
		GeminiThinkingBudget: &budget,
	})
	gen, ok := body["generationConfig"].(map[string]any)
	if !ok {
		t.Fatalf("generationConfig missing: %#v", body["generationConfig"])
	}
	th, ok := gen["thinkingConfig"].(map[string]any)
	if !ok {
		t.Fatalf("thinkingConfig: %#v", gen["thinkingConfig"])
	}
	if th["thinkingBudget"] != 0 {
		t.Fatalf("thinkingBudget: %#v", th["thinkingBudget"])
	}
}

func TestGeminiProvider_parseResponse_FinishReason(t *testing.T) {
	p := NewGeminiProvider("test")
	raw := `{
  "candidates": [{
    "content": {"parts": [{"text": "cut off"}]},
    "finishReason": "MAX_TOKENS"
  }]
}`
	got, err := p.parseResponse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got.FinishReason != "MAX_TOKENS" {
		t.Fatalf("FinishReason = %q, want MAX_TOKENS", got.FinishReason)
	}
}
