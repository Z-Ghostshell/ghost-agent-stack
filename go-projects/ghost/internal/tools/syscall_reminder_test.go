package tools_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/reminder"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

// --- fakes ------------------------------------------------------------

type fakeSchedules struct {
	mu   sync.Mutex
	rows map[string]*store.Schedule
}

func newFakeSchedules(seed ...*store.Schedule) *fakeSchedules {
	f := &fakeSchedules{rows: map[string]*store.Schedule{}}
	for _, s := range seed {
		f.rows[s.ID] = s
	}
	return f
}

func (f *fakeSchedules) Create(_ context.Context, s *store.Schedule) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows[s.ID] = s
	return nil
}
func (f *fakeSchedules) Get(_ context.Context, id string) (*store.Schedule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rows[id], nil
}
func (f *fakeSchedules) ListByAgent(_ context.Context, agentID string, _ []string) ([]*store.Schedule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*store.Schedule
	for _, s := range f.rows {
		if s.AgentID == agentID {
			out = append(out, s)
		}
	}
	return out, nil
}
func (f *fakeSchedules) ListDue(context.Context, time.Time) ([]*store.Schedule, error) {
	return nil, nil
}
func (f *fakeSchedules) MarkFired(context.Context, string, time.Time) error { return nil }
func (f *fakeSchedules) UpdateFireAt(context.Context, string, time.Time) error {
	return nil
}
func (f *fakeSchedules) Cancel(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s := f.rows[id]; s != nil {
		s.Status = "cancelled"
	}
	return nil
}

type fakeReports struct {
	mu   sync.Mutex
	rows []*store.ReminderReport
}

func (f *fakeReports) Create(_ context.Context, r *store.ReminderReport) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = append(f.rows, r)
	return nil
}
func (f *fakeReports) Get(context.Context, string) (*store.ReminderReport, error) {
	return nil, nil
}
func (f *fakeReports) ListByAgent(context.Context, string, bool, int) ([]*store.ReminderReport, error) {
	return nil, nil
}
func (f *fakeReports) MarkRead(context.Context, string, time.Time) error { return nil }

func newReminderCtx(sched *fakeSchedules, reports *fakeReports) *tools.ReminderContext {
	return &tools.ReminderContext{
		Schedules: sched,
		Reports:   reports,
		AgentID:   "a1",
		Fires:     reminder.NewLog(),
		DefaultTZ: "America/Los_Angeles",
	}
}

// --- set --------------------------------------------------------------

func TestReminderSet_OneShotUsesUsersZone(t *testing.T) {
	t.Parallel()
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	sched := newFakeSchedules()
	rc := newReminderCtx(sched, &fakeReports{})

	// A bare local datetime means the user's wall clock, not UTC.
	at := time.Now().In(la).Add(48 * time.Hour).Format("2006-01-02T15:04")
	res, err := tools.NewSyscallReminderSetTool(rc).Execute(context.Background(), map[string]any{
		"label": "Acme check", "brief": "look up the renewal", "at": at,
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("set failed: %v exit=%d out=%s", err, res.ExitCode, res.Output)
	}

	var got *store.Schedule
	for _, s := range sched.rows {
		got = s
	}
	if got == nil || got.Kind != "once" {
		t.Fatalf("expected one 'once' schedule, got %+v", got)
	}
	spec, ok := reminder.FromSchedule(got)
	if !ok || spec.Brief != "look up the renewal" || spec.TZ != "America/Los_Angeles" {
		t.Fatalf("reminder metadata wrong: ok=%v spec=%+v", ok, spec)
	}
	// The hour the user typed is the hour it fires, in their zone.
	wantHour, _ := time.ParseInLocation("2006-01-02T15:04", at, la)
	if got.FireAt.In(la).Hour() != wantHour.Hour() {
		t.Errorf("fires at %s, want hour %d", got.FireAt.In(la), wantHour.Hour())
	}
}

func TestReminderSet_CronGetsTZPrefix(t *testing.T) {
	t.Parallel()
	sched := newFakeSchedules()
	res, err := tools.NewSyscallReminderSetTool(newReminderCtx(sched, &fakeReports{})).
		Execute(context.Background(), map[string]any{
			"label": "Weekly review", "brief": "summarize the week", "cron": "0 9 * * 2",
		})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("set failed: exit=%d out=%s", res.ExitCode, res.Output)
	}
	var got *store.Schedule
	for _, s := range sched.rows {
		got = s
	}
	// Without the prefix robfig parses in the server zone — 9am UTC is 2am for
	// the user who asked for a 9am reminder.
	if !strings.HasPrefix(got.CronExpr, "TZ=America/Los_Angeles ") {
		t.Errorf("cron expr %q lost its zone", got.CronExpr)
	}
}

