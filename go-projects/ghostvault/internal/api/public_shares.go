package api

import (
	"encoding/json"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/sharecode"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type unlockShareRequest struct {
	Code string `json:"code"`
}

func (s *Server) handlePublicShareMeta(w http.ResponseWriter, r *http.Request) {
	handle := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "handle")))
	token := chi.URLParam(r, "token")
	sh, err := s.Store.GetShareByHandleToken(r.Context(), handle, token)
	if err != nil {
		writeProblem(w, http.StatusNotFound, "not_found", "share not found")
		return
	}
	status := store.ShareStatus(sh)
	if status != "active" {
		writeProblem(w, http.StatusNotFound, "not_found", "share not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"display_name":         sh.DisplayName,
		"share_type":           sh.ShareType,
		"entry_path":           sh.EntryPath,
		"owner_handle":         sh.OwnerHandle,
		"share_token":          sh.ShareToken,
		"expires_at":           sh.ExpiresAt,
		"created_at":           sh.CreatedAt,
		"revoked":              sh.RevokedAt != nil,
		"requires_access_code": store.ShareRequiresAccessCode(sh),
	})
}

func (s *Server) handlePublicShareUnlock(w http.ResponseWriter, r *http.Request) {
	handle := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "handle")))
	token := chi.URLParam(r, "token")
	sh, err := s.Store.GetShareByHandleToken(r.Context(), handle, token)
	if err != nil {
		writeProblem(w, http.StatusNotFound, "not_found", "share not found")
		return
	}
	if !s.Store.IsShareAccessible(sh) {
		writeProblem(w, http.StatusNotFound, "not_found", "share not found")
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	var req unlockShareRequest
	if len(body) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	}

	if store.ShareRequiresAccessCode(sh) {
		hash := ""
		if sh.AccessCodeHash != nil {
			hash = *sh.AccessCodeHash
		}
		if !sharecode.Verify(strings.TrimSpace(req.Code), hash) {
			writeProblem(w, http.StatusForbidden, "forbidden", "incorrect access code")
			return
		}
	}

	response := map[string]any{
		"share_type": sh.ShareType,
		"entry_path": sh.EntryPath,
	}
	if sh.ShareType == store.ShareTypePhotoGallery {
		files, err := s.Store.ListShareFiles(r.Context(), sh.ID)
		if err != nil {
			writeErr(w, err)
			return
		}
		response["gallery"] = galleryPayload(files)
	}
	writeJSON(w, http.StatusOK, response)
}

func galleryPayload(files []*store.ShareFile) map[string]any {
	items := make([]map[string]any, 0, len(files))
	for _, file := range files {
		items = append(items, map[string]any{
			"path":       file.Path,
			"name":       galleryFileName(file.Path),
			"mime_type":  file.MimeType,
			"size_bytes": file.SizeBytes,
		})
	}
	return map[string]any{
		"version": 1,
		"items":   items,
	}
}

func galleryFileName(filePath string) string {
	return path.Base(filePath)
}
