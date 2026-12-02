package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/session"
)

const ownerSessionHeader = "X-Ghost-Session-ID"

func (s *Server) createSession(w http.ResponseWriter, r *http.Request) {
	if s.sessionSecret == "" {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("sessions not configured"))
		return
	}

	var req struct {
		AgentID string `json:"agent_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.AgentID == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("agent_id is required"))
		return
	}

	if _, ok := s.cp.GetAgent(req.AgentID); !ok {
		if !s.cp.RestoreAgent(r.Context(), req.AgentID) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}

	sessionID := uuid.NewString()
	ownerHeaders := r.Header.Values(ownerSessionHeader)
	if len(ownerHeaders) > 0 {
		if len(ownerHeaders) != 1 {
			writeJSON(w, http.StatusBadRequest, errorResp("invalid session identity"))
			return
		}
		if s.adminAPIKey == "" || !adminKeyMatches(r, s.adminAPIKey) {
			writeJSON(w, http.StatusForbidden, errorResp("trusted session identity required"))
			return
		}
		sessionID = ownerHeaders[0]
		if sessionID == "" || sessionID != strings.TrimSpace(sessionID) || len(sessionID) > session.MaxSessionIDBytes {
			writeJSON(w, http.StatusBadRequest, errorResp("invalid session identity"))
			return
		}
	}
	token, expiresAt, err := session.Create(s.sessionSecret, req.AgentID, sessionID, s.sessionTTL)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp("failed to create session"))
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"token":       token,
		"agent_id":    req.AgentID,
		"session_id":  sessionID,
		"expires_at":  expiresAt.UTC().Format("2006-01-02T15:04:05Z"),
		"ttl_seconds": int(s.sessionTTL.Seconds()),
	})
}
