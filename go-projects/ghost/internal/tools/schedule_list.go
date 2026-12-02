package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

type ScheduleListTool struct {
	sc *ScheduleContext
}

func NewScheduleListTool(sc *ScheduleContext) *ScheduleListTool {
	return &ScheduleListTool{sc: sc}
}

func (t *ScheduleListTool) Name() string { return "schedule.list" }
func (t *ScheduleListTool) Description() string {
	return "List your active schedules (timers and cron jobs)"
}

func (t *ScheduleListTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"status": map[string]any{
					"type":        "string",
					"description": "Comma-separated statuses to filter by (e.g. 'armed,fired'). Defaults to 'armed'.",
				},
			},
		},
	}
}

func (t *ScheduleListTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	statuses := []string{"armed"}
	if s, ok := params["status"].(string); ok && s != "" {
		statuses = nil
		for _, st := range strings.Split(s, ",") {
			st = strings.TrimSpace(st)
			if st != "" {
				statuses = append(statuses, st)
			}
		}
	}

	schedules, err := t.sc.Store.ListByAgent(ctx, t.sc.AgentID, statuses)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to list schedules: %v", err), ExitCode: 1}, nil
	}

	if len(schedules) == 0 {
		return &types.ToolResult{Output: "No schedules found.", ExitCode: 0}, nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "| ID | Label | Kind | Status | Fire At | Cron |\n")
	fmt.Fprintf(&b, "|----|-------|------|--------|---------|------|\n")
	for _, sc := range schedules {
		cronCol := ""
		if sc.CronExpr != "" {
			cronCol = sc.CronExpr
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
			sc.ID, sc.Label, sc.Kind, sc.Status, sc.FireAt.Format(time.RFC3339), cronCol)
	}
	fmt.Fprintf(&b, "\nTotal: %d schedules\n", len(schedules))

	return &types.ToolResult{Output: b.String(), ExitCode: 0}, nil
}
