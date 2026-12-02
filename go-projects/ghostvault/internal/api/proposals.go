package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/auth"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/extract"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/format"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type proposalOpRequest struct {
	Op            string `json:"op"`
	Path          string `json:"path"`
	ToPath        string `json:"to_path"`
	Content       string `json:"content"`
	Mime          string `json:"mime"`
	ContentFormat string `json:"content_format"`
}

type createProposalRequest struct {
	CollectionID string              `json:"collection_id"`
	AgentID      string              `json:"agent_id"`
	Ops          []proposalOpRequest `json:"ops"`
}

func (s *Server) handleCreateProposal(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	dialogID := strings.TrimSpace(chi.URLParam(r, "dialogID"))
	if dialogID == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "dialog_id is required")
		return
	}

	var req createProposalRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	cid, err := uuid.Parse(req.CollectionID)
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", "invalid collection_id")
		return
	}
	if len(req.Ops) == 0 {
		writeProblem(w, http.StatusBadRequest, "bad_request", "ops is required")
		return
	}
	if _, err := s.Store.GetCollection(r.Context(), tid, cid); err != nil {
		writeErr(w, err)
		return
	}

	var draftOps []store.DraftOpInput
	for _, op := range req.Ops {
		kind := store.DraftOpKind(strings.TrimSpace(op.Op))
		if kind != store.DraftOpCreate && kind != store.DraftOpUpdate && kind != store.DraftOpDelete && kind != store.DraftOpRename {
			writeProblem(w, http.StatusBadRequest, "bad_request", "invalid op: "+op.Op)
			return
		}
		if !validatePath(op.Path) {
			writeProblem(w, http.StatusBadRequest, "bad_path", op.Path)
			return
		}
		if kind == store.DraftOpRename {
			if strings.TrimSpace(op.ToPath) == "" {
				writeProblem(w, http.StatusBadRequest, "bad_request", "to_path is required for rename")
				return
			}
			if !validatePath(op.ToPath) {
				writeProblem(w, http.StatusBadRequest, "bad_path", op.ToPath)
				return
			}
			if op.Path == op.ToPath && op.Content == "" {
				writeProblem(w, http.StatusBadRequest, "bad_request", "rename requires a different to_path or new content")
				return
			}
		}
		if kind != store.DraftOpDelete {
			enc, err := s.Store.IsDocumentEncrypted(r.Context(), tid, cid, op.Path)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				writeErr(w, err)
				return
			}
			if enc && (kind == store.DraftOpCreate || kind == store.DraftOpUpdate || kind == store.DraftOpRename) {
				writeProblem(w, http.StatusConflict, "encrypted_document", "cannot propose edits on encrypted document")
				return
			}
		}

		in := store.DraftOpInput{Op: kind, Path: op.Path, ToPath: strings.TrimSpace(op.ToPath)}
		needsContent := kind == store.DraftOpCreate || kind == store.DraftOpUpdate || (kind == store.DraftOpRename && op.Content != "")
		if needsContent {
			data := []byte(op.Content)
			if len(data) > maxIngestBytes {
				writeProblem(w, http.StatusRequestEntityTooLarge, "too_large", "content exceeds limit")
				return
			}
			contentPath := op.Path
			if kind == store.DraftOpRename && op.ToPath != "" {
				contentPath = op.ToPath
			}
			mime := op.Mime
			if mime == "" {
				mime = "text/markdown"
			}
			cf, resolvedMIME, ferr := format.Resolve(mime, format.ExtensionFromPath(contentPath), op.ContentFormat)
			if ferr != nil {
				writeProblem(w, http.StatusBadRequest, "bad_request", ferr.Error())
				return
			}
			if !s.Index.Extract.Supports(resolvedMIME) {
				writeProblem(w, http.StatusUnsupportedMediaType, "unsupported_mime", resolvedMIME)
				return
			}
			rel, sha, size, err := s.Blob.Write(tid, data)
			if err != nil {
				writeErr(w, err)
				return
			}
			in.Content = data
			in.MimeType = resolvedMIME
			in.ContentFormat = string(cf)
			in.BlobPath = rel
			in.ContentSHA256 = sha
			in.SizeBytes = size
		}

		if kind == store.DraftOpUpdate || kind == store.DraftOpDelete || kind == store.DraftOpRename {
			doc, derr := s.Store.GetDocumentByPath(r.Context(), tid, cid, op.Path)
			if derr != nil {
				if errors.Is(derr, store.ErrNotFound) && kind == store.DraftOpUpdate {
					kind = store.DraftOpCreate
					in.Op = kind
				} else if errors.Is(derr, store.ErrNotFound) {
					writeProblem(w, http.StatusNotFound, "not_found", "path not found for "+string(kind))
					return
				} else {
					writeErr(w, derr)
					return
				}
			} else if doc.CurrentVersionID != nil {
				in.BaseVersionID = doc.CurrentVersionID
			}
		}
		draftOps = append(draftOps, in)
	}

	prop, ops, err := s.Store.CreateProposal(r.Context(), store.CreateProposalInput{
		TenantID:     tid,
		DialogID:     dialogID,
		AgentID:      req.AgentID,
		CollectionID: cid,
		Ops:          draftOps,
	})
	if err != nil {
		if errors.Is(err, store.ErrDraftLimitExceeded) {
			writeProblem(w, http.StatusConflict, "draft_limit", err.Error())
			return
		}
		writeErr(w, err)
		return
	}

	paths := make([]string, 0, len(ops))
	opTypes := make([]string, 0, len(ops))
	for _, o := range ops {
		paths = append(paths, o.Path)
		opTypes = append(opTypes, string(o.Op))
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"proposal":    prop,
		"ops":         ops,
		"paths":       paths,
		"op_types":    opTypes,
		"proposal_id": prop.ID,
	})
}

