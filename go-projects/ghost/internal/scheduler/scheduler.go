package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/reminder"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// AgentSender abstracts the ability to deliver a message to an agent's inbox.
type AgentSender interface {
	SendMessage(agentID, senderID, content string)
}

// Scheduler polls the schedule store on a tick and fires due schedules
// as synthetic inbox messages to the owning agent.
type Scheduler struct {
	store    store.ScheduleStore
	sender   AgentSender
	emitter  events.Emitter
	interval time.Duration
	parser   cron.Parser
	// fires records reminder deliveries so syscall.reminder.report can recover
	// the true due time. Optional: a nil log degrades reports to using their
	// own arrival time.
	fires *reminder.Log
}

func New(st store.ScheduleStore, sender AgentSender, emitter events.Emitter, interval time.Duration) *Scheduler {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	return &Scheduler{
		store:    st,
		sender:   sender,
		emitter:  emitter,
		interval: interval,
		// A leading TZ=/CRON_TZ= is stripped by the parser regardless of
		// options, which is what lets a reminder set as "9am Tuesday" fire at
		// 9am in the user's zone rather than 9am UTC.
		parser: cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow),
	}
}

// WithReminderLog attaches the log the reminder report tool reads from.
func (s *Scheduler) WithReminderLog(l *reminder.Log) *Scheduler {
	s.fires = l
	return s
}

// Run starts the scheduler loop. Blocks until ctx is cancelled.
func (s *Scheduler) Run(ctx context.Context) error {
	slog.Info("scheduler started", "interval", s.interval)
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			slog.Info("scheduler stopped")
			return nil
		case <-ticker.C:
			s.evaluate(ctx)
		}
	}
}

func (s *Scheduler) evaluate(ctx context.Context) {
	now := time.Now()
	due, err := s.store.ListDue(ctx, now)
	if err != nil {
		slog.Error("scheduler: list due schedules", "error", err)
		return
	}
	for _, sc := range due {
		s.fire(ctx, sc, now)
	}
}

func (s *Scheduler) fire(ctx context.Context, sc *store.Schedule, now time.Time) {
	dueAt := sc.FireAt
	// A reminder that comes due while the machine is asleep fires on the next
	// tick after wake. Saying so beats delivering a stale report as if it were
	// timely; the tick interval and agent boot make a small gap ordinary.
	late := now.Sub(dueAt) > reminder.LateThreshold

	content := "[schedule] " + sc.Label
	if sc.Message != "" {
		content += ": " + sc.Message
	}
	senderID := "schedule"

	if spec, isReminder := reminder.FromSchedule(sc); isReminder {
		content = reminder.FireContent(sc, spec, late)
		senderID = "reminder"
		s.fires.Record(reminder.Fire{
			ScheduleID: sc.ID,
			Label:      sc.Label,
			DueAt:      dueAt,
			Late:       late,
			TZ:         spec.TZ,
		})
	}

	s.sender.SendMessage(sc.AgentID, senderID, content)

	switch sc.Kind {
	case "once":
		if err := s.store.MarkFired(ctx, sc.ID, now); err != nil {
			slog.Error("scheduler: mark fired", "id", sc.ID, "error", err)
		}
	case "cron":
		next, err := s.nextCronTime(sc.CronExpr, now)
		if err != nil {
			slog.Error("scheduler: compute next cron time", "id", sc.ID, "cron", sc.CronExpr, "error", err)
			return
		}
		if err := s.store.UpdateFireAt(ctx, sc.ID, next); err != nil {
			slog.Error("scheduler: update fire_at", "id", sc.ID, "error", err)
		}
	}

	if s.emitter != nil {
		s.emitter.Emit(ctx, &types.Event{
			ID:         types.NewEventID(),
			AgentID:    sc.AgentID,
			Kind:       types.EventKindScheduleFire,
			Importance: types.ImportanceNormal,
			Timestamp:  now,
			Data: map[string]any{
				"schedule_id": sc.ID,
				"label":       sc.Label,
				"kind":        sc.Kind,
				"reminder":    senderID == "reminder",
				"late":        late,
				"due_at":      dueAt.Format(time.RFC3339),
			},
		})
	}

	slog.Info("schedule fired", "id", sc.ID, "agent", sc.AgentID, "label", sc.Label,
		"kind", sc.Kind, "reminder", senderID == "reminder", "late", late)
}

func (s *Scheduler) nextCronTime(expr string, after time.Time) (time.Time, error) {
	sched, err := s.parser.Parse(expr)
	if err != nil {
		return time.Time{}, err
	}
	return sched.Next(after), nil
}

// NextCronTime computes the next fire time for a cron expression after a given time.
// Exported for use by schedule tools when creating cron schedules.
func NextCronTime(expr string, after time.Time) (time.Time, error) {
	p := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	sched, err := p.Parse(expr)
	if err != nil {
		return time.Time{}, err
	}
	return sched.Next(after), nil
}
