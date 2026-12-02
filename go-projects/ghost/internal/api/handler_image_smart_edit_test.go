package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestImageSmartEdit_Validation(t *testing.T) {
	s := &Server{}

	t.Run("rejects invalid json", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/image-smart-edit", strings.NewReader("{"))
		rr := httptest.NewRecorder()
		s.imageSmartEdit(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status = %d", rr.Code)
		}
	})

	t.Run("rejects empty prompt", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{
			"image":  map[string]string{"data": "iVBOR", "mime_type": "image/png"},
			"prompt": "   ",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/image-smart-edit", bytes.NewReader(body))
		rr := httptest.NewRecorder()
		s.imageSmartEdit(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
		}
		if !strings.Contains(rr.Body.String(), "prompt is required") {
			t.Fatalf("body = %s", rr.Body.String())
		}
	})

	t.Run("rejects unsupported aspect_ratio", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{
			"image":        map[string]string{"data": "iVBOR", "mime_type": "image/png"},
			"prompt":       "edit please",
			"aspect_ratio": "21:9",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/image-smart-edit", bytes.NewReader(body))
		rr := httptest.NewRecorder()
		s.imageSmartEdit(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
		}
		if !strings.Contains(rr.Body.String(), "unsupported aspect_ratio") {
			t.Fatalf("body = %s", rr.Body.String())
		}
	})

	t.Run("rejects invalid image", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{
			"image":  map[string]string{"data": "", "mime_type": "image/png"},
			"prompt": "edit please",
		})
		req := httptest.NewRequest(http.MethodPost, "/api/image-smart-edit", bytes.NewReader(body))
		rr := httptest.NewRecorder()
		s.imageSmartEdit(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
		}
	})
}
