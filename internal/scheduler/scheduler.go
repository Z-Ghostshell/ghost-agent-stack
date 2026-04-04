package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/Z-Ghostshell/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost/pkg/types"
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
		parser:   cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow),
	}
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
	content := "[schedule] " + sc.Label
	if sc.Message != "" {
		content += ": " + sc.Message
	}

	s.sender.SendMessage(sc.AgentID, "schedule", content)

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
			},
		})
	}

	slog.Info("schedule fired", "id", sc.ID, "agent", sc.AgentID, "label", sc.Label, "kind", sc.Kind)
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
