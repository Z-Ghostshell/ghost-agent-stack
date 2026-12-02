package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func (s *Server) taskBriefing(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	agentID := r.PathValue("agent_id")
	text, err := s.cp.TaskBriefing(r.Context(), agentID)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp(err.Error()))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(text))
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	ts := s.cp.TaskStore()
	if ts == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("task store not available"))
		return
	}

	var t store.Task
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body: "+err.Error()))
		return
	}
	if t.Title == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("title is required"))
		return
	}
	if t.ID == "" {
		t.ID = types.NewEventID()
	}
	if t.Metadata == nil {
		t.Metadata = map[string]any{}
	}
	if t.IntakeData == nil {
		t.IntakeData = map[string]any{}
	}

	// Determine initial status based on intake requirements.
	if t.Status == "" {
		t.Status = "todo"
		if t.Template != "" {
			if cat := s.cp.TaskCatalog(); cat != nil {
				if tmpl, ok := cat.Get(t.Template); ok && tmpl.HasIntake {
					missing := tmpl.MissingIntakeFields(t.IntakeData)
					if len(missing) > 0 {
						t.Status = "intake"
					}
				}
			}
		}
	}

	if err := ts.Create(r.Context(), &t); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}

	if em := s.cp.EventEmitter(); em != nil {
		agentID := t.CreatedBy
		if agentID == "" {
			agentID = t.OwnerID
		}
		em.Emit(r.Context(), &types.Event{
			ID:         types.NewEventID(),
			AgentID:    agentID,
			Kind:       types.EventKindTaskCreate,
			Importance: types.ImportanceHigh,
			Timestamp:  time.Now(),
			Data: map[string]any{
				"task_id":    t.ID,
				"title":      t.Title,
				"owner_id":   t.OwnerID,
				"created_by": t.CreatedBy,
				"priority":   t.Priority,
			},
		})
	}

	created, _ := ts.Get(r.Context(), t.ID)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ts := s.cp.TaskStore()
	if ts == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("task store not available"))
		return
	}

	ownerID := r.URL.Query().Get("owner_id")
	var statuses []string
	if s := r.URL.Query().Get("status"); s != "" {
		for _, st := range strings.Split(s, ",") {
			st = strings.TrimSpace(st)
			if st != "" {
				statuses = append(statuses, st)
			}
		}
	}

	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))

	if limit > 0 {
		result, err := ts.ListPaged(r.Context(), ownerID, statuses, limit, offset)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"tasks":  result.Tasks,
			"total":  result.Total,
			"limit":  limit,
			"offset": offset,
		})
		return
	}

	tasks, err := ts.List(r.Context(), ownerID, statuses)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	if tasks == nil {
		tasks = []*store.Task{}
	}
	writeJSON(w, http.StatusOK, tasks)
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ts := s.cp.TaskStore()
	if ts == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("task store not available"))
		return
	}

	id := r.PathValue("id")
	t, err := ts.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	if t == nil {
		writeJSON(w, http.StatusNotFound, errorResp("task not found"))
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ts := s.cp.TaskStore()
	if ts == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("task store not available"))
		return
	}

	id := r.PathValue("id")
	existing, err := ts.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	if existing == nil {
		writeJSON(w, http.StatusNotFound, errorResp("task not found"))
		return
	}

	var body struct {
		Title       *string `json:"title"`
		Description *string `json:"description"`
		Status      *string `json:"status"`
		OwnerID     *string `json:"owner_id"`
		Priority    *int    `json:"priority"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body: "+err.Error()))
		return
	}

	if body.Title != nil {
		existing.Title = *body.Title
	}
	if body.Description != nil {
		existing.Description = *body.Description
	}
	if body.Status != nil {
		if store.IsTerminalTaskStatus(existing.Status) {
			writeJSON(w, http.StatusConflict, errorResp("task is in terminal state and cannot be updated"))
			return
		}
		valid := map[string]bool{"intake": true, "todo": true, "wip": true, "cancelled": true, "finished": true}
		if !valid[*body.Status] {
			writeJSON(w, http.StatusBadRequest, errorResp("status must be intake, todo, wip, cancelled, or finished"))
			return
		}
		existing.Status = *body.Status
	}
	if body.OwnerID != nil {
		existing.OwnerID = *body.OwnerID
	}
	if body.Priority != nil {
		existing.Priority = *body.Priority
	}

	if err := ts.Update(r.Context(), existing); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}

	updated, _ := ts.Get(r.Context(), id)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) getTaskTemplate(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	name := r.PathValue("name")
	cat := s.cp.TaskCatalog()
	if cat == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("task catalog not available"))
		return
	}
	tmpl, ok := cat.Get(name)
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResp("task template not found"))
		return
	}
	resp := map[string]any{
		"name":        tmpl.Name,
		"description": tmpl.Description,
		"body":        tmpl.Body,
		"has_intake":  tmpl.HasIntake,
	}
	if tmpl.HasIntake {
		resp["intake_fields"] = tmpl.IntakeFields
		resp["intake_body"] = tmpl.IntakeBody
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) fillIntake(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ts := s.cp.TaskStore()
	if ts == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("task store not available"))
		return
	}

	id := r.PathValue("id")
	task, err := ts.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	if task == nil {
		writeJSON(w, http.StatusNotFound, errorResp("task not found"))
		return
	}
	if task.Status != "intake" {
		writeJSON(w, http.StatusBadRequest, errorResp("task is not in intake state"))
		return
	}
	if task.Template == "daily-twitter-promotion" {
		if s.adminAPIKey == "" {
			writeJSON(w, http.StatusServiceUnavailable, errorResp("daily promotion intake requires a configured admin API key"))
			return
		}
		if !adminKeyMatches(r, s.adminAPIKey) {
			writeJSON(w, http.StatusUnauthorized, errorResp("unauthorized"))
			return
		}
	}

	var body struct {
		Data map[string]any `json:"data"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body: "+err.Error()))
		return
	}
	if len(body.Data) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResp("data is required"))
		return
	}
	if task.Template == "daily-twitter-promotion" {
		if err := validateDailyTwitterPromotionIntake(body.Data, time.Now().UTC()); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResp(err.Error()))
			return
		}
	}

	if task.IntakeData == nil {
		task.IntakeData = map[string]any{}
	}
	for k, v := range body.Data {
		task.IntakeData[k] = v
	}

	// Check completeness against template schema.
	var missingFields []string
	if task.Template != "" {
		if cat := s.cp.TaskCatalog(); cat != nil {
			if tmpl, ok := cat.Get(task.Template); ok && tmpl.HasIntake {
				missingFields = tmpl.MissingIntakeFields(task.IntakeData)
			}
		}
	}

	if len(missingFields) == 0 {
		task.Status = "todo"
	}

	if err := ts.Update(r.Context(), task); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}

	updated, _ := ts.Get(r.Context(), id)
	resp := map[string]any{
		"task":           updated,
		"missing_fields": missingFields,
	}
	writeJSON(w, http.StatusOK, resp)
}

