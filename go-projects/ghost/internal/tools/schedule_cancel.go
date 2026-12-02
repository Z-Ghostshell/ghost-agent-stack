package tools

import (
	"context"
	"fmt"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

type ScheduleCancelTool struct {
	sc *ScheduleContext
}

func NewScheduleCancelTool(sc *ScheduleContext) *ScheduleCancelTool {
	return &ScheduleCancelTool{sc: sc}
}

func (t *ScheduleCancelTool) Name() string { return "schedule.cancel" }
func (t *ScheduleCancelTool) Description() string {
	return "Cancel an active schedule by ID"
}

func (t *ScheduleCancelTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"description": "The schedule ID to cancel",
				},
			},
			"required": []string{"id"},
		},
	}
}

func (t *ScheduleCancelTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, _ := params["id"].(string)
	if id == "" {
		return &types.ToolResult{Output: "id is required", ExitCode: 1}, nil
	}

	sc, err := t.sc.Store.Get(ctx, id)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to get schedule: %v", err), ExitCode: 1}, nil
	}
	if sc == nil {
		return &types.ToolResult{Output: fmt.Sprintf("schedule %q not found", id), ExitCode: 1}, nil
	}
	if sc.AgentID != t.sc.AgentID {
		return &types.ToolResult{Output: "you can only cancel your own schedules", ExitCode: 1}, nil
	}

	if err := t.sc.Store.Cancel(ctx, id); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to cancel schedule: %v", err), ExitCode: 1}, nil
	}

	if t.sc.Emitter != nil {
		t.sc.Emitter.Emit(ctx, &types.Event{
			ID:         types.NewEventID(),
			AgentID:    t.sc.AgentID,
			Kind:       types.EventKindScheduleCancel,
			Importance: types.ImportanceNormal,
			Timestamp:  time.Now(),
			Data: map[string]any{
				"schedule_id": id,
				"label":       sc.Label,
			},
		})
	}

	return &types.ToolResult{
		Output:   fmt.Sprintf("Schedule %q cancelled (id=%s)", sc.Label, id),
		ExitCode: 0,
	}, nil
}
