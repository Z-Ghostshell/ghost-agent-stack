package tools

import (
	"context"
	"fmt"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// ScheduleContext bridges schedule tools to the store and calling agent.
type ScheduleContext struct {
	Store   store.ScheduleStore
	AgentID string
	Emitter events.Emitter
}

type ScheduleAtTool struct {
	sc *ScheduleContext
}

func NewScheduleAtTool(sc *ScheduleContext) *ScheduleAtTool {
	return &ScheduleAtTool{sc: sc}
}

func (t *ScheduleAtTool) Name() string { return "schedule.at" }
func (t *ScheduleAtTool) Description() string {
	return "Schedule a one-time wake-up at a specific time or after a duration"
}

func (t *ScheduleAtTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"label": map[string]any{
					"type":        "string",
					"description": "A human-readable name for this schedule",
				},
				"message": map[string]any{
					"type":        "string",
					"description": "Message to deliver when the schedule fires",
				},
				"at": map[string]any{
					"type":        "string",
					"description": "When to fire: ISO 8601 datetime (e.g. '2026-04-02T15:00:00Z') OR Go duration (e.g. '30s', '5m', '2h')",
				},
			},
			"required": []string{"label", "at"},
		},
	}
}

func (t *ScheduleAtTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	label, _ := params["label"].(string)
	if label == "" {
		return &types.ToolResult{Output: "label is required", ExitCode: 1}, nil
	}
	atStr, _ := params["at"].(string)
	if atStr == "" {
		return &types.ToolResult{Output: "at is required", ExitCode: 1}, nil
	}
	message, _ := params["message"].(string)

	fireAt, err := parseTimeOrDuration(atStr)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("invalid 'at' value %q: %v", atStr, err), ExitCode: 1}, nil
	}

	sc := &store.Schedule{
		ID:       types.NewEventID(),
		AgentID:  t.sc.AgentID,
		Kind:     "once",
		Label:    label,
		Message:  message,
		FireAt:   fireAt,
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
			Timestamp:  time.Now(),
			Data: map[string]any{
				"schedule_id": sc.ID,
				"label":       label,
				"kind":        "once",
				"fire_at":     fireAt.Format(time.RFC3339),
			},
		})
	}

	return &types.ToolResult{
		Output:   fmt.Sprintf("Schedule created: %q (id=%s, fires at %s)", label, sc.ID, fireAt.Format(time.RFC3339)),
		ExitCode: 0,
	}, nil
}

func parseTimeOrDuration(s string) (time.Time, error) {
	if d, err := time.ParseDuration(s); err == nil {
		return time.Now().Add(d), nil
	}
	for _, layout := range []string{
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04",
		"2006-01-02 15:04",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot parse as duration or datetime")
}
