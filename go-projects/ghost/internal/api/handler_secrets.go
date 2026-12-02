package api

import (
	"encoding/json"
	"net/http"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/control"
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

// getAgentConnections returns the redacted HTTP-connection bindings for an
// agent (base URL, header names, and whether each referenced secret resolves).
// Secret values are never included.
func (s *Server) getAgentConnections(w http.ResponseWriter, r *http.Request) {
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
	conns := s.cp.AgentConnections(id)
	if conns == nil {
		conns = []control.ConnectionView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": conns})
}

// deleteAgentConnection unbinds a single connection by name. It exists because
// PATCH /metadata refuses an empty connections array, so an agent whose only
// connection is mail would otherwise have no way to disconnect it.
func (s *Server) deleteAgentConnection(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	if r.Method != http.MethodDelete {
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
	conns, err := s.cp.DeleteAgentConnection(r.Context(), id, r.PathValue("name"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp(err.Error()))
		return
	}
	if conns == nil {
		conns = []control.ConnectionView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": conns})
}

// patchAgentMetadata merges metadata for an agent (e.g. connection descriptors)
// and rebuilds its tool registry so store-bound tools light up without restart.
func (s *Server) patchAgentMetadata(w http.ResponseWriter, r *http.Request) {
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
		Metadata map[string]any `json:"metadata"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}
	merged, err := s.cp.PatchAgentMetadata(r.Context(), id, body.Metadata)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"metadata": merged})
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
