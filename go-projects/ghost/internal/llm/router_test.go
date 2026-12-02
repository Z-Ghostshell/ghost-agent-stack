package llm

import "testing"

// clearRouterEnv blanks every env var that participates in provider resolution so each
// subtest starts from a known empty state (t.Setenv restores originals on cleanup).
func clearRouterEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"OPENAI_API_KEY", "OPENAI_BASE_URL",
		"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL",
		"GOOGLE_API_KEY", "GEMINI_API_BASE", "GEMINI_BASE_URL",
		"LLM_ROUTER_BASE_URL", "LLM_ROUTER_API_KEY",
		"GIS_TTS_ROUTER_BASE_URL", "GIS_TTS_ROUTER_API_KEY", "GIS_STT_MODEL",
	} {
		t.Setenv(k, "")
	}
}

func TestRouterBaseURLAndKey(t *testing.T) {
	clearRouterEnv(t)
	if RouterBaseURL() != "" || RouterAPIKey() != "" {
		t.Fatalf("expected empty router config, got base=%q key=%q", RouterBaseURL(), RouterAPIKey())
	}
	t.Setenv("LLM_ROUTER_BASE_URL", "https://llm-router.example.com/")
	t.Setenv("LLM_ROUTER_API_KEY", "  router-secret  ")
	if got, want := RouterBaseURL(), "https://llm-router.example.com"; got != want {
		t.Errorf("RouterBaseURL() = %q, want %q (trailing slash trimmed)", got, want)
	}
	if got, want := RouterAPIKey(), "router-secret"; got != want {
		t.Errorf("RouterAPIKey() = %q, want %q (trimmed)", got, want)
	}
}

func TestOpenAIResolution(t *testing.T) {
	t.Run("own_base_wins", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("OPENAI_BASE_URL", "https://api.openai.com/v1")
		t.Setenv("LLM_ROUTER_BASE_URL", "https://router.example")
		if got, want := OpenAIChatCompletionsURL(), "https://api.openai.com/v1/chat/completions"; got != want {
			t.Errorf("OpenAIChatCompletionsURL() = %q, want %q", got, want)
		}
	})
	t.Run("router_fallback", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("LLM_ROUTER_BASE_URL", "https://router.example")
		if got, want := OpenAIChatCompletionsURL(), "https://router.example/v1/chat/completions"; got != want {
			t.Errorf("OpenAIChatCompletionsURL() = %q, want %q", got, want)
		}
	})
	t.Run("default", func(t *testing.T) {
		clearRouterEnv(t)
		if got := OpenAIChatCompletionsURL(); got != defaultOpenAIChatCompletionsURL {
			t.Errorf("OpenAIChatCompletionsURL() = %q, want default", got)
		}
	})
	t.Run("key_own_wins", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("OPENAI_API_KEY", "sk-own")
		t.Setenv("LLM_ROUTER_API_KEY", "router-secret")
		if got := openAIAPIKey(); got != "sk-own" {
			t.Errorf("openAIAPIKey() = %q, want sk-own", got)
		}
	})
	t.Run("key_router_fallback", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("LLM_ROUTER_API_KEY", "router-secret")
		if got := openAIAPIKey(); got != "router-secret" {
			t.Errorf("openAIAPIKey() = %q, want router-secret", got)
		}
	})
}

func TestAnthropicResolution(t *testing.T) {
	t.Run("router_fallback", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("LLM_ROUTER_BASE_URL", "https://router.example")
		if got, want := AnthropicMessagesURL(), "https://router.example/v1/messages"; got != want {
			t.Errorf("AnthropicMessagesURL() = %q, want %q", got, want)
		}
	})
	t.Run("own_wins", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("ANTHROPIC_BASE_URL", "https://api.anthropic.com")
		t.Setenv("LLM_ROUTER_BASE_URL", "https://router.example")
		if got, want := AnthropicMessagesURL(), "https://api.anthropic.com/v1/messages"; got != want {
			t.Errorf("AnthropicMessagesURL() = %q, want %q", got, want)
		}
	})
	t.Run("default", func(t *testing.T) {
		clearRouterEnv(t)
		if got := AnthropicMessagesURL(); got != defaultAnthropicMessagesURL {
			t.Errorf("AnthropicMessagesURL() = %q, want default", got)
		}
	})
	t.Run("key_router_fallback", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("LLM_ROUTER_API_KEY", "router-secret")
		if got := anthropicAPIKey(); got != "router-secret" {
			t.Errorf("anthropicAPIKey() = %q, want router-secret", got)
		}
	})
}

