package llm

import (
	"testing"
)

func TestAnthropicParseResponse_StopReason(t *testing.T) {
	p := &AnthropicProvider{}
	raw := []byte(`{
  "content": [{"type": "text", "text": "partial"}],
  "stop_reason": "max_tokens",
  "usage": {"input_tokens": 1, "output_tokens": 2}
}`)
	resp, err := p.parseResponse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if resp.FinishReason != "max_tokens" {
		t.Fatalf("FinishReason = %q, want max_tokens", resp.FinishReason)
	}
	if resp.Content != "partial" {
		t.Fatalf("Content = %q", resp.Content)
	}
}
