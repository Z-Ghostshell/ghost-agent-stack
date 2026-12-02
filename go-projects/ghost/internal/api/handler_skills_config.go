package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/control"
)

func (s *Server) getAgentSkillsConfig(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	payload, err := s.cp.GetAgentSkillsConfig(r.Context(), id)
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "no archetype") {
			status = http.StatusNotFound
		}
		writeJSON(w, status, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) patchAgentSkillsConfig(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	var body control.PatchAgentSkillsRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}
	result, err := s.cp.PatchAgentSkills(r.Context(), id, body)
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "not pickable") ||
			strings.Contains(err.Error(), "requires tools") ||
			strings.Contains(err.Error(), "cycle") {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) restartAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	if err := s.cp.RestartAgent(r.Context(), id); err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSON(w, status, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "restarted", "agent_id": id})
}