func (s *Server) handleListProposals(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	dialogID := strings.TrimSpace(chi.URLParam(r, "dialogID"))
	status := store.ProposalStatus(r.URL.Query().Get("status"))
	if status == "" {
		status = store.ProposalOpen
	}

	proposals, err := s.Store.ListProposals(r.Context(), tid, dialogID, status)
	if err != nil {
		writeErr(w, err)
		return
	}

	type enriched struct {
		*store.VaultProposal
		Ops []*store.VaultDraftOp `json:"ops"`
	}
	out := make([]enriched, 0, len(proposals))
	for _, p := range proposals {
		ops, err := s.Store.ListDraftOps(r.Context(), p.ID, store.DraftOpActive, store.DraftOpStale)
		if err != nil {
			writeErr(w, err)
			return
		}
		out = append(out, enriched{VaultProposal: p, Ops: ops})
	}
	writeJSON(w, http.StatusOK, map[string]any{"proposals": out})
}

func (s *Server) handleGetProposal(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	pid, err := uuid.Parse(chi.URLParam(r, "proposalID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	prop, err := s.Store.GetProposal(r.Context(), tid, pid)
	if err != nil {
		writeErr(w, err)
		return
	}
	ops, err := s.Store.ListDraftOps(r.Context(), pid)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proposal": prop, "ops": ops})
}

func (s *Server) handleGetDraftPath(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	pid, err := uuid.Parse(chi.URLParam(r, "proposalID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	path := proposalPathFromURL(r)
	if path == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "path is required")
		return
	}

	op, err := s.Store.GetDraftOpForCommit(r.Context(), tid, pid, path)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// Fall back to any op for diff/history view.
			ops, lerr := s.Store.ListDraftOps(r.Context(), pid)
			if lerr != nil {
				writeErr(w, lerr)
				return
			}
			for _, candidate := range ops {
				if candidate.Path == path {
					op = candidate
					err = nil
					break
				}
			}
		}
		if err != nil {
			writeErr(w, err)
			return
		}
	}

	var baseDoc any
	var baseVersion any
	if op.BaseVersionID != nil {
		if v, verr := s.Store.GetVersion(r.Context(), tid, *op.BaseVersionID); verr == nil {
			baseVersion = v
			if doc, derr := s.Store.GetDocumentByPath(r.Context(), tid, op.CollectionID, path); derr == nil {
				baseDoc = doc
			}
		}
	}

	mode := r.URL.Query().Get("content")
	switch mode {
	case "raw":
		if op.BlobPath == nil {
			writeJSON(w, http.StatusOK, map[string]any{"op": op, "document": baseDoc, "version": baseVersion})
			return
		}
		data, err := s.Blob.Read(*op.BlobPath)
		if err != nil {
			writeErr(w, err)
			return
		}
		w.Header().Set("Content-Type", derefStr(op.MimeType, "text/plain"))
		_, _ = w.Write(data)
	case "text":
		if op.BlobPath == nil {
			writeJSON(w, http.StatusOK, map[string]any{"op": op, "text": "", "document": baseDoc, "version": baseVersion})
			return
		}
		data, err := s.Blob.Read(*op.BlobPath)
		if err != nil {
			writeErr(w, err)
			return
		}
		mime := derefStr(op.MimeType, "text/plain")
		res, err := s.Index.Extract.Extract(data, mime)
		if err != nil && !errors.Is(err, extract.ErrUnsupportedMime) {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"op":       op,
			"text":     res.Text,
			"language": res.Language,
			"document": baseDoc,
			"version":  baseVersion,
		})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"op": op, "document": baseDoc, "version": baseVersion})
	}
}

