package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestProviderSupportsInlineAudio(t *testing.T) {
	if !ProviderSupportsInlineAudio("gemini") {
		t.Fatal("gemini should support inline audio")
	}
	if ProviderSupportsInlineAudio("openai") || ProviderSupportsInlineAudio("anthropic") {
		t.Fatal("openai/anthropic should not support inline audio")
	}
}

func TestTranscribeAudioParts(t *testing.T) {
	const want = "hello from voice"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Fatalf("method = %q", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Fatalf("auth = %q", got)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		if r.FormValue("model") != "gpt-4o-mini-transcribe" {
			t.Fatalf("model = %q", r.FormValue("model"))
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": want})
	}))
	defer srv.Close()

	clearRouterEnv(t)
	t.Setenv("GIS_TTS_ROUTER_BASE_URL", srv.URL)
	t.Setenv("GIS_TTS_ROUTER_API_KEY", "test-key")
	t.Setenv("GIS_STT_MODEL", "")

	text, err := TranscribeAudioParts(context.Background(), []types.AudioPart{{
		Data:     base64.StdEncoding.EncodeToString([]byte("RIFF....WAV")),
		MimeType: "audio/wav",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if text != want {
		t.Fatalf("text = %q, want %q", text, want)
	}
}

func TestTranscribeAudioParts_NotConfigured(t *testing.T) {
	// STT falls back to LLM_ROUTER_* when GIS_TTS_* are empty — clear both.
	clearRouterEnv(t)
	_, err := TranscribeAudioParts(context.Background(), []types.AudioPart{{Data: "YQ=="}})
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("err = %v", err)
	}
}
