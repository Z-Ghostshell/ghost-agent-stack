package api

import (
	"encoding/json"
	"net/http"

	"github.com/Z-Ghostshell/ghost/internal/session"
)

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

	token, expiresAt, err := session.Create(s.sessionSecret, req.AgentID, s.sessionTTL)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp("failed to create session"))
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"token":       token,
		"agent_id":    req.AgentID,
		"expires_at":  expiresAt.UTC().Format("2006-01-02T15:04:05Z"),
		"ttl_seconds": int(s.sessionTTL.Seconds()),
	})
}
