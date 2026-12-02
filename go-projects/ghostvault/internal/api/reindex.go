package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type reindexRequest struct {
	CollectionID *string `json:"collection_id,omitempty"`
	Scope        string  `json:"scope,omitempty"` // "failed" (default) or "all"
}

func (s *Server) handleReindex(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	var req reindexRequest
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	}

	scope := store.ReindexScope(req.Scope)
	if scope == "" {
		scope = store.ReindexScopeFailed
	}
	if scope != store.ReindexScopeFailed && scope != store.ReindexScopeAll {
		writeProblem(w, http.StatusBadRequest, "bad_request", "scope must be \"failed\" or \"all\"")
		return
	}

	var collectionID *uuid.UUID
	if req.CollectionID != nil && *req.CollectionID != "" {
		id, err := uuid.Parse(*req.CollectionID)
		if err != nil {
			writeProblem(w, http.StatusBadRequest, "bad_request", "invalid collection_id")
			return
		}
		if _, err := s.Store.GetCollection(r.Context(), tid, id); err != nil {
			writeErr(w, err)
			return
		}
		collectionID = &id
	}

	result, err := s.Store.EnqueueReindex(r.Context(), tid, collectionID, scope)
	if err != nil {
		writeErr(w, err)
		return
	}

	out := map[string]any{
		"enqueued": result.Enqueued,
		"scope":    string(result.Scope),
	}
	if result.CollectionID != nil {
		out["collection_id"] = result.CollectionID.String()
	}
	writeJSON(w, http.StatusOK, out)
}
