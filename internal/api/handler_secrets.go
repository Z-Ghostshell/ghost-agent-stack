package api

import (
	"encoding/json"
	"net/http"
)

func (s *Server) getAgentSecrets(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return
	}
	id := r.PathValue("id")
	if _, ok := s.cp.GetAgent(id); !ok {
		if !s.cp.RestoreAgent(r.Context(), id) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}
	masked, err := s.cp.GetAgentSecretsMasked(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secrets": masked})
}

func (s *Server) postAgentSecrets(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return
	}
	id := r.PathValue("id")
	if _, ok := s.cp.GetAgent(id); !ok {
		if !s.cp.RestoreAgent(r.Context(), id) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}
	var body struct {
		Secrets map[string]string `json:"secrets"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}
	stored, err := s.cp.MergeAgentSecrets(r.Context(), id, body.Secrets)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "stored": stored})
}

func (s *Server) patchAgentEnv(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	if r.Method != http.MethodPatch {
		writeJSON(w, http.StatusMethodNotAllowed, errorResp("method not allowed"))
		return
	}
	id := r.PathValue("id")
	if _, ok := s.cp.GetAgent(id); !ok {
		if !s.cp.RestoreAgent(r.Context(), id) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}
	var body struct {
		Env map[string]string `json:"env"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}
	updated, err := s.cp.PatchAgentRuntimeEnv(id, body.Env)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "updated": updated})
}