func validateDailyTwitterPromotionIntake(data map[string]any, now time.Time) error {
	runDate, ok := data["utc_run_date"].(string)
	if !ok || runDate != now.Format(time.DateOnly) {
		return errors.New("utc_run_date must equal the current UTC date")
	}
	if approval, ok := data["publication_approved"].(string); !ok || approval != "yes" {
		return errors.New("publication_approved must be exactly yes")
	}
	text, ok := data["approved_post_text"].(string)
	if !ok || text == "" {
		return errors.New("approved_post_text is required")
	}
	digest, ok := data["text_sha256"].(string)
	if !ok || len(digest) != sha256.Size*2 {
		return errors.New("text_sha256 must be the lowercase SHA-256 of approved_post_text")
	}
	decoded, err := hex.DecodeString(digest)
	if err != nil || hex.EncodeToString(decoded) != digest {
		return errors.New("text_sha256 must be the lowercase SHA-256 of approved_post_text")
	}
	actual := sha256.Sum256([]byte(text))
	if subtle.ConstantTimeCompare(decoded, actual[:]) != 1 {
		return errors.New("text_sha256 does not match approved_post_text")
	}
	return nil
}

func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ts := s.cp.TaskStore()
	if ts == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("task store not available"))
		return
	}

	id := r.PathValue("id")
	existing, err := ts.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	if existing == nil {
		writeJSON(w, http.StatusNotFound, errorResp("task not found"))
		return
	}

	if store.IsTerminalTaskStatus(existing.Status) {
		writeJSON(w, http.StatusConflict, errorResp("task is already in terminal state"))
		return
	}

	existing.Status = "cancelled"
	if err := ts.Update(r.Context(), existing); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelled", "id": id})
}