func TestReminderSet_Rejects(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string]any{
		"no label":     {"brief": "b", "at": "1h"},
		"no brief":     {"label": "l", "at": "1h"},
		"no time":      {"label": "l", "brief": "b"},
		"both times":   {"label": "l", "brief": "b", "at": "1h", "cron": "0 9 * * 2"},
		"bad cron":     {"label": "l", "brief": "b", "cron": "not a cron"},
		"bad at":       {"label": "l", "brief": "b", "at": "next tuesday"},
		"past time":    {"label": "l", "brief": "b", "at": "2020-01-01T09:00"},
		"unknown zone": {"label": "l", "brief": "b", "at": "1h", "tz": "Mars/Olympus"},
	}
	for name, params := range cases {
		sched := newFakeSchedules()
		res, err := tools.NewSyscallReminderSetTool(newReminderCtx(sched, &fakeReports{})).
			Execute(context.Background(), params)
		if err != nil {
			t.Errorf("%s: validation must not return a Go error: %v", name, err)
			continue
		}
		if res.ExitCode == 0 {
			t.Errorf("%s: expected rejection, got success", name)
		}
		if len(sched.rows) != 0 {
			t.Errorf("%s: rejected reminder must not be armed", name)
		}
	}
}

// A brief is the only context the fired turn gets, so an empty one is a
// reminder that will fire and have nothing to say.
func TestReminderSet_BriefIsRequiredWithExplanation(t *testing.T) {
	t.Parallel()
	res, _ := tools.NewSyscallReminderSetTool(newReminderCtx(newFakeSchedules(), &fakeReports{})).
		Execute(context.Background(), map[string]any{"label": "l", "at": "1h"})
	if !strings.Contains(res.Output, "not remember") {
		t.Errorf("the error should explain why a brief matters, got: %s", res.Output)
	}
}

// --- list / cancel ----------------------------------------------------

func reminderRow(id, agent, label string) *store.Schedule {
	s := &store.Schedule{
		ID: id, AgentID: agent, Kind: "once", Label: label,
		FireAt: time.Now().Add(time.Hour), Status: "armed",
	}
	reminder.Apply(s, reminder.Spec{Brief: "b", TZ: "UTC"})
	return s
}

func TestReminderList_ShowsOnlyReminders(t *testing.T) {
	t.Parallel()
	// An operational schedule the user never set must not appear in their list.
	organize := &store.Schedule{
		ID: "cron1", AgentID: "a1", Kind: "cron", Label: "note-organize-daily",
		FireAt: time.Now().Add(time.Hour), Status: "armed",
	}
	sched := newFakeSchedules(reminderRow("r1", "a1", "Acme check"), organize)

	res, err := tools.NewSyscallReminderListTool(newReminderCtx(sched, &fakeReports{})).
		Execute(context.Background(), nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("list failed: %v", err)
	}
	if !strings.Contains(res.Output, "Acme check") {
		t.Errorf("reminder missing from list:\n%s", res.Output)
	}
	if strings.Contains(res.Output, "note-organize-daily") {
		t.Errorf("operational schedule leaked into the reminder list:\n%s", res.Output)
	}
}

func TestReminderCancel_RefusesOthersAndNonReminders(t *testing.T) {
	t.Parallel()
	organize := &store.Schedule{
		ID: "cron1", AgentID: "a1", Kind: "cron", Label: "note-organize-daily", Status: "armed",
	}
	sched := newFakeSchedules(
		reminderRow("r1", "a1", "mine"),
		reminderRow("r2", "other-agent", "theirs"),
		organize,
	)
	tool := tools.NewSyscallReminderCancelTool(newReminderCtx(sched, &fakeReports{}))

	for name, id := range map[string]string{
		"another agent's reminder": "r2",
		"an operational schedule":  "cron1",
		"a missing id":             "nope",
	} {
		res, err := tool.Execute(context.Background(), map[string]any{"id": id})
		if err != nil {
			t.Errorf("%s: unexpected Go error: %v", name, err)
		}
		if res.ExitCode == 0 {
			t.Errorf("%s: should have been refused", name)
		}
	}
	if sched.rows["cron1"].Status != "armed" {
		t.Error("the organize cron must still be armed")
	}

	res, _ := tool.Execute(context.Background(), map[string]any{"id": "r1"})
	if res.ExitCode != 0 {
		t.Fatalf("cancelling own reminder failed: %s", res.Output)
	}
	if sched.rows["r1"].Status != "cancelled" {
		t.Error("own reminder should be cancelled")
	}
}

