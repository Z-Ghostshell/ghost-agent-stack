// Package reminder models user-facing reminders on top of the schedule
// registry.
//
// A reminder is not a new row type: it is a `schedules` row carrying a
// `reminder` key in its metadata JSONB. docs/scheduler.md names that key as
// the intended extension point, and reusing it means reminders inherit arming,
// cron advance, cancellation, and restart-survival for free.
//
// What a reminder adds over a bare schedule is intent. A schedule fires a
// literal string into an inbox; a reminder fires a *brief* — instructions the
// agent follows to build a report the user reads later. See docs/reminders.md.
package reminder

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

// MetadataKey marks a schedule row as a reminder.
const MetadataKey = "reminder"

// FireMarker prefixes the synthetic inbox message a fired reminder delivers.
// The skill keys off it exactly as ghost-memory-recall keys off
// `<<assist:memory-recall>>`.
const FireMarker = "<<reminder:fire>>"

// LateThreshold is how far past its due time a reminder must fire before the
// report is labelled late. The scheduler ticks every 5s and an agent may take
// seconds to boot, so a small window is ordinary operation, not a missed fire.
const LateThreshold = 2 * time.Minute

// Spec is the reminder payload stored under Schedule.Metadata[MetadataKey].
type Spec struct {
	// Brief is what the agent should do when this fires, in the user's terms:
	// "check the Acme renewal notes and tell me what's outstanding".
	Brief string `json:"brief"`
	// TZ is the IANA zone the user set the reminder in. Empty means server
	// local. Stored so a weekly 9am reminder stays 9am to the user.
	TZ string `json:"tz,omitempty"`
}

// FromSchedule reports whether a schedule is a reminder and returns its spec.
func FromSchedule(sc *store.Schedule) (Spec, bool) {
	if sc == nil || sc.Metadata == nil {
		return Spec{}, false
	}
	raw, ok := sc.Metadata[MetadataKey]
	if !ok {
		return Spec{}, false
	}
	// Metadata round-trips through JSONB, so this is map[string]any, not Spec.
	m, ok := raw.(map[string]any)
	if !ok {
		return Spec{}, false
	}
	spec := Spec{}
	if s, ok := m["brief"].(string); ok {
		spec.Brief = s
	}
	if s, ok := m["tz"].(string); ok {
		spec.TZ = s
	}
	return spec, true
}

// Apply writes a spec into a schedule's metadata, marking it as a reminder.
func Apply(sc *store.Schedule, spec Spec) {
	if sc.Metadata == nil {
		sc.Metadata = map[string]any{}
	}
	m := map[string]any{"brief": spec.Brief}
	if spec.TZ != "" {
		m["tz"] = spec.TZ
	}
	sc.Metadata[MetadataKey] = m
}

// FireContent renders the synthetic inbox message a fired reminder delivers.
//
// The schedule id rides in the text so the agent can name it when reporting,
// but the authoritative due/late facts come from the Log — never from the
// model re-typing a timestamp.
func FireContent(sc *store.Schedule, spec Spec, late bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s schedule_id=%s\n", FireMarker, sc.ID)
	fmt.Fprintf(&b, "Reminder: %s\n", sc.Label)
	if late {
		b.WriteString("This reminder is firing late — the machine was likely asleep when it came due.\n")
	}
	if spec.Brief != "" {
		fmt.Fprintf(&b, "\nWhat to do:\n%s\n", spec.Brief)
	}
	if sc.Message != "" {
		fmt.Fprintf(&b, "\nNote from when it was set:\n%s\n", sc.Message)
	}
	// Spelled out rather than left to the ghost-reminder skill because nobody
	// is watching this turn. If the skill was never activated, these three
	// lines are the difference between a delivered report and silence.
	fmt.Fprintf(&b, "\nDo the research this asks for (read-only — do not write, "+
		"send, or change anything), then call syscall.reminder.report with "+
		"schedule_id=%s and your findings as markdown. That is what puts the "+
		"report on the user's screen; a chat reply alone reaches nobody.\n", sc.ID)
	return b.String()
}

// Fire records one delivery of a reminder.
type Fire struct {
	ScheduleID string
	Label      string
	// DueAt is when the reminder was supposed to fire, which is not the same
	// as when it did if the machine was asleep.
	DueAt time.Time
	Late  bool
	TZ    string
}

// maxTrackedFires bounds the Log so an agent that never reports (a wedged
// model, a revoked tool) cannot grow it without limit.
const maxTrackedFires = 256

// Log remembers reminders the scheduler has just delivered so the reporting
// tool can recover the true due time.
//
// It exists because scheduler.AgentSender carries a string and nothing else:
// the due time and late flag cannot ride the inbox message without asking the
// model to copy a timestamp, which it will eventually get wrong. Both the
// scheduler and the tool run in one process, so an in-memory handoff is both
// available and authoritative.
//
// A lost entry (process restart between fire and report) degrades to using the
// report's own arrival time — late, but never wrong about which reminder.
type Log struct {
	mu    sync.Mutex
	fires map[string]Fire
	// order is insertion order, used to evict the oldest entry at capacity.
	order []string
}

func NewLog() *Log {
	return &Log{fires: map[string]Fire{}}
}

// Record notes that a reminder just fired.
func (l *Log) Record(f Fire) {
	if l == nil || f.ScheduleID == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.fires[f.ScheduleID]; !exists {
		l.order = append(l.order, f.ScheduleID)
	}
	l.fires[f.ScheduleID] = f
	for len(l.order) > maxTrackedFires {
		oldest := l.order[0]
		l.order = l.order[1:]
		delete(l.fires, oldest)
	}
}

// Take returns and clears the pending fire for a schedule. Reporting consumes
// the entry so a cron reminder's next fire starts clean.
func (l *Log) Take(scheduleID string) (Fire, bool) {
	if l == nil {
		return Fire{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, ok := l.fires[scheduleID]
	if !ok {
		return Fire{}, false
	}
	delete(l.fires, scheduleID)
	for i, id := range l.order {
		if id == scheduleID {
			l.order = append(l.order[:i], l.order[i+1:]...)
			break
		}
	}
	return f, true
}

// ParseTimeInZone parses a user-facing time for a reminder.
//
// Accepts a Go duration ("30m"), an RFC3339 instant, or a bare local datetime
// ("2026-08-11T09:00") which is interpreted in loc. Bare local is the common
// case: a user saying "next Tuesday at 9am" means 9am where they are, and an
// agent that appends a stale UTC offset would fire at the wrong hour.
func ParseTimeInZone(s string, loc *time.Location, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("empty time")
	}
	if loc == nil {
		loc = time.Local
	}
	if d, err := time.ParseDuration(s); err == nil {
		return now.Add(d), nil
	}
	// Zone-carrying formats first: an explicit offset wins over loc.
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	for _, layout := range []string{
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04",
		"2006-01-02 15:04",
		"2006-01-02",
	} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot parse %q as a duration or datetime", s)
}

// LoadLocation resolves an IANA zone name, falling back to server local when
// the name is empty. An unknown name is an error the caller should surface:
// silently firing in the wrong zone is worse than refusing to arm.
func LoadLocation(tz string) (*time.Location, error) {
	if strings.TrimSpace(tz) == "" {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("unknown timezone %q: %w", tz, err)
	}
	return loc, nil
}
