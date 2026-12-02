package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

func (s *Server) getAgentRuntimeDebug(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.cp.PGStore() == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("database not configured"))
		return
	}
	if !s.agentIDPresent(r.Context(), id) {
		writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
		return
	}
	row, err := s.cp.PGStore().AgentRuntimeDebug.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (s *Server) putAgentRuntimeDebug(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.cp.PGStore() == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("database not configured"))
		return
	}
	if !s.agentIDPresent(r.Context(), id) {
		writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
		return
	}
	var body store.AgentRuntimeDebug
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid json body"))
		return
	}
	body.AgentID = id
	if body.TablesAllowlist == nil {
		body.TablesAllowlist = []string{}
	}
	if err := s.cp.PGStore().AgentRuntimeDebug.Upsert(r.Context(), &body); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	row, err := s.cp.PGStore().AgentRuntimeDebug.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, row)
}

func (s *Server) agentIDPresent(ctx context.Context, id string) bool {
	if _, ok := s.cp.GetAgent(id); ok {
		return true
	}
	if s.cp.PGStore() == nil {
		return false
	}
	rec, err := s.cp.PGStore().Agents.Get(ctx, id)
	if err != nil {
		return false
	}
	return rec != nil
}
