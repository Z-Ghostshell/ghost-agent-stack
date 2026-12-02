package llm

import (
	"testing"
)

func TestGeminiModelsBaseURL(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "default",
			env:  nil,
			want: defaultGeminiModelsBaseURL,
		},
		{
			name: "GEMINI_API_BASE full prefix",
			env: map[string]string{
				"GEMINI_API_BASE": "https://proxy.example.com/v1beta/models",
				"GEMINI_BASE_URL": "https://ignored.example.com",
			},
			want: "https://proxy.example.com/v1beta/models",
		},
		{
			name: "GEMINI_API_BASE trims trailing slash",
			env: map[string]string{
				"GEMINI_API_BASE": "https://proxy.example.com/v1beta/models/",
			},
			want: "https://proxy.example.com/v1beta/models",
		},
		{
			name: "GEMINI_BASE_URL appends v1beta models",
			env: map[string]string{
				"GEMINI_BASE_URL": "https://generativelanguage.googleapis.com",
			},
			want: defaultGeminiModelsBaseURL,
		},
		{
			name: "GEMINI_BASE_URL trims slash and appends",
			env: map[string]string{
				"GEMINI_BASE_URL": "https://proxy.example.com/",
			},
			want: "https://proxy.example.com/v1beta/models",
		},
		{
			name: "GEMINI_BASE_URL_with_port",
			env: map[string]string{
				"GEMINI_BASE_URL": "http://127.0.0.1:8080",
			},
			want: "http://127.0.0.1:8080/v1beta/models",
		},
		{
			name: "GEMINI_BASE_URL already full models path no duplicate segment",
			env: map[string]string{
				"GEMINI_BASE_URL": "http://host.docker.internal:8080/v1beta/models",
			},
			want: "http://host.docker.internal:8080/v1beta/models",
		},
		{
			name: "GEMINI_API_BASE trims surrounding whitespace",
			env: map[string]string{
				"GEMINI_API_BASE": "  https://proxy.example.com/v1beta/models  ",
			},
			want: "https://proxy.example.com/v1beta/models",
		},
		{
			name: "GEMINI_API_BASE_whitespace_only_falls_through_to_GEMINI_BASE_URL",
			env: map[string]string{
				"GEMINI_API_BASE": "  \t",
				"GEMINI_BASE_URL": "https://fallback.example.com",
			},
			want: "https://fallback.example.com/v1beta/models",
		},
		{
			name: "whitespace_only_both_envs_use_default",
			env: map[string]string{
				"GEMINI_API_BASE": "  ",
				"GEMINI_BASE_URL": "\t",
			},
			want: defaultGeminiModelsBaseURL,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearRouterEnv(t)
			t.Setenv("GEMINI_API_BASE", "")
			t.Setenv("GEMINI_BASE_URL", "")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if got := GeminiModelsBaseURL(); got != tc.want {
				t.Errorf("GeminiModelsBaseURL() = %q, want %q", got, tc.want)
			}
		})
	}
}
