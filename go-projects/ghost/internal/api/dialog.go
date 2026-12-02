package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialog"
)

// Dialog REST surface lives on the same /api/agents/{id}/... mux as the
// existing handlers and reuses session-token auth via the same middleware
// chain (sessions are validated at the WS / session creation paths; this
// REST surface is admin-API-key-gated like everything under /api).
//
// See docs/dialog-api.md.

type dialogEntryDTO struct {
	ID                   string      `json:"id"`
	Kind                 dialog.Kind `json:"kind"`
	Source               string      `json:"source"`
	Title                string      `json:"title"`
	CreatedAt            time.Time   `json:"created_at"`
	UpdatedAt            time.Time   `json:"updated_at"`
	ExpiresAt            time.Time   `json:"expires_at"`
	TurnCount            int         `json:"turn_count"`
	Mode                 string      `json:"mode"`
	ConsolidatedMemoryID string      `json:"consolidated_memory_id,omitempty"`
}

func toDTO(e *dialog.Entry) dialogEntryDTO {
	return dialogEntryDTO{
		ID:                   e.ID,
		Kind:                 e.Kind,
		Source:               e.Source,
		Title:                e.Title,
		CreatedAt:            e.CreatedAt,
		UpdatedAt:            e.UpdatedAt,
		ExpiresAt:            e.ExpiresAt,
		TurnCount:            e.TurnCount,
		Mode:                 dialog.EffectiveMode(e.Mode),
		ConsolidatedMemoryID: e.ConsolidatedMemoryID,
	}
}

func (s *Server) listDialogs(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	ix := s.cp.DialogIndex(id)
	if ix == nil {
		// A nil index has two very different meanings. If the agent isn't in
		// the in-memory map at all (idle-evicted, or the client listed dialogs
		// before the session request lazily restored it), warm it the same way
		// createSession does and re-resolve — this is the cold-start race that
		// otherwise surfaces as "no dialogs after relogin". If the agent is
		// present but the index is still nil, dialogs are genuinely disabled
		// for it and an empty list is the correct answer — unless config.md
		// now has dialog_context (boot used an empty snapshot).
		if _, loaded := s.cp.GetAgent(id); !loaded {
			if !s.cp.RestoreAgent(r.Context(), id) {
				writeJSON(w, http.StatusServiceUnavailable, errorResp("dialog: agent not loaded"))
				return
			}
		}
		s.cp.EnsureDialogWiring(id)
		ix = s.cp.DialogIndex(id)
	}
	if ix == nil {
		writeJSON(w, http.StatusOK, map[string]any{"dialogs": []dialogEntryDTO{}})
		return
	}
	entries := ix.List(time.Now())
	out := make([]dialogEntryDTO, 0, len(entries))
	for _, e := range entries {
		out = append(out, toDTO(e))
	}
	writeJSON(w, http.StatusOK, map[string]any{"dialogs": out})
}

