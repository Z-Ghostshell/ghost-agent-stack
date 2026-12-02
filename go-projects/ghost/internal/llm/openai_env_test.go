package llm

import "testing"

func TestOpenAIChatCompletionsURL(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "default", env: nil, want: defaultOpenAIChatCompletionsURL},
		{
			name: "OPENAI_BASE_URL_v1_prefix",
			env:  map[string]string{"OPENAI_BASE_URL": "https://api.openai.com/v1"},
			want: "https://api.openai.com/v1/chat/completions",
		},
		{
			name: "OPENAI_BASE_URL_trailing_slash",
			env:  map[string]string{"OPENAI_BASE_URL": "https://proxy.example/v1/"},
			want: "https://proxy.example/v1/chat/completions",
		},
		{
			name: "full_url_override",
			env:  map[string]string{"OPENAI_BASE_URL": "https://gateway.example/oa/v1/chat/completions"},
			want: "https://gateway.example/oa/v1/chat/completions",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearRouterEnv(t)
			t.Setenv("OPENAI_BASE_URL", "")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if got := OpenAIChatCompletionsURL(); got != tc.want {
				t.Errorf("OpenAIChatCompletionsURL() = %q, want %q", got, tc.want)
			}
		})
	}
}
