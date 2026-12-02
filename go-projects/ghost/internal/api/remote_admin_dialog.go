package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialog"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func (s *Server) requireRemoteAdmin(w http.ResponseWriter, r *http.Request) bool {
	if s.adminAPIKey == "" || !adminKeyMatches(r, s.adminAPIKey) {
		writeJSON(w, http.StatusUnauthorized, errorResp("unauthorized"))
		return false
	}
	return true
}

func (s *Server) remoteAdminDialogComponents(w http.ResponseWriter, r *http.Request) (*dialog.Index, *dialog.Binder, bool) {
	if !s.requireRemoteAdmin(w, r) {
		return nil, nil, false
	}
	agentID := r.PathValue("id")
	ix := s.cp.DialogIndex(agentID)
	binder := s.cp.DialogBinder(agentID)
	if ix == nil || binder == nil {
		if _, loaded := s.cp.GetAgent(agentID); !loaded && s.cp.RestoreAgent(r.Context(), agentID) {
			ix = s.cp.DialogIndex(agentID)
			binder = s.cp.DialogBinder(agentID)
		}
	}
	if ix == nil || binder == nil {
		s.cp.EnsureDialogWiring(agentID)
		ix = s.cp.DialogIndex(agentID)
		binder = s.cp.DialogBinder(agentID)
	}
	if ix == nil || binder == nil {
		writeJSON(w, http.StatusNotFound, errorResp("dialog: agent not found or dialogs disabled"))
		return nil, nil, false
	}
	return ix, binder, true
}