func (s *Server) createDialog(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	binder := s.cp.DialogBinder(id)
	if binder == nil {
		// Same cold-agent race as listDialogs: REST may land on a replica that
		// has not loaded the agent yet (or the agent was idle-evicted). Warm it
		// before treating a nil binder as "dialogs disabled".
		if _, loaded := s.cp.GetAgent(id); !loaded {
			if !s.cp.RestoreAgent(r.Context(), id) {
				writeJSON(w, http.StatusServiceUnavailable, errorResp("dialog: agent not loaded"))
				return
			}
		}
		s.cp.EnsureDialogWiring(id)
		binder = s.cp.DialogBinder(id)
	}
	if binder == nil {
		writeJSON(w, http.StatusNotFound, errorResp("dialog: agent not found or dialogs disabled"))
		return
	}
	var req struct {
		Title string `json:"title,omitempty"`
		Mode  string `json:"mode,omitempty"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	mode, ok := parseDialogMode(req.Mode)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResp("mode must be note or chat"))
		return
	}
	// Source "rest" so explicit creates do not collide with WS session keys.
	entry, err := binder.CreateExplicit("rest", "", strings.TrimSpace(req.Title), mode)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusCreated, toDTO(entry))
}

func (s *Server) getDialog(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	dialogID := r.PathValue("dialog_id")
	ix := s.cp.DialogIndex(id)
	if ix == nil {
		writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
		return
	}
	entry, err := ix.FindByIDAndKind(dialogID, dialog.KindUser)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResp("dialog not found"))
		return
	}
	resp := map[string]any{"dialog": toDTO(entry)}
	// hydrate=full returns the full set of turns in order. Default returns
	// only the metadata so the UI can lazy-load.
	if r.URL.Query().Get("hydrate") == "full" {
		writer := s.cp.DialogWriter(id)
		if writer != nil && writer.Configured() {
			turns := make([]map[string]any, 0, entry.TurnCount)
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			defer cancel()
			for n := 1; n <= entry.TurnCount; n++ {
				body, err := writer.ReadTurn(ctx, dialogID, n)
				if err != nil {
					continue
				}
				turns = append(turns, map[string]any{"turn": n, "body": body})
			}
			resp["turns"] = turns
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) searchDialogs(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	id := r.PathValue("id")
	writer := s.cp.DialogWriter(id)
	if writer == nil || !writer.Configured() {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("dialog: vault not configured for agent"))
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("q is required"))
		return
	}
	k := 10
	if v := r.URL.Query().Get("k"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			k = n
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	// Remote-admin and user turns share the collection. Ask Vault for enough
	// candidates to survive kind filtering below; otherwise admin hits can consume
	// the requested top-k and make valid user results disappear.
	candidateK := k
	if ix := s.cp.DialogIndex(id); ix != nil && ix.SearchCandidateCount() > candidateK {
		candidateK = ix.SearchCandidateCount()
	}
	out, err := writer.Search(ctx, q, candidateK)
	if err != nil {
		if errors.Is(err, dialog.ErrNotConfigured) {
			writeJSON(w, http.StatusServiceUnavailable, errorResp(err.Error()))
			return
		}
		writeJSON(w, http.StatusBadGateway, errorResp(err.Error()))
		return
	}
	// Join hits back to dialog ids by parsing the document path
	// user_dialog/{dialog_id}/turn-NNNN.md.
	type hitOut struct {
		DialogID string  `json:"dialog_id"`
		Path     string  `json:"path"`
		Text     string  `json:"text"`
		Score    float64 `json:"score"`
	}
	hits, _ := out["hits"].([]any)
	rendered := make([]hitOut, 0, len(hits))
	for _, raw := range hits {
		m, _ := raw.(map[string]any)
		path, _ := m["Path"].(string)
		if path == "" {
			path, _ = m["path"].(string)
		}
		text, _ := m["Text"].(string)
		if text == "" {
			text, _ = m["text"].(string)
		}
		score, _ := m["Score"].(float64)
		if score == 0 {
			score, _ = m["score"].(float64)
		}
		segs := strings.Split(path, "/")
		var did string
		if len(segs) >= 3 && segs[0] == dialog.CollectionName {
			did = segs[1]
		}
		ix := s.cp.DialogIndex(id)
		if ix == nil || did == "" {
			continue
		}
		if _, err := ix.FindByIDAndKind(did, dialog.KindUser); err != nil {
			continue
		}
		rendered = append(rendered, hitOut{DialogID: did, Path: path, Text: text, Score: score})
		if len(rendered) == k {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hits": rendered})
}

func (s *Server) patchDialog(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("id")
	dialogID := r.PathValue("dialog_id")
	ix := s.cp.DialogIndex(agentID)
	if ix == nil {
		writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
		return
	}
	var req struct {
		Title *string `json:"title"`
		Mode  *string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid json"))
		return
	}
	if req.Title == nil && req.Mode == nil {
		writeJSON(w, http.StatusBadRequest, errorResp("title or mode is required"))
		return
	}
	var title string
	if req.Title != nil {
		title = strings.TrimSpace(*req.Title)
		if title == "" {
			writeJSON(w, http.StatusBadRequest, errorResp("title is required"))
			return
		}
	}
	var mode string
	if req.Mode != nil {
		parsed, ok := parseDialogMode(*req.Mode)
		if !ok || strings.TrimSpace(*req.Mode) == "" {
			writeJSON(w, http.StatusBadRequest, errorResp("mode must be note or chat"))
			return
		}
		mode = parsed
	}
	if _, err := ix.FindByIDAndKind(dialogID, dialog.KindUser); err != nil {
		writeJSON(w, http.StatusNotFound, errorResp("dialog not found"))
		return
	}
	now := time.Now()
	if mode != "" {
		if err := ix.UpdateMode(dialogID, mode, now); err != nil {
			if errors.Is(err, dialog.ErrModeLocked) {
				writeJSON(w, http.StatusConflict, errorResp("mode cannot change after the first turn"))
				return
			}
			if errors.Is(err, dialog.ErrNotFound) {
				writeJSON(w, http.StatusNotFound, errorResp("dialog not found"))
				return
			}
			writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
			return
		}
	}
	if title != "" {
		if err := ix.UpdateTitle(dialogID, title, now); err != nil {
			if errors.Is(err, dialog.ErrNotFound) {
				writeJSON(w, http.StatusNotFound, errorResp("dialog not found"))
				return
			}
			writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
			return
		}
	}
	entry, err := ix.FindByIDAndKind(dialogID, dialog.KindUser)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResp("dialog not found"))
		return
	}
	writeJSON(w, http.StatusOK, toDTO(entry))
}

// parseDialogMode accepts an omitted/empty mode as note. Anything other than
// note or chat is rejected so a typo cannot silently create a note dialog.
func parseDialogMode(mode string) (string, bool) {
	switch strings.TrimSpace(mode) {
	case "", dialog.ModeNote:
		return dialog.ModeNote, true
	case dialog.ModeChat:
		return dialog.ModeChat, true
	default:
		return "", false
	}
}

func (s *Server) deleteDialog(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("id")
	dialogID := r.PathValue("dialog_id")
	ix := s.cp.DialogIndex(agentID)
	if ix == nil {
		writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
		return
	}
	entry, err := ix.FindByIDAndKind(dialogID, dialog.KindUser)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResp("dialog not found"))
		return
	}
	// PurgeDialog already treats "nothing to purge" (missing collection /
	// all 404s) as success. Any remaining error is a real vault failure:
	// keep the index entry so the client can retry (and so we still know
	// which turn files to delete). Use 500 not 502 — Cloudflare rewrites
	// origin 502 bodies into opaque HTML error pages.
	writer := s.cp.DialogWriter(agentID)
	if writer != nil && writer.Configured() {
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		if err := writer.PurgeDialog(ctx, dialogID, entry.TurnCount); err != nil {
			slog.Warn("dialog: vault purge on delete", "agent_id", agentID, "dialog_id", dialogID, "error", err)
			writeJSON(w, http.StatusInternalServerError, errorResp("dialog: vault purge failed: "+err.Error()))
			return
		}
	}
	if err := ix.Remove(dialogID); err != nil {
		if errors.Is(err, dialog.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, errorResp("dialog not found"))
			return
		}
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
