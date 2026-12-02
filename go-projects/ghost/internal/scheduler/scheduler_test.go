package scheduler

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/reminder"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

// fakeScheduleStore is an in-memory ScheduleStore for exercising the fire path.
type fakeScheduleStore struct {
	due       []*store.Schedule
	firedIDs  []string
	nextFires map[string]time.Time
}

func newFakeStore(due ...*store.Schedule) *fakeScheduleStore {
	return &fakeScheduleStore{due: due, nextFires: map[string]time.Time{}}
}

func (f *fakeScheduleStore) Create(context.Context, *store.Schedule) error { return nil }
func (f *fakeScheduleStore) Get(context.Context, string) (*store.Schedule, error) {
	return nil, nil
}
func (f *fakeScheduleStore) ListByAgent(context.Context, string, []string) ([]*store.Schedule, error) {
	return nil, nil
}
func (f *fakeScheduleStore) ListDue(context.Context, time.Time) ([]*store.Schedule, error) {
	return f.due, nil
}
func (f *fakeScheduleStore) MarkFired(_ context.Context, id string, _ time.Time) error {
	f.firedIDs = append(f.firedIDs, id)
	return nil
}
func (f *fakeScheduleStore) UpdateFireAt(_ context.Context, id string, next time.Time) error {
	f.nextFires[id] = next
	return nil
}
func (f *fakeScheduleStore) Cancel(context.Context, string) error { return nil }

type sentMessage struct{ agentID, senderID, content string }

type fakeSender struct{ sent []sentMessage }

func (s *fakeSender) SendMessage(agentID, senderID, content string) {
	s.sent = append(s.sent, sentMessage{agentID, senderID, content})
}

func TestFire_ReminderDeliversBriefAndRecordsDueTime(t *testing.T) {
	t.Parallel()
	due := time.Now().Add(-30 * time.Second)
	sc := &store.Schedule{
		ID: "s1", AgentID: "a1", Kind: "once", Label: "Acme check", FireAt: due,
	}
	reminder.Apply(sc, reminder.Spec{Brief: "look up the renewal", TZ: "UTC"})

	st := newFakeStore(sc)
	sender := &fakeSender{}
	log := reminder.NewLog()
	New(st, sender, nil, time.Second).WithReminderLog(log).evaluate(context.Background())

	if len(sender.sent) != 1 {
		t.Fatalf("expected one delivery, got %d", len(sender.sent))
	}
	got := sender.sent[0]
	// The sender id is what makes the agent loop label this turn a reminder.
	if got.senderID != "reminder" {
		t.Errorf("sender id = %q, want %q", got.senderID, "reminder")
	}
	for _, want := range []string{reminder.FireMarker, "schedule_id=s1", "look up the renewal", "syscall.reminder.report"} {
		if !strings.Contains(got.content, want) {
			t.Errorf("delivery missing %q:\n%s", want, got.content)
		}
	}

	// The due time must reach the report tool through the log — it cannot ride
	// the inbox string without trusting the model to copy a timestamp.
	fire, ok := log.Take("s1")
	if !ok {
		t.Fatal("expected the fire to be recorded for syscall.reminder.report")
	}
	if !fire.DueAt.Equal(due) {
		t.Errorf("recorded due %v, want %v", fire.DueAt, due)
	}
	if fire.Late {
		t.Error("a 30s-old fire is ordinary tick latency, not late")
	}
}

func TestFire_LateReminderIsMarkedLate(t *testing.T) {
	t.Parallel()
	// The machine was asleep: due yesterday, firing now.
	due := time.Now().Add(-24 * time.Hour)
	sc := &store.Schedule{ID: "s1", AgentID: "a1", Kind: "once", Label: "L", FireAt: due}
	reminder.Apply(sc, reminder.Spec{Brief: "b"})

	st := newFakeStore(sc)
	sender := &fakeSender{}
	log := reminder.NewLog()
	New(st, sender, nil, time.Second).WithReminderLog(log).evaluate(context.Background())

	if !strings.Contains(sender.sent[0].content, "firing late") {
		t.Errorf("late fire should say so:\n%s", sender.sent[0].content)
	}
	fire, _ := log.Take("s1")
	if !fire.Late {
		t.Error("expected the recorded fire to be flagged late")
	}
	// It still runs — a reminder silently skipped is one the user stops trusting.
	if len(st.firedIDs) != 1 {
		t.Errorf("late reminder should still fire and settle, got %v", st.firedIDs)
	}
}

func TestFire_PlainScheduleKeepsLegacyShape(t *testing.T) {
	t.Parallel()
	// The nightly organize cron must not gain the reminder marker or sender id.
	sc := &store.Schedule{
		ID: "s1", AgentID: "a1", Kind: "once", Label: "note-organize-daily",
		Message: "note-organize: run now", FireAt: time.Now(),
	}
	st := newFakeStore(sc)
	sender := &fakeSender{}
	log := reminder.NewLog()
	New(st, sender, nil, time.Second).WithReminderLog(log).evaluate(context.Background())

	got := sender.sent[0]
	if got.senderID != "schedule" {
		t.Errorf("sender id = %q, want %q", got.senderID, "schedule")
	}
	if got.content != "[schedule] note-organize-daily: note-organize: run now" {
		t.Errorf("legacy delivery shape changed: %q", got.content)
	}
	if _, ok := log.Take("s1"); ok {
		t.Error("a plain schedule must not be recorded as a reminder fire")
	}
}

func TestFire_CronReminderAdvancesPastMissedOccurrences(t *testing.T) {
	t.Parallel()
	// A weekly reminder whose owner was away for a month: the next fire must be
	// in the future, so the backlog collapses to the one delivery just made
	// rather than replaying every missed week.
	due := time.Now().Add(-30 * 24 * time.Hour)
	sc := &store.Schedule{
		ID: "s1", AgentID: "a1", Kind: "cron", Label: "Weekly review",
		CronExpr: "0 9 * * 2", FireAt: due,
	}
	reminder.Apply(sc, reminder.Spec{Brief: "b"})

	st := newFakeStore(sc)
	New(st, &fakeSender{}, nil, time.Second).WithReminderLog(reminder.NewLog()).
		evaluate(context.Background())

	next, ok := st.nextFires["s1"]
	if !ok {
		t.Fatal("cron reminder should have been re-armed")
	}
	if !next.After(time.Now()) {
		t.Errorf("next fire %v is not in the future — a backlog would replay", next)
	}
	if len(st.firedIDs) != 0 {
		t.Error("a cron schedule stays armed rather than being marked fired")
	}
}

func TestNextCronTime_HonorsTZPrefix(t *testing.T) {
	t.Parallel()
	// This is what makes "9am every Tuesday" mean 9am where the user lives.
	// Without the prefix robfig parses in the server's zone (UTC in Docker).
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	after := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)

	next, err := NextCronTime("TZ=America/Los_Angeles 0 9 * * 2", after)
	if err != nil {
		t.Fatalf("TZ-prefixed cron must parse: %v", err)
	}
	if h := next.In(la).Hour(); h != 9 {
		t.Errorf("next fire is %02d:00 in LA, want 09:00 (%s)", h, next.In(la))
	}
}