func (s *Server) createRemoteAdminDialog(w http.ResponseWriter, r *http.Request) {
	_, binder, ok := s.remoteAdminDialogComponents(w, r)
	if !ok {
		return
	}
	var req struct {
		Title string `json:"title,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid json"))
		return
	}
	entry, err := binder.CreateExplicitKind(dialog.KindRemoteAdmin, dialog.SourceRemoteAdmin, "", strings.TrimSpace(req.Title), "")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusCreated, toDTO(entry))
}

func (s *Server) listRemoteAdminDialogs(w http.ResponseWriter, r *http.Request) {
	ix, _, ok := s.remoteAdminDialogComponents(w, r)
	if !ok {
		return
	}
	entries := ix.ListByKind(dialog.KindRemoteAdmin, time.Now())
	out := make([]dialogEntryDTO, 0, len(entries))
	for _, entry := range entries {
		out = append(out, toDTO(entry))
	}
	writeJSON(w, http.StatusOK, map[string]any{"dialogs": out})
}

func (s *Server) getRemoteAdminDialog(w http.ResponseWriter, r *http.Request) {
	ix, _, ok := s.remoteAdminDialogComponents(w, r)
	if !ok {
		return
	}
	entry, err := ix.FindByIDAndKind(r.PathValue("dialog_id"), dialog.KindRemoteAdmin)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResp("dialog not found"))
		return
	}
	resp := map[string]any{"dialog": toDTO(entry)}
	if r.URL.Query().Get("hydrate") == "full" {
		resp["turns"] = s.hydrateDialogTurnBodies(r.Context(), r.PathValue("id"), entry)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) hydrateDialogTurnBodies(ctx context.Context, agentID string, entry *dialog.Entry) []map[string]any {
	turns := make([]map[string]any, 0, entry.TurnCount)
	writer := s.cp.DialogWriter(agentID)
	if writer == nil || !writer.Configured() {
		return turns
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for n := 1; n <= entry.TurnCount; n++ {
		body, err := writer.ReadTurn(ctx, entry.ID, n)
		if err == nil {
			turns = append(turns, map[string]any{"turn": n, "body": body})
		}
	}
	return turns
}

func (s *Server) listRemoteDialDialogs(w http.ResponseWriter, r *http.Request) {
	ix, _, ok := s.remoteAdminDialogComponents(w, r)
	if !ok {
		return
	}
	entries := ix.ListByKinds(time.Now(), dialog.KindUser, dialog.KindRemoteAdmin)
	out := make([]dialogEntryDTO, 0, len(entries))
	for _, entry := range entries {
		if entry.TurnCount > 0 {
			out = append(out, toDTO(entry))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"dialogs": out})
}

func (s *Server) getRemoteDialDialog(w http.ResponseWriter, r *http.Request) {
	ix, _, ok := s.remoteAdminDialogComponents(w, r)
	if !ok {
		return
	}
	entry, err := ix.FindByID(r.PathValue("dialog_id"))
	if err != nil || entry.Expired(time.Now()) || (entry.Kind != dialog.KindUser && entry.Kind != dialog.KindRemoteAdmin) {
		writeJSON(w, http.StatusNotFound, errorResp("dialog not found"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dialog": toDTO(entry),
		"turns":  s.hydrateStructuredDialogTurns(r.Context(), r.PathValue("id"), entry),
	})
}

func (s *Server) hydrateStructuredDialogTurns(ctx context.Context, agentID string, entry *dialog.Entry) []dialog.PersistedTurn {
	turns := make([]dialog.PersistedTurn, 0, entry.TurnCount)
	writer := s.cp.DialogWriter(agentID)
	if writer == nil || !writer.Configured() {
		return turns
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for n := 1; n <= entry.TurnCount; n++ {
		body, err := writer.ReadTurn(ctx, entry.ID, n)
		if err != nil {
			continue
		}
		turn, err := dialog.ParseTurnMarkdown(body)
		if err != nil || turn.Turn != n {
			continue
		}
		turns = append(turns, turn)
	}
	return turns
}

func (s *Server) createRemoteDialDialog(w http.ResponseWriter, r *http.Request) {
	_, binder, ok := s.remoteAdminDialogComponents(w, r)
	if !ok {
		return
	}
	entry, err := binder.CreateExplicitKind(dialog.KindRemoteAdmin, dialog.SourceRemoteAdmin, "", "Remote Dial", "")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusCreated, toDTO(entry))
}

type remoteAdminDialogLock struct {
	gate chan struct{}
	refs int
}

func (s *Server) acquireRemoteAdminDialog(ctx context.Context, key string) (func(), bool) {
	s.remoteAdminDialogLocksMu.Lock()
	lock := s.remoteAdminDialogLocks[key]
	if lock == nil {
		lock = &remoteAdminDialogLock{gate: make(chan struct{}, 1)}
		lock.gate <- struct{}{}
		s.remoteAdminDialogLocks[key] = lock
	}
	lock.refs++
	s.remoteAdminDialogLocksMu.Unlock()

	select {
	case <-lock.gate:
		return func() {
			lock.gate <- struct{}{}
			s.remoteAdminDialogLocksMu.Lock()
			lock.refs--
			if lock.refs == 0 {
				delete(s.remoteAdminDialogLocks, key)
			}
			s.remoteAdminDialogLocksMu.Unlock()
		}, true
	case <-ctx.Done():
		s.remoteAdminDialogLocksMu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(s.remoteAdminDialogLocks, key)
		}
		s.remoteAdminDialogLocksMu.Unlock()
		return nil, false
	}
}

func (s *Server) messageRemoteAdminDialog(w http.ResponseWriter, r *http.Request) {
	s.sendRemoteAdminDialogMessage(w, r)
}

func (s *Server) messageRemoteDialDialog(w http.ResponseWriter, r *http.Request) {
	s.sendRemoteAdminDialogMessage(w, r)
}

func (s *Server) sendRemoteAdminDialogMessage(w http.ResponseWriter, r *http.Request) {
	ix, _, ok := s.remoteAdminDialogComponents(w, r)
	if !ok {
		return
	}
	agentID := r.PathValue("id")
	dialogID := r.PathValue("dialog_id")
	entry, err := ix.FindByIDAndKind(dialogID, dialog.KindRemoteAdmin)
	if err != nil || entry.Expired(time.Now()) {
		writeJSON(w, http.StatusNotFound, errorResp("dialog not found"))
		return
	}

	release, acquired := s.acquireRemoteAdminDialog(r.Context(), agentID+"\x00"+dialogID)
	if !acquired {
		return
	}
	defer release()

	// Recheck after waiting: another request may have changed the dialog while
	// this request was queued.
	entry, err = ix.FindByIDAndKind(dialogID, dialog.KindRemoteAdmin)
	if err != nil || entry.Expired(time.Now()) {
		writeJSON(w, http.StatusNotFound, errorResp("dialog not found"))
		return
	}
	var req struct {
		Content string `json:"content"`
		RunID   string `json:"run_id,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body"))
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("content is required"))
		return
	}
	a, loaded := s.cp.GetAgent(agentID)
	if !loaded || a == nil {
		if !s.cp.RestoreAgent(r.Context(), agentID) {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
		a, loaded = s.cp.GetAgent(agentID)
		if !loaded || a == nil {
			writeJSON(w, http.StatusNotFound, errorResp("agent not found"))
			return
		}
	}

	log := slog.With("agent_id", agentID, "transport", dialog.SourceRemoteAdmin, "dialog_id", dialogID)
	env := &agent.Envelope{
		AgentID:  agentID,
		RunID:    strings.TrimSpace(req.RunID),
		Message:  types.Message{Role: "user", Content: req.Content, Timestamp: time.Now()},
		DialogID: dialogID,
	}
	sub := a.Subscribe()
	defer a.Unsubscribe(sub)
	if !a.Send(env) {
		writeJSON(w, http.StatusConflict, errorResp("run_id is already in use"))
		return
	}

	flusher, canFlush := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	writer := s.cp.DialogWriter(agentID)
	for {
		select {
		case <-r.Context().Done():
			return
		case resp, open := <-sub:
			if !open {
				return
			}
			if resp == nil || resp.DialogID != dialogID || (env.RunID != "" && resp.RunID != env.RunID) {
				continue
			}
			data, _ := json.Marshal(resp)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			if canFlush {
				flusher.Flush()
			}
			if resp.Done && (resp.Type == "" || resp.Type == "cancelled") {
				if resp.Type == "" && resp.Message.Role == "assistant" {
					unlock := s.dialogPersistence.LockDialog(dialogID)
					persistCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
					persistDialogTurn(persistCtx, ix, writer, dialogID, req.Content, resp.Message.Content, log)
					cancel()
					unlock()
				}
				return
			}
		}
	}
}