// --- report -----------------------------------------------------------

type reportOut struct {
	ReportID   string `json:"report_id"`
	ScheduleID string `json:"schedule_id"`
	Label      string `json:"label"`
	Markdown   string `json:"markdown"`
	DueAt      string `json:"due_at"`
	Late       bool   `json:"late"`
	TZ         string `json:"tz"`
}

func TestReminderReport_PersistsBeforeBroadcastWithTrueDueTime(t *testing.T) {
	t.Parallel()
	sched := newFakeSchedules(reminderRow("r1", "a1", "Acme check"))
	reports := &fakeReports{}
	rc := newReminderCtx(sched, reports)

	// The scheduler recorded the real due time when it fired.
	due := time.Now().Add(-25 * time.Hour).Truncate(time.Second)
	rc.Fires.Record(reminder.Fire{
		ScheduleID: "r1", Label: "Acme check", DueAt: due, Late: true, TZ: "UTC",
	})

	res, err := tools.NewSyscallReminderReportTool(rc).Execute(context.Background(), map[string]any{
		"schedule_id": "r1", "markdown": "## Where it stands\n\nRenewal moved up.",
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("report failed: %v exit=%d out=%s", err, res.ExitCode, res.Output)
	}

	// Persisted — this is what survives the app being closed.
	if len(reports.rows) != 1 {
		t.Fatalf("expected the report to be saved, got %d rows", len(reports.rows))
	}
	saved := reports.rows[0]
	if !saved.DueAt.Equal(due) || !saved.Late {
		t.Errorf("saved report lost the fire's timing: due=%v late=%v", saved.DueAt, saved.Late)
	}
	if saved.Label != "Acme check" {
		t.Errorf("report label = %q, want the reminder's label", saved.Label)
	}

	// The envelope payload the client renders carries the same id.
	var out reportOut
	if err := json.Unmarshal([]byte(res.Output), &out); err != nil {
		t.Fatalf("output is not JSON: %v (%s)", err, res.Output)
	}
	if out.ReportID != saved.ID || !out.Late {
		t.Errorf("envelope disagrees with the saved row: %+v", out)
	}

	// The fire is consumed so a cron reminder's next run starts clean.
	if _, ok := rc.Fires.Take("r1"); ok {
		t.Error("reporting should consume the recorded fire")
	}
}

func TestReminderReport_SurvivesRestartWithoutRecordedFire(t *testing.T) {
	t.Parallel()
	// Ghost restarted between fire and report: the in-memory log is empty. The
	// report must still be delivered rather than lost.
	sched := newFakeSchedules(reminderRow("r1", "a1", "Acme check"))
	reports := &fakeReports{}
	res, err := tools.NewSyscallReminderReportTool(newReminderCtx(sched, reports)).
		Execute(context.Background(), map[string]any{
			"schedule_id": "r1", "markdown": "body",
		})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("report failed: exit=%d out=%s", res.ExitCode, res.Output)
	}
	if len(reports.rows) != 1 {
		t.Fatal("report should still be saved without a recorded fire")
	}
	// Falls back to the schedule row for identity rather than inventing one.
	if reports.rows[0].Label != "Acme check" {
		t.Errorf("label = %q, want it recovered from the schedule", reports.rows[0].Label)
	}
}

func TestReminderReport_RefusesAnotherAgentsReminder(t *testing.T) {
	t.Parallel()
	sched := newFakeSchedules(reminderRow("r2", "other-agent", "theirs"))
	reports := &fakeReports{}
	res, _ := tools.NewSyscallReminderReportTool(newReminderCtx(sched, reports)).
		Execute(context.Background(), map[string]any{"schedule_id": "r2", "markdown": "body"})
	if res.ExitCode == 0 {
		t.Error("expected refusal")
	}
	if len(reports.rows) != 0 {
		t.Error("nothing should have been saved")
	}
}

func TestReminderReport_Rejects(t *testing.T) {
	t.Parallel()
	for name, params := range map[string]map[string]any{
		"no schedule_id": {"markdown": "body"},
		"no markdown":    {"schedule_id": "r1"},
		"blank markdown": {"schedule_id": "r1", "markdown": "   "},
	} {
		reports := &fakeReports{}
		res, err := tools.NewSyscallReminderReportTool(newReminderCtx(newFakeSchedules(), reports)).
			Execute(context.Background(), params)
		if err != nil {
			t.Errorf("%s: validation must not return a Go error: %v", name, err)
		}
		if res.ExitCode == 0 {
			t.Errorf("%s: expected rejection", name)
		}
		if len(reports.rows) != 0 {
			t.Errorf("%s: nothing should have been saved", name)
		}
	}
}
