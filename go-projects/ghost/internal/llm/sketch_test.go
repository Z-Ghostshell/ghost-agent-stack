package llm

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestSanitizeSketchHTML(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain fragment untouched", "<h1>Notes</h1>", "<h1>Notes</h1>"},
		{"strips ```html fence", "```html\n<p>hi</p>\n```", "<p>hi</p>"},
		{"strips bare fence", "```\n<ul><li>x</li></ul>\n```", "<ul><li>x</li></ul>"},
		{"trims whitespace", "   <p>y</p>   ", "<p>y</p>"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sanitizeSketchHTML(c.in); got != c.want {
				t.Errorf("sanitizeSketchHTML(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestBuildSketchRequestBody(t *testing.T) {
	img := types.ImagePart{Data: "iVBOR", MimeType: "image/png"}

	t.Run("reasoning family uses max_completion_tokens, no temperature", func(t *testing.T) {
		got := buildSketchRequestBody("gpt-5.6-sol", img)
		if _, ok := got["max_completion_tokens"]; !ok {
			t.Error("expected max_completion_tokens for gpt-5 family")
		}
		if _, ok := got["max_tokens"]; ok {
			t.Error("gpt-5 family must not send max_tokens")
		}
		if _, ok := got["temperature"]; ok {
			t.Error("gpt-5 family must not send temperature")
		}
	})

	t.Run("classic model uses max_tokens and temperature", func(t *testing.T) {
		got := buildSketchRequestBody("gpt-4o", img)
		if _, ok := got["max_tokens"]; !ok {
			t.Error("expected max_tokens for classic model")
		}
		if _, ok := got["temperature"]; !ok {
			t.Error("expected temperature for classic model")
		}
	})

	t.Run("encodes image as data url in user parts", func(t *testing.T) {
		got := buildSketchRequestBody("gpt-5.6-sol", img)
		msgs, ok := got["messages"].([]map[string]any)
		if !ok || len(msgs) != 2 {
			t.Fatalf("unexpected messages shape: %T len=%d", got["messages"], len(msgs))
		}
		parts, ok := msgs[1]["content"].([]map[string]any)
		if !ok || len(parts) != 2 {
			t.Fatalf("unexpected user content shape: %T", msgs[1]["content"])
		}
		imgURL, _ := parts[1]["image_url"].(map[string]any)
		url, _ := imgURL["url"].(string)
		if url != "data:image/png;base64,iVBOR" {
			t.Errorf("unexpected data url: %q", url)
		}
	})
}
