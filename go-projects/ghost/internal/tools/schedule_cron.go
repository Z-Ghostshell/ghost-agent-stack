package tools

import (
	"context"
	"fmt"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/scheduler"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

type ScheduleCronTool struct {
	sc *ScheduleContext
}

func NewScheduleCronTool(sc *ScheduleContext) *ScheduleCronTool {
	return &ScheduleCronTool{sc: sc}
}

func (t *ScheduleCronTool) Name() string { return "schedule.cron" }
func (t *ScheduleCronTool) Description() string {
	return "Schedule a recurring wake-up on a cron expression"
}

func (t *ScheduleCronTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"label": map[string]any{
					"type":        "string",
					"description": "A human-readable name for this cron schedule",
				},
				"message": map[string]any{
					"type":        "string",
					"description": "Message to deliver each time the schedule fires",
				},
				"schedule": map[string]any{
					"type":        "string",
					"description": "Cron expression (e.g. '0 9 * * MON' for every Monday at 9am)",
				},
			},
			"required": []string{"label", "schedule"},
		},
	}
}

func (t *ScheduleCronTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	label, _ := params["label"].(string)
	if label == "" {
		return &types.ToolResult{Output: "label is required", ExitCode: 1}, nil
	}
	cronExpr, _ := params["schedule"].(string)
	if cronExpr == "" {
		return &types.ToolResult{Output: "schedule is required", ExitCode: 1}, nil
	}
	message, _ := params["message"].(string)

	now := time.Now()
	nextFire, err := scheduler.NextCronTime(cronExpr, now)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("invalid cron expression %q: %v", cronExpr, err), ExitCode: 1}, nil
	}

	sc := &store.Schedule{
		ID:       types.NewEventID(),
		AgentID:  t.sc.AgentID,
		Kind:     "cron",
		Label:    label,
		Message:  message,
		FireAt:   nextFire,
		CronExpr: cronExpr,
		Status:   "armed",
		Metadata: map[string]any{},
	}

	if err := t.sc.Store.Create(ctx, sc); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to create schedule: %v", err), ExitCode: 1}, nil
	}

	if t.sc.Emitter != nil {
		t.sc.Emitter.Emit(ctx, &types.Event{
			ID:         types.NewEventID(),
			AgentID:    t.sc.AgentID,
			Kind:       types.EventKindScheduleCreate,
			Importance: types.ImportanceNormal,
			Timestamp:  now,
			Data: map[string]any{
				"schedule_id": sc.ID,
				"label":       label,
				"kind":        "cron",
				"cron_expr":   cronExpr,
				"next_fire":   nextFire.Format(time.RFC3339),
			},
		})
	}

	return &types.ToolResult{
		Output:   fmt.Sprintf("Cron schedule created: %q (id=%s, cron=%q, next fire at %s)", label, sc.ID, cronExpr, nextFire.Format(time.RFC3339)),
		ExitCode: 0,
	}, nil
}
