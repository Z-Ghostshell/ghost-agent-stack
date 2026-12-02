package agent

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestSanitizeToolContent(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		want string // empty means "unchanged"
	}{
		{name: "plain text unchanged", in: "hello world", want: "hello world"},
		{name: "valid multibyte unchanged", in: "café — 日本語", want: "café — 日本語"},
		{name: "empty unchanged", in: "", want: ""},
		{name: "invalid utf8 replaced", in: "abc\xff\xfedef"},
		{name: "nul stripped", in: "a\x00b"},
		{name: "png signature", in: "\x89PNG\r\n\x1a\n\x00\x00"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeToolContent(tc.in)
			// Result must always be provider-safe.
			if !utf8.ValidString(got) {
				t.Fatalf("result not valid UTF-8: %q", got)
			}
			if strings.ContainsRune(got, 0) {
				t.Fatalf("result contains NUL: %q", got)
			}
			if tc.want != "" && got != tc.want {
				t.Errorf("sanitizeToolContent(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestToolResultVisionMessage(t *testing.T) {
	imgs := []types.ImagePart{{Data: "ZmFrZQ==", MimeType: "image/jpeg"}}
	if msg := toolResultVisionMessage(nil, false); msg != nil {
		t.Fatal("expected nil without images")
	}
	if msg := toolResultVisionMessage(imgs, true); msg != nil {
		t.Fatal("expected nil when vision disabled")
	}
	msg := toolResultVisionMessage(imgs, false)
	if msg == nil {
		t.Fatal("expected follow-up message")
		return
	}
	if msg.Role != "user" {
		t.Fatalf("role = %q", msg.Role)
	}
	if !strings.Contains(msg.Content, "screenshot") {
		t.Fatalf("content = %q", msg.Content)
	}
	if len(msg.Images) != 1 {
		t.Fatalf("images = %d", len(msg.Images))
	}
}
