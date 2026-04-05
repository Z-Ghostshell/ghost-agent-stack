package api

import "net/http"

func (s *Server) adminResetKnowledge(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ks := s.cp.KnowledgeStore()
	if ks == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("knowledge store not available"))
		return
	}
	n, err := ks.DeleteAll(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "deleted": n})
}

func (s *Server) adminResetTasks(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ts := s.cp.TaskStore()
	if ts == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("task store not available"))
		return
	}
	n, err := ts.DeleteAll(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "deleted": n})
}

func (s *Server) adminResetAgents(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ids, err := s.cp.DeleteDynamicAgents(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "deleted": len(ids), "agent_ids": ids})
}

func (s *Server) adminResetMemory(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	n, err := s.cp.WipeAllMemories(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "deleted": n})
}
