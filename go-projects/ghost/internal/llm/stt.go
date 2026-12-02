package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const (
	defaultSTTModel = "gpt-4o-mini-transcribe"
	sttMaxClipBytes = 10 << 20
)

var sttHTTPClient = &http.Client{Timeout: 120 * time.Second}

// ProviderSupportsInlineAudio reports whether the LLM provider accepts inline
// audio parts on the chat request (Gemini today).
func ProviderSupportsInlineAudio(provider string) bool {
	return strings.EqualFold(strings.TrimSpace(provider), "gemini")
}

func sttRouterBaseURL() string {
	if v := strings.TrimSpace(os.Getenv("GIS_TTS_ROUTER_BASE_URL")); v != "" {
		return v
	}
	return RouterBaseURL()
}

func sttRouterAPIKey() string {
	if v := strings.TrimSpace(os.Getenv("GIS_TTS_ROUTER_API_KEY")); v != "" {
		return v
	}
	return RouterAPIKey()
}

func sttModel() string {
	if m := strings.TrimSpace(os.Getenv("GIS_STT_MODEL")); m != "" {
		return m
	}
	return defaultSTTModel
}

func sttConfigured() bool {
	return sttRouterBaseURL() != "" && sttRouterAPIKey() != ""
}

// TranscribeAudioParts sends each clip to the LLM router OpenAI-compatible
// POST /v1/audio/transcriptions endpoint and joins non-empty transcripts.
func TranscribeAudioParts(ctx context.Context, parts []types.AudioPart) (string, error) {
	if len(parts) == 0 {
		return "", nil
	}
	if !sttConfigured() {
		return "", fmt.Errorf("STT router not configured (set GIS_TTS_ROUTER_BASE_URL and GIS_TTS_ROUTER_API_KEY)")
	}
	var out []string
	for i, p := range parts {
		text, err := transcribeOne(ctx, p, i)
		if err != nil {
			return "", err
		}
		text = strings.TrimSpace(text)
		if text != "" {
			out = append(out, text)
		}
	}
	return strings.Join(out, " "), nil
}

func transcribeOne(ctx context.Context, p types.AudioPart, index int) (string, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(p.Data))
	if err != nil {
		return "", fmt.Errorf("decode audio clip %d: %w", index+1, err)
	}
	if len(data) == 0 {
		return "", nil
	}
	if len(data) > sttMaxClipBytes {
		return "", fmt.Errorf("audio clip %d exceeds %d bytes", index+1, sttMaxClipBytes)
	}

	filename, _ := audioFilenameAndMIME(p.MimeType, index)

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	fw, err := w.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(data); err != nil {
		return "", err
	}
	_ = w.WriteField("model", sttModel())
	_ = w.WriteField("response_format", "json")
	if err := w.Close(); err != nil {
		return "", err
	}

	base := strings.TrimRight(sttRouterBaseURL(), "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/audio/transcriptions", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+sttRouterAPIKey())

	resp, err := sttHTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("STT upstream request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read STT response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := string(respBody)
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		return "", fmt.Errorf("STT HTTP %d: %s", resp.StatusCode, msg)
	}

	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("parse STT response: %w", err)
	}
	return parsed.Text, nil
}

func audioFilenameAndMIME(mimeType string, index int) (filename, contentType string) {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	switch {
	case m == "" || m == "audio/wav" || m == "audio/x-wav":
		return fmt.Sprintf("clip-%d.wav", index+1), "audio/wav"
	case m == "audio/mpeg" || m == "audio/mp3":
		return fmt.Sprintf("clip-%d.mp3", index+1), "audio/mpeg"
	case strings.HasPrefix(m, "audio/"):
		ext := strings.TrimPrefix(m, "audio/")
		return fmt.Sprintf("clip-%d.%s", index+1, ext), m
	default:
		return fmt.Sprintf("clip-%d.bin", index+1), "application/octet-stream"
	}
}
