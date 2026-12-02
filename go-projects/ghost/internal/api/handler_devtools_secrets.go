package api

import (
	"encoding/json"
	"net/http"
	"strings"
)

// devtoolsSecretsGatewayOK requires GIS_ADMIN_API_KEY so /api/secrets is never wide open when the rest of /api is unauthenticated.
func (s *Server) devtoolsSecretsGatewayOK(w http.ResponseWriter) bool {
	if strings.TrimSpace(s.adminAPIKey) == "" {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("GIS admin API key must be configured to use /api/secrets"))
		return false
	}
	return true
}

func (s *Server) getDevtoolsSecrets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return
	}
	if !s.devtoolsSecretsGatewayOK(w) {
		return
	}
	rows, err := s.cp.ListDevtoolsSecretsMasked(r.Context())
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secrets": rows})
}

func (s *Server) postDevtoolsSecrets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return
	}
	if !s.devtoolsSecretsGatewayOK(w) {
		return
	}
	var body struct {
		Scope   string `json:"scope"`
		TeamID  string `json:"team_id"`
		AgentID string `json:"agent_id"`
		Key     string `json:"key"`
		Value   string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}
	id, err := s.cp.UpsertScopedDevtoolsSecret(r.Context(), body.Scope, body.TeamID, body.AgentID, body.Key, body.Value)
	if err != nil {
		if strings.Contains(err.Error(), "invalid") || strings.Contains(err.Error(), "required") || strings.Contains(err.Error(), "must match") || strings.Contains(err.Error(), "too long") || strings.Contains(err.Error(), "exceeds") {
			writeJSON(w, http.StatusBadRequest, errorResp(err.Error()))
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "id": id})
}

func (s *Server) deleteDevtoolsSecret(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return
	}
	if !s.devtoolsSecretsGatewayOK(w) {
		return
	}
	id := r.PathValue("id")
	if strings.TrimSpace(id) == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("missing id"))
		return
	}
	if err := s.cp.DeleteDevtoolsSecretByID(r.Context(), id); err != nil {
		if strings.Contains(err.Error(), "not found") {
			writeJSON(w, http.StatusNotFound, errorResp(err.Error()))
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}
