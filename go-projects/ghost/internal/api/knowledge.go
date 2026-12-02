package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func (s *Server) knowledgeBriefing(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("agent_id")
	text, err := s.cp.KnowledgeBriefing(r.Context(), agentID)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp(err.Error()))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(text))
}

func (s *Server) createKnowledge(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ks := s.cp.KnowledgeStore()
	if ks == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("knowledge store not available"))
		return
	}

	var k store.Knowledge
	if err := json.NewDecoder(r.Body).Decode(&k); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body: "+err.Error()))
		return
	}
	if k.Title == "" || k.Content == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("title and content are required"))
		return
	}
	if k.ID == "" {
		k.ID = types.NewEventID()
	}

	if err := ks.Create(r.Context(), &k); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}

	created, _ := ks.Get(r.Context(), k.ID)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) listKnowledge(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ks := s.cp.KnowledgeStore()
	if ks == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("knowledge store not available"))
		return
	}

	// Support filtering by team_id or legacy world_id.
	teamID := r.URL.Query().Get("team_id")
	if teamID != "" {
		entries, err := ks.ListByTeam(r.Context(), teamID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
			return
		}
		if entries == nil {
			entries = []*store.Knowledge{}
		}
		attachKnowledgeAccess(r.Context(), ks, entries)
		writeJSON(w, http.StatusOK, entries)
		return
	}

	worldID := r.URL.Query().Get("world_id")
	entries, err := ks.List(r.Context(), worldID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	if entries == nil {
		entries = []*store.Knowledge{}
	}
	attachKnowledgeAccess(r.Context(), ks, entries)
	writeJSON(w, http.StatusOK, entries)
}

func attachKnowledgeAccess(ctx context.Context, ks store.KnowledgeStore, entries []*store.Knowledge) {
	for _, e := range entries {
		if e == nil {
			continue
		}
		acc, err := ks.ListAccess(ctx, e.ID)
		if err != nil {
			continue
		}
		e.Access = acc
	}
}

func (s *Server) getKnowledge(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ks := s.cp.KnowledgeStore()
	if ks == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("knowledge store not available"))
		return
	}

	id := r.PathValue("id")
	k, err := ks.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResp(err.Error()))
		return
	}

	access, _ := ks.ListAccess(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{
		"knowledge": k,
		"access":    access,
	})
}

func (s *Server) updateKnowledge(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ks := s.cp.KnowledgeStore()
	if ks == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("knowledge store not available"))
		return
	}

	id := r.PathValue("id")
	var body struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body: "+err.Error()))
		return
	}

	k, err := ks.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResp(err.Error()))
		return
	}

	if body.Title != "" {
		k.Title = body.Title
	}
	if body.Content != "" {
		k.Content = body.Content
	}

	if err := ks.Update(r.Context(), k); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}

	updated, _ := ks.Get(r.Context(), id)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) deleteKnowledge(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ks := s.cp.KnowledgeStore()
	if ks == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("knowledge store not available"))
		return
	}

	id := r.PathValue("id")
	if err := ks.Delete(r.Context(), id); err != nil {
		writeJSON(w, http.StatusNotFound, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// deleteKnowledgeByTeam (DELETE /api/knowledge?team_id=X) bulk-deletes all knowledge for a team.
func (s *Server) deleteKnowledgeByTeam(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ks := s.cp.KnowledgeStore()
	if ks == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("knowledge store not available"))
		return
	}

	teamID := r.URL.Query().Get("team_id")
	if teamID == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("team_id query parameter is required"))
		return
	}

	n, err := ks.DeleteByTeam(r.Context(), teamID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "count": n})
}

// transferKnowledgeOwner (POST /api/knowledge/{id}/transfer) changes owner_id.
func (s *Server) transferKnowledgeOwner(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ks := s.cp.KnowledgeStore()
	if ks == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("knowledge store not available"))
		return
	}

	id := r.PathValue("id")
	var body struct {
		OwnerID string `json:"owner_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body: "+err.Error()))
		return
	}
	if body.OwnerID == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("owner_id is required"))
		return
	}

	if err := ks.TransferOwner(r.Context(), id, body.OwnerID); err != nil {
		writeJSON(w, http.StatusNotFound, errorResp(err.Error()))
		return
	}

	updated, _ := ks.Get(r.Context(), id)
	writeJSON(w, http.StatusOK, updated)
}

// setKnowledgeAccess (PUT /api/knowledge/{id}/access) replaces the full access list.
func (s *Server) setKnowledgeAccess(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ks := s.cp.KnowledgeStore()
	if ks == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("knowledge store not available"))
		return
	}

	id := r.PathValue("id")
	var entries []store.KnowledgeAccess
	if err := json.NewDecoder(r.Body).Decode(&entries); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body: "+err.Error()))
		return
	}

	for _, e := range entries {
		if (e.AgentID != "") == (e.TeamID != "") {
			writeJSON(w, http.StatusBadRequest, errorResp("each entry must have exactly one of agent_id or team_id set"))
			return
		}
	}

	if err := ks.SetAccessList(r.Context(), id, entries); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}

	result, _ := ks.ListAccess(r.Context(), id)
	writeJSON(w, http.StatusOK, result)
}

// grantKnowledgeAccess (POST /api/knowledge/{id}/access) grants read or write to an agent or a team.
func (s *Server) grantKnowledgeAccess(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ks := s.cp.KnowledgeStore()
	if ks == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("knowledge store not available"))
		return
	}

	id := r.PathValue("id")
	var body struct {
		AgentID    string `json:"agent_id"`
		TeamID     string `json:"team_id"`
		Permission string `json:"permission"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body: "+err.Error()))
		return
	}
	if body.Permission == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("permission is required"))
		return
	}
	if (body.AgentID != "") == (body.TeamID != "") {
		writeJSON(w, http.StatusBadRequest, errorResp("exactly one of agent_id or team_id is required"))
		return
	}

	if err := ks.GrantAccess(r.Context(), id, body.AgentID, body.TeamID, body.Permission); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"status": "granted"})
}

// revokeKnowledgeAccess (DELETE /api/knowledge/{id}/access/{agent_id}) revokes access.
func (s *Server) revokeKnowledgeAccess(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ks := s.cp.KnowledgeStore()
	if ks == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("knowledge store not available"))
		return
	}

	knowledgeID := r.PathValue("id")
	agentID := r.PathValue("agent_id")

	var body struct {
		TeamID     string `json:"team_id"`
		Permission string `json:"permission"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	if body.TeamID != "" {
		if body.Permission == "" {
			writeJSON(w, http.StatusBadRequest, errorResp("permission is required when revoking by team_id"))
			return
		}
		if err := ks.RevokeAccess(r.Context(), knowledgeID, "", body.TeamID, body.Permission); err != nil {
			writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
		return
	}

	if agentID == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("agent_id path param or body team_id is required"))
		return
	}
	access, err := ks.ListAccess(r.Context(), knowledgeID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	for _, a := range access {
		if a.AgentID == agentID {
			_ = ks.RevokeAccess(r.Context(), knowledgeID, agentID, "", a.Permission)
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}
