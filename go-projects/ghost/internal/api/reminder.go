package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/reminder"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

// Reminder reports are the durable half of the reminder feature. The live
// path is a `reminder_report` WebSocket envelope, but that is dropped when no
// client is subscribed — so the desktop app calls
// GET /api/reminder-reports?agent_id=…&unread=true on launch to collect
// anything that fired while it was closed.

// reminderView is the armed-reminder shape the app lists. It flattens the
// reminder spec out of schedule metadata so the client never has to know that
// a reminder is a schedule row underneath.
type reminderView struct {
	ID       string    `json:"id"`
	AgentID  string    `json:"agent_id"`
	Label    string    `json:"label"`
	Brief    string    `json:"brief"`
	Kind     string    `json:"kind"`
	FireAt   time.Time `json:"fire_at"`
	CronExpr string    `json:"cron_expr,omitempty"`
	TZ       string    `json:"tz,omitempty"`
	Status   string    `json:"status"`
}

// listReminders returns the caller's armed reminders, soonest first.
func (s *Server) listReminders(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	ss := s.cp.ScheduleStore()
	if ss == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("schedule store not available"))
		return
	}
	agentID := r.URL.Query().Get("agent_id")
	if agentID == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("agent_id is required"))
		return
	}

	rows, err := ss.ListByAgent(r.Context(), agentID, []string{"armed"})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}

	out := []reminderView{}
	for _, sc := range rows {
		spec, ok := reminder.FromSchedule(sc)
		if !ok {
			// Operational schedules (e.g. the nightly organize cron) are not
			// the user's reminders and must not appear in their list.
			continue
		}
		cronExpr := sc.CronExpr
		if spec.TZ != "" {
			// The TZ= prefix is storage detail; the user set "0 9 * * 2".
			cronExpr = trimCronTZ(cronExpr, spec.TZ)
		}
		out = append(out, reminderView{
			ID:       sc.ID,
			AgentID:  sc.AgentID,
			Label:    sc.Label,
			Brief:    spec.Brief,
			Kind:     sc.Kind,
			FireAt:   sc.FireAt,
			CronExpr: cronExpr,
			TZ:       spec.TZ,
			Status:   sc.Status,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// trimCronTZ strips a leading "TZ=<zone> " that reminder.set added.
func trimCronTZ(expr, tz string) string {
	prefix := "TZ=" + tz + " "
	if len(expr) > len(prefix) && expr[:len(prefix)] == prefix {
		return expr[len(prefix):]
	}
	return expr
}

// cancelReminder cancels an armed reminder. Refuses non-reminder schedules so
// the UI cannot silently disarm the nightly organize job.
func (s *Server) cancelReminder(w http.ResponseWriter, r *http.Request) {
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
		writeJSON(w, http.StatusNotFound, errorResp("reminder not found"))
		return
	}
	if _, ok := reminder.FromSchedule(sc); !ok {
		writeJSON(w, http.StatusNotFound, errorResp("reminder not found"))
		return
	}
	if sc.Status != "armed" {
		writeJSON(w, http.StatusConflict, errorResp("reminder is not armed"))
		return
	}
	if err := ss.Cancel(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelled", "id": id})
}

// listReminderReports returns reports, newest first. `unread=true` is the
// catch-up query the app runs on launch.
func (s *Server) listReminderReports(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	rs := s.cp.ReminderReportStore()
	if rs == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("reminder report store not available"))
		return
	}
	agentID := r.URL.Query().Get("agent_id")
	if agentID == "" {
		writeJSON(w, http.StatusBadRequest, errorResp("agent_id is required"))
		return
	}
	unreadOnly := r.URL.Query().Get("unread") == "true"
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeJSON(w, http.StatusBadRequest, errorResp("limit must be a non-negative integer"))
			return
		}
		limit = n
	}

	reports, err := rs.ListByAgent(r.Context(), agentID, unreadOnly, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	if reports == nil {
		reports = []*store.ReminderReport{}
	}
	writeJSON(w, http.StatusOK, reports)
}

// markReminderReportRead clears the unread flag so the report stops coming
// back in the launch catch-up.
func (s *Server) markReminderReportRead(w http.ResponseWriter, r *http.Request) {
	if !s.requireWorld(w) {
		return
	}
	rs := s.cp.ReminderReportStore()
	if rs == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResp("reminder report store not available"))
		return
	}
	id := r.PathValue("id")
	rep, err := rs.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	if rep == nil {
		writeJSON(w, http.StatusNotFound, errorResp("reminder report not found"))
		return
	}
	if err := rs.MarkRead(r.Context(), id, time.Now()); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResp(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "read", "id": id})
}
