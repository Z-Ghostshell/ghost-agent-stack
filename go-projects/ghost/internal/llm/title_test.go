package llm

import (
	"strings"
	"testing"
)

func TestSanitizeTitle(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"trims whitespace", "  Groceries for the week  ", "Groceries for the week"},
		{"strips wrapping quotes", "\"Call the dentist\"", "Call the dentist"},
		{"keeps only first line", "Meeting notes\nfollowed by body text", "Meeting notes"},
		{"blank stays blank", "   ", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sanitizeTitle(c.in); got != c.want {
				t.Errorf("sanitizeTitle(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}

	t.Run("caps overly long output", func(t *testing.T) {
		long := strings.Repeat("word ", 40)
		got := sanitizeTitle(long)
		if len([]rune(got)) > titleMaxOutputLen {
			t.Errorf("title not capped: %d runes", len([]rune(got)))
		}
	})
}

func TestBuildTitleRequestBody(t *testing.T) {
	t.Run("reasoning family uses max_completion_tokens and omits temperature", func(t *testing.T) {
		got := buildTitleRequestBody("gpt-5.6-luna", "hello")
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
		got := buildTitleRequestBody("gpt-4o-mini", "hello")
		if _, ok := got["max_tokens"]; !ok {
			t.Error("expected max_tokens for classic model")
		}
		if _, ok := got["max_completion_tokens"]; ok {
			t.Error("classic model must not send max_completion_tokens")
		}
		if _, ok := got["temperature"]; !ok {
			t.Error("classic model should send temperature")
		}
	})
}
