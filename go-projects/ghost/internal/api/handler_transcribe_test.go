package api

import (
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestSanitizeTranscribeAudio(t *testing.T) {
	t.Run("drops empty, disallowed-mime, and oversized clips", func(t *testing.T) {
		parts := []types.AudioPart{
			{Data: "  Zm9v  ", MimeType: "audio/wav"},                                   // kept, trimmed
			{Data: "", MimeType: "audio/wav"},                                           // dropped: empty
			{Data: "Zm9v", MimeType: "text/plain"},                                      // dropped: mime not allowed
			{Data: "Zm9v", MimeType: "AUDIO/MPEG"},                                      // kept, mime lowercased
			{Data: strings.Repeat("A", transcribeMaxB64Bytes+1), MimeType: "audio/wav"}, // dropped: too big
		}
		out := sanitizeTranscribeAudio(parts)
		if len(out) != 2 {
			t.Fatalf("expected 2 valid clips, got %d", len(out))
		}
		if out[0].Data != "Zm9v" {
			t.Errorf("clip data not trimmed: %q", out[0].Data)
		}
		if out[1].MimeType != "audio/mpeg" {
			t.Errorf("mime not normalized to lowercase: %q", out[1].MimeType)
		}
	})

	t.Run("caps clip count", func(t *testing.T) {
		parts := make([]types.AudioPart, transcribeMaxAudios+3)
		for i := range parts {
			parts[i] = types.AudioPart{Data: "Zm9v", MimeType: "audio/wav"}
		}
		out := sanitizeTranscribeAudio(parts)
		if len(out) != transcribeMaxAudios {
			t.Fatalf("expected clips capped at %d, got %d", transcribeMaxAudios, len(out))
		}
	})

	t.Run("nil for empty input", func(t *testing.T) {
		if out := sanitizeTranscribeAudio(nil); out != nil {
			t.Fatalf("expected nil, got %v", out)
		}
	})
}