// handleProposalPathPost dispatches POST .../paths/{*path}/commit|discard.
// chi only allows '*' as the final route segment, so commit/discard are
// suffixes on the captured wildcard path.
func (s *Server) handleProposalPathPost(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(chi.URLParam(r, "*"), "/")
	switch {
	case strings.HasSuffix(p, "/commit"):
		s.handleCommitDraftPath(w, r)
	case strings.HasSuffix(p, "/discard"):
		s.handleDiscardDraftPath(w, r)
	case strings.HasSuffix(p, "/undo"):
		s.handleUndoDraftPath(w, r)
	default:
		writeProblem(w, http.StatusBadRequest, "bad_request", "path must end with /commit, /discard or /undo")
	}
}

// handleUndoDraftPath reverses a previously committed draft op for a path,
// provided the document has not been changed since (guarded by the committed
// content SHA). Only create/update ops are reversible in this version; delete
// and rename return 409 undo_unsupported.
func (s *Server) handleUndoDraftPath(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	pid, err := uuid.Parse(chi.URLParam(r, "proposalID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	path := proposalActionPathFromURL(r, "/undo")
	if path == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "path is required")
		return
	}

	op, err := s.Store.GetCommittedDraftOp(r.Context(), tid, pid, path)
	if err != nil {
		writeErr(w, err)
		return
	}
	if op.ContentSHA256 == nil {
		writeProblem(w, http.StatusConflict, "undo_unsupported", "op has no committed content to undo")
		return
	}

	switch op.Op {
	case store.DraftOpUpdate:
		if op.BaseVersionID == nil {
			writeProblem(w, http.StatusConflict, "undo_unsupported", "update op is missing a base version to restore")
			return
		}
		err = s.Store.UndoCommittedUpdate(r.Context(), tid, op.CollectionID, path, *op.ContentSHA256, *op.BaseVersionID, op.CreatedAt)
	case store.DraftOpCreate:
		err = s.Store.UndoCommittedCreate(r.Context(), tid, op.CollectionID, path, *op.ContentSHA256, op.CreatedAt)
	default:
		writeProblem(w, http.StatusConflict, "undo_unsupported", "undo is only supported for create and update edits")
		return
	}
	if err != nil {
		if errors.Is(err, store.ErrUndoConflict) {
			writeProblem(w, http.StatusConflict, "edited_again", "this file was changed after approval; undo is no longer available")
			return
		}
		writeErr(w, err)
		return
	}

	// Retire the op so it cannot be undone twice. The SHA guard already blocks a
	// second undo, but marking it terminal makes the intent explicit. We reuse
	// the existing 'discarded' status (the proposed edit is no longer in effect)
	// to avoid a new enum value / migration.
	_ = s.Store.MarkDraftOpStatus(r.Context(), op.ID, store.DraftOpDiscarded)
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "op": op.Op, "status": "undone"})
}

