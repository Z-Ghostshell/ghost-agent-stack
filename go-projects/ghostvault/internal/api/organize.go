package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/auth"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type organizeMoveReq struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type organizeRequest struct {
	Moves []organizeMoveReq `json:"moves"`
}

type renamePrefixRequest struct {
	FromPrefix string `json:"from_prefix"`
	ToPrefix   string `json:"to_prefix"`
}

type organizeConflictProblem struct {
	Problem
	Conflicts []store.OrganizeConflict `json:"conflicts"`
}

func writeOrganizeConflict(w http.ResponseWriter, conflicts []store.OrganizeConflict) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusConflict)
	_ = json.NewEncoder(w).Encode(organizeConflictProblem{
		Problem: Problem{
			Title:  "conflict",
			Status: http.StatusConflict,
			Detail: "one or more paths conflict",
		},
		Conflicts: conflicts,
	})
}

func writeRenamePrefixResult(w http.ResponseWriter, result *store.OrganizeResult) {
	moves := make([]organizeMoveReq, 0, len(result.Moves))
	for _, move := range result.Moves {
		moves = append(moves, organizeMoveReq{From: move.From, To: move.To})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"applied":         result.Applied,
		"moves":           moves,
		"reindex_pending": result.ReindexPending,
	})
}

func (s *Server) handleRenamePrefix(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	cid, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if _, err := s.Store.GetCollection(r.Context(), tid, cid); err != nil {
		writeErr(w, err)
		return
	}

	var body renamePrefixRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if !validatePath(body.FromPrefix) || !validatePath(body.ToPrefix) {
		writeProblem(w, http.StatusBadRequest, "bad_path", "prefix must be POSIX, no leading slash, no '..'")
		return
	}

	result, err := s.Store.RenameDocumentPathPrefix(r.Context(), tid, cid, body.FromPrefix, body.ToPrefix)
	if err != nil {
		var ce *store.OrganizeConflictError
		if errors.As(err, &ce) {
			writeOrganizeConflict(w, ce.Conflicts)
			return
		}
		writeErr(w, err)
		return
	}

	p, _ := auth.PrincipalFrom(r.Context())
	var uid *uuid.UUID
	if p != nil {
		u := p.UserID
		uid = &u
	}
	s.Store.AuditEvent(r.Context(), &tid, uid, "collection.rename_prefix", cid.String(), map[string]any{
		"from_prefix": body.FromPrefix,
		"to_prefix":   body.ToPrefix,
		"applied":     result.Applied,
	})
	writeRenamePrefixResult(w, result)
}

func (s *Server) handleOrganize(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	cid, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if _, err := s.Store.GetCollection(r.Context(), tid, cid); err != nil {
		writeErr(w, err)
		return
	}

	var body organizeRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if len(body.Moves) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"applied": 0, "moves": []any{}, "reindex_pending": 0})
		return
	}

	moves := make([]store.PathMove, 0, len(body.Moves))
	for _, m := range body.Moves {
		if !validatePath(m.From) || !validatePath(m.To) {
			writeProblem(w, http.StatusBadRequest, "bad_path", "path must be POSIX, no leading slash, no '..'")
			return
		}
		moves = append(moves, store.PathMove{From: m.From, To: m.To})
	}

	existingPaths, err := s.Store.ListActiveDocumentPaths(r.Context(), tid, cid)
	if err != nil {
		writeErr(w, err)
		return
	}
	if conflicts := store.ValidateOrganizeMoves(moves, existingPaths); len(conflicts) > 0 {
		writeOrganizeConflict(w, conflicts)
		return
	}

	dryRun := r.URL.Query().Get("dry_run") == "true"
	if dryRun {
		froms := make([]string, 0, len(moves))
		for _, m := range moves {
			if m.From != m.To {
				froms = append(froms, m.From)
			}
		}
		cur, err := s.Store.MoveIndexInfoForPaths(r.Context(), tid, cid, froms)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"applied":         0,
			"moves":           body.Moves,
			"reindex_pending": countReindexPending(moves, cur),
			"dry_run":         true,
		})
		return
	}

	result, err := s.Store.BulkMoveDocumentPaths(r.Context(), tid, cid, moves)
	if err != nil {
		var ce *store.OrganizeConflictError
		if errors.As(err, &ce) {
			writeOrganizeConflict(w, ce.Conflicts)
			return
		}
		writeErr(w, err)
		return
	}

	p, _ := auth.PrincipalFrom(r.Context())
	var uid *uuid.UUID
	if p != nil {
		u := p.UserID
		uid = &u
	}
	s.Store.AuditEvent(r.Context(), &tid, uid, "collection.organize", cid.String(), map[string]any{
		"applied": result.Applied,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"applied":         result.Applied,
		"moves":           result.Moves,
		"reindex_pending": result.ReindexPending,
	})
}

// countReindexPending estimates the dry-run reindex count using the same
// predicate the apply path uses, so the two cannot drift.
func countReindexPending(moves []store.PathMove, cur map[string]store.MoveIndexInfo) int {
	n := 0
	for _, m := range moves {
		if m.From == m.To {
			continue
		}
		if store.PlanMoveReindex(m.From, m.To, cur[m.From]).Reindex {
			n++
		}
	}
	return n
}
