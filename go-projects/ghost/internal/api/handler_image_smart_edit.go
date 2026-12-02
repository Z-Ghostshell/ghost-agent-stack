package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

type imageSmartEditRequest struct {
	Image          types.ImagePart `json:"image"`
	Prompt         string          `json:"prompt"`
	HasAnnotations bool            `json:"has_annotations"`
	AspectRatio    string          `json:"aspect_ratio"`
}

type imageSmartEditResponse struct {
	Image types.ImagePart `json:"image"`
	Text  string          `json:"text,omitempty"`
}

// imageSmartEdit edits an image via gpt-image-2 through the LLM router.
// The client flattens optional annotations onto the image before upload.
func (s *Server) imageSmartEdit(w http.ResponseWriter, r *http.Request) {
	var req imageSmartEditRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}

	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("prompt is required"))
		return
	}

	aspectRatio, ok := llm.NormalizeImageEditAspectRatio(req.AspectRatio)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResp("unsupported aspect_ratio"))
		return
	}

	img, ok := sanitizeSketchImage(req.Image)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResp("no valid image"))
		return
	}

	result, err := llm.SmartEditImage(r.Context(), img, prompt, req.HasAnnotations, aspectRatio)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResp("image edit failed: "+err.Error()))
		return
	}

	writeJSON(w, http.StatusOK, imageSmartEditResponse{
		Image: result.Image,
		Text:  result.Text,
	})
}
