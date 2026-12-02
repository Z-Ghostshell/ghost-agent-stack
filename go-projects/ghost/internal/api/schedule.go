package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/scheduler"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func (s *Server) createSchedule(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ss := s.cp.ScheduleStore()
	if ss == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("schedule store not available"))
		return
	}

	var body struct {
		AgentID  string `json:"agent_id"`
		Kind     string `json:"kind"`
		Label    string `json:"label"`
		Message  string `json:"message"`
		At       string `json:"at"`
		CronExpr string `json:"cron_expr"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResp("invalid request body: "+err.Error()))
		return
	}
	if body.AgentID == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("agent_id is required"))
		return
	}
	if body.Label == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("label is required"))
		return
	}

	sc := &store.Schedule{
		ID:       types.NewEventID(),
		AgentID:  body.AgentID,
		Label:    body.Label,
		Message:  body.Message,
		Status:   "armed",
		Metadata: map[string]any{},
	}

	switch body.Kind {
	case "once":
		sc.Kind = "once"
		if body.At == "" {
			writeJSON(w, http.StatusBadRequest, errorResp("at is required for kind=once"))
			return
		}
		fireAt, err := parseAPITime(body.At)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResp("invalid at value: "+err.Error()))
			return
		}
		sc.FireAt = fireAt
	case "cron":
		sc.Kind = "cron"
		if body.CronExpr == "" {
			writeJSON(w, http.StatusBadRequest, errorResp("cron_expr is required for kind=cron"))
			return
		}
		sc.CronExpr = body.CronExpr
		next, err := scheduler.NextCronTime(body.CronExpr, time.Now())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResp("invalid cron_expr: "+err.Error()))
			return
		}
		sc.FireAt = next
	default:
		writeJSON(w, http.StatusBadRequest, errorResp("kind must be 'once' or 'cron'"))
		return
	}

	if err := ss.Create(r.Context(), sc); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}

	if em := s.cp.EventEmitter(); em != nil {
		em.Emit(r.Context(), &types.Event{
			ID:         types.NewEventID(),
			AgentID:    sc.AgentID,
			Kind:       types.EventKindScheduleCreate,
			Importance: types.ImportanceNormal,
			Timestamp:  time.Now(),
			Data: map[string]any{
				"schedule_id": sc.ID,
				"label":       sc.Label,
				"kind":        sc.Kind,
			},
		})
	}

	created, _ := ss.Get(r.Context(), sc.ID)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) listSchedules(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ss := s.cp.ScheduleStore()
	if ss == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("schedule store not available"))
		return
	}

	agentID := r.URL.Query().Get("agent_id")
	var statuses []string
	if st := r.URL.Query().Get("status"); st != "" {
		for _, v := range strings.Split(st, ",") {
			v = strings.TrimSpace(v)
			if v != "" {
				statuses = append(statuses, v)
			}
		}
	}

	schedules, err := ss.ListByAgent(r.Context(), agentID, statuses)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	if schedules == nil {
		schedules = []*store.Schedule{}
	}
	writeJSON(w, http.StatusOK, schedules)
}

func (s *Server) getSchedule(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ss := s.cp.ScheduleStore()
	if ss == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("schedule store not available"))
		return
	}

	id := r.PathValue("id")
	sc, err := ss.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	if sc == nil {
		writeJSON(w, http.StatusNotFound, errorResp("schedule not found"))
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func (s *Server) cancelSchedule(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ss := s.cp.ScheduleStore()
	if ss == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("schedule store not available"))
		return
	}

	id := r.PathValue("id")
	sc, err := ss.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	if sc == nil {
		writeJSON(w, http.StatusNotFound, errorResp("schedule not found"))
		return
	}
	if sc.Status != "armed" {
		writeJSON(w, http.StatusConflict, errorResp("schedule is not armed"))
		return
	}

	if err := ss.Cancel(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}

	if em := s.cp.EventEmitter(); em != nil {
		em.Emit(r.Context(), &types.Event{
			ID:         types.NewEventID(),
			AgentID:    sc.AgentID,
			Kind:       types.EventKindScheduleCancel,
			Importance: types.ImportanceNormal,
			Timestamp:  time.Now(),
			Data: map[string]any{
				"schedule_id": id,
				"label":       sc.Label,
			},
		})
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelled", "id": id})
}

func parseAPITime(s string) (time.Time, error) {
	if d, err := time.ParseDuration(s); err == nil {
		return time.Now().Add(d), nil
	}
	for _, layout := range []string{
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot parse as duration or datetime")
}
