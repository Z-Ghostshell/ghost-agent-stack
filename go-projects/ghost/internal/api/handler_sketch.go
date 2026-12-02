package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// sketchMaxB64Bytes caps the base64 image, mirroring the WebSocket image path.
const sketchMaxB64Bytes = 10 * 1024 * 1024

// allowedSketchMime lists MIME types accepted for an inline sketch image.
var allowedSketchMime = map[string]struct{}{
	"image/png":  {},
	"image/jpeg": {},
	"image/webp": {},
	"image/gif":  {},
}

type sketchRequest struct {
	// Image is the base64-encoded sketch (PNG by default).
	Image types.ImagePart `json:"image"`
	// Title requests an LLM-generated short title alongside the HTML.
	Title bool `json:"title"`
}

type sketchResponse struct {
	HTML  string `json:"html"`
	Title string `json:"title,omitempty"`
}

// sketchToNote converts a sketch image to an HTML fragment WITHOUT running an
// agent turn: no dialog, no chat reply. The client embeds the original image and
// writes the resulting HTML note to the vault itself (mirrors /api/transcribe).
func (s *Server) sketchToNote(w http.ResponseWriter, r *http.Request) {
	var req sketchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}

	img, ok := sanitizeSketchImage(req.Image)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResp("no valid sketch image"))
		return
	}

	html, err := llm.SketchToHTML(r.Context(), img)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResp("sketch transcription failed: "+err.Error()))
		return
	}
	html = strings.TrimSpace(html)
	if html == "" {
		writeJSON(w, http.StatusBadGateway, errorResp("sketch produced no content"))
		return
	}

	resp := sketchResponse{HTML: html}
	if req.Title {
		// Best-effort: derive a title from the transcribed HTML. A failure must
		// never sink the note; the client falls back to a timestamp title.
		if title, terr := llm.GenerateTitle(r.Context(), html); terr == nil {
			resp.Title = title
		} else {
			slog.Warn("sketch-note title generation failed", "err", terr)
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

// sanitizeSketchImage enforces the same MIME allowlist and size cap as the
// WebSocket image path, so the HTTP surface can't bypass them.
func sanitizeSketchImage(img types.ImagePart) (types.ImagePart, bool) {
	data := strings.TrimSpace(img.Data)
	if data == "" || len(data) > sketchMaxB64Bytes {
		return types.ImagePart{}, false
	}
	mt := strings.ToLower(strings.TrimSpace(img.MimeType))
	if mt == "" {
		mt = "image/png"
	}
	if _, ok := allowedSketchMime[mt]; !ok {
		return types.ImagePart{}, false
	}
	return types.ImagePart{Data: data, MimeType: mt}, true
}
