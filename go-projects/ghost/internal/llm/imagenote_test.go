package llm

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestBuildDigestRequestBody(t *testing.T) {
	imgs := []types.ImagePart{
		{Data: "AAA", MimeType: "image/png"},
		{Data: "BBB", MimeType: "image/jpeg"},
	}

	got := buildDigestRequestBody("gpt-5.6-sol", imgs)
	msgs, ok := got["messages"].([]map[string]any)
	if !ok || len(msgs) != 2 {
		t.Fatalf("unexpected messages: %#v", got["messages"])
	}
	parts, ok := msgs[1]["content"].([]map[string]any)
	if !ok {
		t.Fatalf("unexpected user content: %#v", msgs[1]["content"])
	}
	// 1 text + 2 images
	if len(parts) != 3 {
		t.Fatalf("got %d parts, want 3", len(parts))
	}
	if parts[0]["type"] != "text" {
		t.Errorf("first part should be text, got %#v", parts[0])
	}
	img0, _ := parts[1]["image_url"].(map[string]any)
	if img0["url"] != "data:image/png;base64,AAA" {
		t.Errorf("unexpected first image url: %#v", img0["url"])
	}
	img1, _ := parts[2]["image_url"].(map[string]any)
	if img1["url"] != "data:image/jpeg;base64,BBB" {
		t.Errorf("unexpected second image url: %#v", img1["url"])
	}
	if _, ok := got["max_completion_tokens"]; !ok {
		t.Error("expected max_completion_tokens for gpt-5 family")
	}
}
