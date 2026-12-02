package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// maxImageNoteImages mirrors the WebSocket per-message image cap.
const maxImageNoteImages = 5

type imageToNoteRequest struct {
	Images []types.ImagePart `json:"images"`
	// Mode is "ocr" (Mistral Document AI text extract) or "digest" (vision
	// comprehensive HTML note). "html" keep-images is client-side only.
	Mode string `json:"mode"`
	// Title requests an LLM-generated short title alongside the body.
	Title bool `json:"title"`
}

type imageToNoteResponse struct {
	// Body is markdown for mode=ocr, an HTML fragment for mode=digest.
	Body  string `json:"body"`
	Title string `json:"title,omitempty"`
	// Format hints the client how to wrap/store the body.
	Format string `json:"format"` // "markdown" | "html"
}

// imageToNote converts one or more images into note body text WITHOUT running
// an agent turn. The client embeds originals (when desired) and writes the
// resulting note to the vault itself.
func (s *Server) imageToNote(w http.ResponseWriter, r *http.Request) {
	var req imageToNoteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode != "ocr" && mode != "digest" {
		writeJSON(w, http.StatusBadRequest, errorResp(`mode must be "ocr" or "digest"`))
		return
	}

	images, ok := sanitizeImageNoteImages(req.Images)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResp("no valid images"))
		return
	}

	var (
		body   string
		format string
		err    error
	)
	switch mode {
	case "ocr":
		format = "markdown"
		body, err = llm.OCRImages(r.Context(), images)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, errorResp("OCR failed: "+err.Error()))
			return
		}
	case "digest":
		format = "html"
		body, err = llm.DigestImagesToHTML(r.Context(), images)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, errorResp("vision digest failed: "+err.Error()))
			return
		}
	}
	body = strings.TrimSpace(body)
	if body == "" {
		writeJSON(w, http.StatusBadGateway, errorResp("image processing produced no content"))
		return
	}

	resp := imageToNoteResponse{Body: body, Format: format}
	if req.Title {
		if title, terr := llm.GenerateTitle(r.Context(), body); terr == nil {
			resp.Title = title
		} else {
			slog.Warn("image-note title generation failed", "err", terr, "mode", mode)
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

func sanitizeImageNoteImages(images []types.ImagePart) ([]types.ImagePart, bool) {
	if len(images) == 0 {
		return nil, false
	}
	if len(images) > maxImageNoteImages {
		images = images[:maxImageNoteImages]
	}
	out := make([]types.ImagePart, 0, len(images))
	for _, img := range images {
		clean, ok := sanitizeSketchImage(img)
		if !ok {
			continue
		}
		out = append(out, clean)
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}