func (s *Server) handleCommitDraftPath(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	pid, err := uuid.Parse(chi.URLParam(r, "proposalID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	path := proposalActionPathFromURL(r, "/commit")
	if path == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "path is required")
		return
	}

	op, err := s.Store.GetDraftOpForCommit(r.Context(), tid, pid, path)
	if err != nil {
		writeErr(w, err)
		return
	}
	if op.Status == store.DraftOpStale {
		writeProblem(w, http.StatusConflict, "stale_draft", "draft is stale after manual save; discard and re-propose")
		return
	}

	res, err := s.commitDraftOp(r, tid, op)
	if err != nil {
		writeErr(w, err)
		return
	}
	_ = s.Store.MarkDraftOpStatus(r.Context(), op.ID, store.DraftOpCommitted)
	_ = s.Store.CloseProposalIfDone(r.Context(), pid)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCommitAllDrafts(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	pid, err := uuid.Parse(chi.URLParam(r, "proposalID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	ops, err := s.Store.ListDraftOps(r.Context(), pid, store.DraftOpActive)
	if err != nil {
		writeErr(w, err)
		return
	}
	results := make([]map[string]any, 0, len(ops))
	for _, op := range ops {
		res, cerr := s.commitDraftOp(r, tid, op)
		if cerr != nil {
			writeProblem(w, http.StatusConflict, "commit_failed", cerr.Error())
			return
		}
		_ = s.Store.MarkDraftOpStatus(r.Context(), op.ID, store.DraftOpCommitted)
		results = append(results, res)
	}
	_ = s.Store.CloseProposalIfDone(r.Context(), pid)
	writeJSON(w, http.StatusOK, map[string]any{"committed": results})
}

func (s *Server) handleDiscardDraftPath(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	pid, err := uuid.Parse(chi.URLParam(r, "proposalID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	path := proposalActionPathFromURL(r, "/discard")
	if path == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "path is required")
		return
	}
	if err := s.Store.DiscardDraftOp(r.Context(), tid, pid, path); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDiscardProposal(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	pid, err := uuid.Parse(chi.URLParam(r, "proposalID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.Store.DiscardProposal(r.Context(), tid, pid); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) commitDraftOp(r *http.Request, tid uuid.UUID, op *store.VaultDraftOp) (map[string]any, error) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p == nil || p.UserID == uuid.Nil {
		return nil, store.ErrNotFound
	}
	t, err := s.Store.GetTenant(r.Context(), tid)
	if err != nil {
		return nil, err
	}

	switch op.Op {
	case store.DraftOpDelete:
		doc, err := s.Store.GetDocumentByPath(r.Context(), tid, op.CollectionID, op.Path)
		if err != nil {
			return nil, err
		}
		if err := s.Store.SoftDeleteDocument(r.Context(), tid, doc.ID); err != nil {
			return nil, err
		}
		return map[string]any{"path": op.Path, "op": "delete", "status": "deleted"}, nil
	case store.DraftOpRename:
		if op.ToPath == nil || strings.TrimSpace(*op.ToPath) == "" {
			return nil, fmt.Errorf("rename missing to_path")
		}
		toPath := strings.TrimSpace(*op.ToPath)
		result := map[string]any{"path": op.Path, "to_path": toPath, "op": "rename"}
		if op.Path != toPath {
			org, merr := s.Store.BulkMoveDocumentPaths(r.Context(), tid, op.CollectionID, []store.PathMove{
				{From: op.Path, To: toPath},
			})
			if merr != nil {
				return nil, merr
			}
			result["reindex_pending"] = org.ReindexPending
			result["moves"] = org.Moves
		}
		if op.BlobPath != nil && op.ContentSHA256 != nil && op.SizeBytes != nil {
			res, uerr := s.Store.UpsertDocumentVersion(r.Context(), store.CreateVersionInput{
				TenantID:      tid,
				CollectionID:  op.CollectionID,
				Path:          toPath,
				ContentSHA256: *op.ContentSHA256,
				SizeBytes:     *op.SizeBytes,
				MimeType:      derefStr(op.MimeType, "text/markdown"),
				ContentFormat: derefStr(op.ContentFormat, "markdown"),
				BlobPath:      *op.BlobPath,
				CreatedBy:     p.UserID,
				QuotaBytes:    t.QuotaBytes,
			})
			if uerr != nil {
				return nil, uerr
			}
			status := res.Version.Status
			if r.URL.Query().Get("wait") == "true" {
				if st, werr := s.Index.Wait(r.Context(), res.Version.ID, s.Cfg.Worker.WaitTimeout); werr == nil {
					status = st
				}
			}
			result["document"] = res.Document
			result["version"] = res.Version
			result["created"] = res.Created
			result["status"] = status
		} else {
			result["status"] = "renamed"
		}
		return result, nil
	default:
		if op.BlobPath == nil || op.ContentSHA256 == nil || op.SizeBytes == nil {
			return nil, store.ErrNotFound
		}
		res, err := s.Store.UpsertDocumentVersion(r.Context(), store.CreateVersionInput{
			TenantID:      tid,
			CollectionID:  op.CollectionID,
			Path:          op.Path,
			ContentSHA256: *op.ContentSHA256,
			SizeBytes:     *op.SizeBytes,
			MimeType:      derefStr(op.MimeType, "text/markdown"),
			ContentFormat: derefStr(op.ContentFormat, "markdown"),
			BlobPath:      *op.BlobPath,
			CreatedBy:     p.UserID,
			QuotaBytes:    t.QuotaBytes,
		})
		if err != nil {
			return nil, err
		}
		status := res.Version.Status
		if r.URL.Query().Get("wait") == "true" {
			if st, werr := s.Index.Wait(r.Context(), res.Version.ID, s.Cfg.Worker.WaitTimeout); werr == nil {
				status = st
			}
		}
		return map[string]any{
			"path":     op.Path,
			"op":       op.Op,
			"document": res.Document,
			"version":  res.Version,
			"created":  res.Created,
			"status":   status,
		}, nil
	}
}

func proposalPathFromURL(r *http.Request) string {
	p := chi.URLParam(r, "*")
	p = strings.TrimPrefix(p, "/")
	for _, suffix := range []string{"/commit", "/discard", "/undo"} {
		p = strings.TrimSuffix(p, suffix)
	}
	return p
}

func proposalActionPathFromURL(r *http.Request, suffix string) string {
	p := chi.URLParam(r, "*")
	p = strings.TrimPrefix(p, "/")
	if !strings.HasSuffix(p, suffix) {
		return ""
	}
	return strings.TrimSuffix(p, suffix)
}

func derefStr(p *string, fallback string) string {
	if p != nil && *p != "" {
		return *p
	}
	return fallback
}

// handleReadActiveDraft returns the active staged draft for a dialog path (agent read_draft).
func (s *Server) handleReadActiveDraft(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	dialogID := strings.TrimSpace(chi.URLParam(r, "dialogID"))
	cid, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	path := docPathFromURL(r)
	op, err := s.Store.GetActiveDraftOp(r.Context(), tid, dialogID, path, cid)
	if err != nil {
		writeErr(w, err)
		return
	}
	mode := r.URL.Query().Get("content")
	if mode == "raw" && op.BlobPath != nil {
		data, rerr := s.Blob.Read(*op.BlobPath)
		if rerr != nil {
			writeErr(w, rerr)
			return
		}
		w.Header().Set("Content-Type", derefStr(op.MimeType, "text/plain"))
		_, _ = w.Write(data)
		return
	}
	if mode == "text" && op.BlobPath != nil {
		data, rerr := s.Blob.Read(*op.BlobPath)
		if rerr != nil {
			writeErr(w, rerr)
			return
		}
		res, xerr := s.Index.Extract.Extract(data, derefStr(op.MimeType, "text/plain"))
		if xerr != nil && !errors.Is(xerr, extract.ErrUnsupportedMime) {
			writeErr(w, xerr)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"op": op, "text": res.Text, "language": res.Language})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"op": op})
}
