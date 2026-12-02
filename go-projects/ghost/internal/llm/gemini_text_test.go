package llm

import "testing"

func TestGeminiVisibleTextFromParts(t *testing.T) {
	t.Parallel()
	parts := []struct {
		Text         string        `json:"text,omitempty"`
		Thought      bool          `json:"thought,omitempty"`
		FunctionCall *geminiFnCall `json:"functionCall,omitempty"`
	}{
		{Text: "WAKE x", Thought: true},
	}
	if got := geminiVisibleTextFromParts(parts); got != "WAKE x" {
		t.Fatalf("thought-only: got %q", got)
	}
	parts2 := []struct {
		Text         string        `json:"text,omitempty"`
		Thought      bool          `json:"thought,omitempty"`
		FunctionCall *geminiFnCall `json:"functionCall,omitempty"`
	}{
		{Text: "visible", Thought: false},
		{Text: "ignored", Thought: true},
	}
	if got := geminiVisibleTextFromParts(parts2); got != "visible" {
		t.Fatalf("prefer visible: got %q", got)
	}
}
