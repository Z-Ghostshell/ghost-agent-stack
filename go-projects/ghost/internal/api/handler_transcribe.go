package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// transcribeMaxAudios caps clips per request, mirroring the WebSocket path.
const transcribeMaxAudios = 5

// transcribeMaxB64Bytes caps a single base64 clip, mirroring the WebSocket path.
const transcribeMaxB64Bytes = 10 * 1024 * 1024

type transcribeRequest struct {
	Audio []types.AudioPart `json:"audio"`
	// Title requests an LLM-generated short title alongside the transcript.
	// Defaults to false; when the title model is unconfigured the response
	// simply omits the title rather than failing.
	Title bool `json:"title"`
	// Classify additionally asks the LLM to route the transcript as a "note"
	// or an actionable "agent" request. Folded into the same call as Title, so
	// the multifunctional voice button gets both judgments in one round trip.
	// Best-effort: a failure leaves intent empty and never sinks the transcript.
	Classify bool `json:"classify"`
}

type transcribeResponse struct {
	Transcript string `json:"transcript"`
	Title      string `json:"title,omitempty"`
	// Intent is "note" or "agent" when Classify was requested and succeeded;
	// empty otherwise. Confidence is 0..1. The client treats a missing or
	// low-confidence intent as the safe "note" default.
	Intent     string  `json:"intent,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
}

// transcribe converts inline audio to text WITHOUT running an agent turn. It is
// the capture primitive for voice notes: no dialog turn is created, no LLM
// reply is generated. The client writes the resulting note to the vault itself.
func (s *Server) transcribe(w http.ResponseWriter, r *http.Request) {
	var req transcribeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}

	parts := sanitizeTranscribeAudio(req.Audio)
	if len(parts) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResp("no valid audio clips"))
		return
	}

	transcript, err := llm.TranscribeAudioParts(r.Context(), parts)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResp("transcription failed: "+err.Error()))
		return
	}
	transcript = strings.TrimSpace(transcript)

	resp := transcribeResponse{Transcript: transcript}
	switch {
	case req.Classify && transcript != "":
		// Combined title + route in one LLM call. Best-effort: on failure the
		// client falls back to a timestamp title and the safe "note" default.
		if ti, cerr := llm.GenerateTitleAndIntent(r.Context(), transcript); cerr == nil {
			resp.Title = ti.Title
			resp.Intent = ti.Intent
			resp.Confidence = ti.Confidence
		} else {
			slog.Warn("voice-note title/intent classification failed", "err", cerr)
		}
	case req.Title && transcript != "":
		// Best-effort: a title failure must never sink the transcript. The
		// client falls back to a timestamp title when this is empty.
		if title, terr := llm.GenerateTitle(r.Context(), transcript); terr == nil {
			resp.Title = title
		} else {
			slog.Warn("voice-note title generation failed", "err", terr)
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

// sanitizeTranscribeAudio applies the same allowlist and size limits the
// WebSocket audio path enforces, so the HTTP surface can't bypass them.
func sanitizeTranscribeAudio(parts []types.AudioPart) []types.AudioPart {
	if len(parts) == 0 {
		return nil
	}
	if len(parts) > transcribeMaxAudios {
		parts = parts[:transcribeMaxAudios]
	}
	out := make([]types.AudioPart, 0, len(parts))
	for _, p := range parts {
		if len(p.Data) == 0 || len(p.Data) > transcribeMaxB64Bytes {
			continue
		}
		mt := strings.ToLower(strings.TrimSpace(p.MimeType))
		if _, ok := allowedAudioMime[mt]; !ok {
			continue
		}
		out = append(out, types.AudioPart{Data: strings.TrimSpace(p.Data), MimeType: mt})
	}
	return out
}
