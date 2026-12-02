package llm

import "testing"

func TestAnthropicMessagesURL(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "default", env: nil, want: defaultAnthropicMessagesURL},
		{
			name: "origin_only",
			env:  map[string]string{"ANTHROPIC_BASE_URL": "https://api.anthropic.com"},
			want: "https://api.anthropic.com/v1/messages",
		},
		{
			name: "v1_prefix",
			env:  map[string]string{"ANTHROPIC_BASE_URL": "https://api.anthropic.com/v1"},
			want: "https://api.anthropic.com/v1/messages",
		},
		{
			name: "custom_prefix",
			env:  map[string]string{"ANTHROPIC_BASE_URL": "https://api.z.ai/api/anthropic"},
			want: "https://api.z.ai/api/anthropic/v1/messages",
		},
		{
			name: "full_url_override",
			env:  map[string]string{"ANTHROPIC_BASE_URL": "https://proxy.example/claude/v1/messages"},
			want: "https://proxy.example/claude/v1/messages",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearRouterEnv(t)
			t.Setenv("ANTHROPIC_BASE_URL", "")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if got := AnthropicMessagesURL(); got != tc.want {
				t.Errorf("AnthropicMessagesURL() = %q, want %q", got, tc.want)
			}
		})
	}
}
