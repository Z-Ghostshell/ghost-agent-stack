package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type Problem struct {
	Type   string `json:"type,omitempty"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail,omitempty"`
}

func writeProblem(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Problem{Title: title, Status: status, Detail: detail})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeProblem(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, store.ErrAlreadyExists):
		writeProblem(w, http.StatusConflict, "already_exists", err.Error())
	case errors.Is(err, store.ErrQuotaExceeded):
		writeProblem(w, http.StatusInsufficientStorage, "quota_exceeded", err.Error())
	case errors.Is(err, store.ErrDraftLimitExceeded):
		writeProblem(w, http.StatusConflict, "draft_limit", err.Error())
	case errors.Is(err, store.ErrEncryptedDocument):
		writeProblem(w, http.StatusConflict, "encrypted_document", err.Error())
	default:
		writeProblem(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}
