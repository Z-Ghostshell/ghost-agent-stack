package reminder_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/reminder"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

func TestFromSchedule_RoundTripsThroughJSONShape(t *testing.T) {
	t.Parallel()
	// Metadata comes back from JSONB as map[string]any, never as a Spec, so
	// the reader must cope with the untyped shape Apply does not produce.
	sc := &store.Schedule{Metadata: map[string]any{
		reminder.MetadataKey: map[string]any{
			"brief": "check the Acme renewal",
			"tz":    "America/Los_Angeles",
		},
	}}
	spec, ok := reminder.FromSchedule(sc)
	if !ok {
		t.Fatal("expected schedule to be recognized as a reminder")
	}
	if spec.Brief != "check the Acme renewal" || spec.TZ != "America/Los_Angeles" {
		t.Fatalf("unexpected spec: %+v", spec)
	}
}

func TestFromSchedule_PlainScheduleIsNotAReminder(t *testing.T) {
	t.Parallel()
	// The nightly organize cron must not show up in the user's reminder list
	// or be cancellable through syscall.reminder.cancel.
	for name, sc := range map[string]*store.Schedule{
		"nil schedule":  nil,
		"nil metadata":  {Metadata: nil},
		"empty":         {Metadata: map[string]any{}},
		"unrelated key": {Metadata: map[string]any{"organize": true}},
		"wrong type":    {Metadata: map[string]any{reminder.MetadataKey: "not-an-object"}},
	} {
		if _, ok := reminder.FromSchedule(sc); ok {
			t.Errorf("%s: expected not a reminder", name)
		}
	}
}

func TestApplyThenFromSchedule(t *testing.T) {
	t.Parallel()
	sc := &store.Schedule{}
	reminder.Apply(sc, reminder.Spec{Brief: "b", TZ: "UTC"})
	spec, ok := reminder.FromSchedule(sc)
	if !ok || spec.Brief != "b" || spec.TZ != "UTC" {
		t.Fatalf("round trip failed: ok=%v spec=%+v", ok, spec)
	}
}

func TestFireContent_CarriesIDBriefAndLateness(t *testing.T) {
	t.Parallel()
	sc := &store.Schedule{ID: "abc123", Label: "Acme check", Message: "user note"}
	got := reminder.FireContent(sc, reminder.Spec{Brief: "look up the renewal"}, true)

	for _, want := range []string{
		reminder.FireMarker,
		"schedule_id=abc123",
		"Acme check",
		"look up the renewal",
		"user note",
		"firing late",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("fire content missing %q:\n%s", want, got)
		}
	}

	// On-time fires must not claim lateness.
	if onTime := reminder.FireContent(sc, reminder.Spec{Brief: "x"}, false); strings.Contains(onTime, "late") {
		t.Errorf("on-time fire should not mention lateness:\n%s", onTime)
	}
}

func TestLog_RecordThenTakeIsOneShot(t *testing.T) {
	t.Parallel()
	l := reminder.NewLog()
	due := time.Date(2026, 8, 4, 9, 0, 0, 0, time.UTC)
	l.Record(reminder.Fire{ScheduleID: "s1", Label: "L", DueAt: due, Late: true, TZ: "UTC"})

	got, ok := l.Take("s1")
	if !ok || !got.DueAt.Equal(due) || !got.Late {
		t.Fatalf("first take wrong: ok=%v fire=%+v", ok, got)
	}
	// A cron reminder fires again later; a stale entry would report the old
	// due time on the next run.
	if _, ok := l.Take("s1"); ok {
		t.Error("second take should find nothing")
	}
}

func TestLog_NilSafeAndIgnoresEmptyID(t *testing.T) {
	t.Parallel()
	// The scheduler may run without a log attached (nil), and must not panic.
	var nilLog *reminder.Log
	nilLog.Record(reminder.Fire{ScheduleID: "s1"})
	if _, ok := nilLog.Take("s1"); ok {
		t.Error("nil log should never yield a fire")
	}

	l := reminder.NewLog()
	l.Record(reminder.Fire{ScheduleID: ""})
	if _, ok := l.Take(""); ok {
		t.Error("empty schedule id should not be tracked")
	}
}

func TestLog_EvictsOldestPastCapacity(t *testing.T) {
	t.Parallel()
	// An agent that never reports (wedged model, revoked tool) must not grow
	// the log without bound.
	l := reminder.NewLog()
	const overflow = 300
	for i := 0; i < overflow; i++ {
		l.Record(reminder.Fire{ScheduleID: string(rune('a'+i%26)) + string(rune('0'+i/26))})
	}
	// The most recent entry always survives.
	last := string(rune('a'+(overflow-1)%26)) + string(rune('0'+(overflow-1)/26))
	if _, ok := l.Take(last); !ok {
		t.Errorf("most recent fire %q should survive eviction", last)
	}
}

func TestParseTimeInZone_BareLocalUsesGivenZone(t *testing.T) {
	t.Parallel()
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	now := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)

	// "9am next Tuesday" from a user in LA means 9am in LA. Interpreting it as
	// UTC would fire at 2am their time.
	got, err := reminder.ParseTimeInZone("2026-08-11T09:00", la, now)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	h, m, _ := got.In(la).Clock()
	if h != 9 || m != 0 {
		t.Errorf("expected 09:00 in LA, got %s", got.In(la).Format(time.RFC3339))
	}
}

func TestParseTimeInZone_ExplicitOffsetWins(t *testing.T) {
	t.Parallel()
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	now := time.Date(2026, 8, 4, 0, 0, 0, 0, time.UTC)
	got, err := reminder.ParseTimeInZone("2026-08-11T09:00:00Z", la, now)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !got.Equal(time.Date(2026, 8, 11, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("RFC3339 offset should win over loc, got %s", got.Format(time.RFC3339))
	}
}

func TestParseTimeInZone_Duration(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 4, 12, 0, 0, 0, time.UTC)
	got, err := reminder.ParseTimeInZone("30m", time.UTC, now)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !got.Equal(now.Add(30 * time.Minute)) {
		t.Errorf("expected now+30m, got %s", got.Format(time.RFC3339))
	}
}

func TestParseTimeInZone_Rejects(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"", "   ", "next tuesday", "9am", "2026-13-45"} {
		if _, err := reminder.ParseTimeInZone(in, time.UTC, time.Now()); err == nil {
			t.Errorf("expected %q to be rejected", in)
		}
	}
}

func TestLoadLocation(t *testing.T) {
	t.Parallel()
	if loc, err := reminder.LoadLocation(""); err != nil || loc != time.Local {
		t.Errorf("empty tz should be server local, got %v %v", loc, err)
	}
	if _, err := reminder.LoadLocation("Mars/Olympus"); err == nil {
		t.Error("unknown zone should error rather than silently firing wrong")
	}
}