func TestGeminiResolution(t *testing.T) {
	t.Run("router_fallback_base", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("LLM_ROUTER_BASE_URL", "https://router.example")
		if got, want := GeminiModelsBaseURL(), "https://router.example/v1beta/models"; got != want {
			t.Errorf("GeminiModelsBaseURL() = %q, want %q", got, want)
		}
	})
	t.Run("gemini_base_wins_over_router", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("GEMINI_BASE_URL", "https://gw.example")
		t.Setenv("LLM_ROUTER_BASE_URL", "https://router.example")
		if got, want := GeminiModelsBaseURL(), "https://gw.example/v1beta/models"; got != want {
			t.Errorf("GeminiModelsBaseURL() = %q, want %q", got, want)
		}
	})
	t.Run("default", func(t *testing.T) {
		clearRouterEnv(t)
		if got := GeminiModelsBaseURL(); got != defaultGeminiModelsBaseURL {
			t.Errorf("GeminiModelsBaseURL() = %q, want default", got)
		}
	})
	t.Run("router_auth_when_key_from_router", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("LLM_ROUTER_API_KEY", "router-secret")
		if !geminiUsesRouterAuth() {
			t.Error("geminiUsesRouterAuth() = false, want true when only router key is set")
		}
		if got := geminiAPIKey(); got != "router-secret" {
			t.Errorf("geminiAPIKey() = %q, want router-secret", got)
		}
	})
	t.Run("native_key_when_google_key_set", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("GOOGLE_API_KEY", "g-own")
		t.Setenv("LLM_ROUTER_API_KEY", "router-secret")
		if geminiUsesRouterAuth() {
			t.Error("geminiUsesRouterAuth() = true, want false when GOOGLE_API_KEY is set")
		}
		if got := geminiAPIKey(); got != "g-own" {
			t.Errorf("geminiAPIKey() = %q, want g-own", got)
		}
	})
}

func TestSTTRouterFallback(t *testing.T) {
	t.Run("own_wins", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("GIS_TTS_ROUTER_BASE_URL", "https://tts.example")
		t.Setenv("GIS_TTS_ROUTER_API_KEY", "tts-key")
		t.Setenv("LLM_ROUTER_BASE_URL", "https://router.example")
		t.Setenv("LLM_ROUTER_API_KEY", "router-secret")
		if got := sttRouterBaseURL(); got != "https://tts.example" {
			t.Errorf("sttRouterBaseURL() = %q, want https://tts.example", got)
		}
		if got := sttRouterAPIKey(); got != "tts-key" {
			t.Errorf("sttRouterAPIKey() = %q, want tts-key", got)
		}
	})
	t.Run("router_fallback", func(t *testing.T) {
		clearRouterEnv(t)
		t.Setenv("GIS_TTS_ROUTER_BASE_URL", "")
		t.Setenv("GIS_TTS_ROUTER_API_KEY", "")
		t.Setenv("LLM_ROUTER_BASE_URL", "https://router.example")
		t.Setenv("LLM_ROUTER_API_KEY", "router-secret")
		if got := sttRouterBaseURL(); got != "https://router.example" {
			t.Errorf("sttRouterBaseURL() = %q, want https://router.example", got)
		}
		if got := sttRouterAPIKey(); got != "router-secret" {
			t.Errorf("sttRouterAPIKey() = %q, want router-secret", got)
		}
	})
}
