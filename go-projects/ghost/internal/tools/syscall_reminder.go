package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/reminder"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/scheduler"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// Reminders are user-facing wake-ups that produce a report the user reads
// later. They ride the schedule registry (a `schedules` row with reminder
// metadata) rather than a parallel table, so they inherit arming, cron
// advance, cancel, and restart survival.
//
// Four tools, two phases:
//
//	set / list / cancel   — manage reminders during an ordinary conversation
//	report                — called by the fired turn to deliver the report
//
// syscall.reminder.report is the one that differs from schedule.*: it persists
// the markdown before broadcasting, because the canvas envelope is dropped
// when no client is connected and a reminder that fires overnight must still
// be there in the morning.

const (
	reminderLabelMax    = 200
	reminderBriefMax    = 4000
	reminderMarkdownMax = 64 * 1024
	// maxReminderList caps the listing so a chatty agent cannot blow its own
	// context on reminder bookkeeping.
	maxReminderList = 50
)

// ReminderContext bridges reminder tools to the stores and calling agent.
type ReminderContext struct {
	Schedules store.ScheduleStore
	Reports   store.ReminderReportStore
	AgentID   string
	Emitter   events.Emitter
	// Fires carries the true due time from the scheduler to the report tool.
	Fires *reminder.Log
	// DefaultTZ is the zone reminders are interpreted in when the agent does
	// not name one. Empty means server local.
	DefaultTZ string
}

// resolveLocation picks the zone for a reminder: explicit wins, then the
// context default, then server local.
func (rc *ReminderContext) resolveLocation(tz string) (*time.Location, string, error) {
	name := strings.TrimSpace(tz)
	if name == "" {
		name = strings.TrimSpace(rc.DefaultTZ)
	}
	loc, err := reminder.LoadLocation(name)
	if err != nil {
		return nil, "", err
	}
	return loc, name, nil
}

// ---------------------------------------------------------------- set

type SyscallReminderSetTool struct {
	rc *ReminderContext
}

func NewSyscallReminderSetTool(rc *ReminderContext) *SyscallReminderSetTool {
	return &SyscallReminderSetTool{rc: rc}
}

func (t *SyscallReminderSetTool) Name() string { return "syscall.reminder.set" }
func (t *SyscallReminderSetTool) Description() string {
	return "Set a reminder that wakes you later to research and report back to the user. Use `at` for a one-time reminder or `cron` for a recurring one"
}

func (t *SyscallReminderSetTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"label": map[string]any{
					"type":        "string",
					"description": "Short name the user will see, e.g. 'Acme renewal check'",
				},
				"brief": map[string]any{
					"type": "string",
					"description": "What you should do when this fires, written to your future self. " +
						"Be specific about what to look up and what the user wants to know — you will " +
						"have no memory of this conversation.",
				},
				"at": map[string]any{
					"type": "string",
					"description": "One-time: local datetime 'YYYY-MM-DDTHH:MM' (interpreted in `tz`), " +
						"an RFC3339 instant, or a duration like '30m' / '2h'. Resolve relative dates " +
						"like 'next Tuesday' yourself against the current time in your briefing.",
				},
				"cron": map[string]any{
					"type": "string",
					"description": "Recurring: 5-field cron 'min hour dom month dow' in `tz`, " +
						"e.g. '0 9 * * 2' for every Tuesday at 9am. Mutually exclusive with `at`.",
				},
				"tz": map[string]any{
					"type":        "string",
					"description": "IANA timezone the user is in, e.g. 'America/Los_Angeles'. Defaults to the server zone.",
				},
			},
			"required": []string{"label", "brief"},
		},
	}
}

func (t *SyscallReminderSetTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	label := clip(strings.TrimSpace(stringParam(params, "label")), reminderLabelMax)
	if label == "" {
		return &types.ToolResult{Output: "label is required", ExitCode: 1}, nil
	}
	brief := clip(strings.TrimSpace(stringParam(params, "brief")), reminderBriefMax)
	if brief == "" {
		return &types.ToolResult{
			Output: "brief is required — describe what you should do when this fires, " +
				"since you will not remember this conversation",
			ExitCode: 1,
		}, nil
	}

	atStr := strings.TrimSpace(stringParam(params, "at"))
	cronExpr := strings.TrimSpace(stringParam(params, "cron"))
	switch {
	case atStr == "" && cronExpr == "":
		return &types.ToolResult{Output: "one of 'at' or 'cron' is required", ExitCode: 1}, nil
	case atStr != "" && cronExpr != "":
		return &types.ToolResult{Output: "'at' and 'cron' are mutually exclusive — pass one", ExitCode: 1}, nil
	}

	loc, tzName, err := t.rc.resolveLocation(stringParam(params, "tz"))
	if err != nil {
		return &types.ToolResult{Output: err.Error(), ExitCode: 1}, nil
	}

	now := time.Now()
	sc := &store.Schedule{
		ID:       types.NewEventID(),
		AgentID:  t.rc.AgentID,
		Label:    label,
		Status:   "armed",
		Metadata: map[string]any{},
	}

	if cronExpr != "" {
		// robfig parses in UTC unless told otherwise; the TZ= prefix is its
		// own supported syntax and is what makes "9am every Tuesday" mean 9am
		// where the user lives rather than 9am UTC.
		expr := cronExpr
		if tzName != "" && !strings.HasPrefix(expr, "TZ=") && !strings.HasPrefix(expr, "CRON_TZ=") {
			expr = "TZ=" + tzName + " " + expr
		}
		next, err := scheduler.NextCronTime(expr, now)
		if err != nil {
			return &types.ToolResult{
				Output:   fmt.Sprintf("invalid cron %q: %v (expected 5 fields: min hour dom month dow)", cronExpr, err),
				ExitCode: 1,
			}, nil
		}
		sc.Kind = "cron"
		sc.CronExpr = expr
		sc.FireAt = next
	} else {
		fireAt, err := reminder.ParseTimeInZone(atStr, loc, now)
		if err != nil {
			return &types.ToolResult{Output: fmt.Sprintf("invalid 'at' value: %v", err), ExitCode: 1}, nil
		}
		if fireAt.Before(now) {
			return &types.ToolResult{
				Output: fmt.Sprintf("that time is in the past (%s). Check today's date in your briefing and pick a future time.",
					fireAt.In(loc).Format("Mon 2 Jan 2006 15:04 MST")),
				ExitCode: 1,
			}, nil
		}
		sc.Kind = "once"
		sc.FireAt = fireAt
	}

	reminder.Apply(sc, reminder.Spec{Brief: brief, TZ: tzName})

	if err := t.rc.Schedules.Create(ctx, sc); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to create reminder: %v", err), ExitCode: 1}, nil
	}

	if t.rc.Emitter != nil {
		t.rc.Emitter.Emit(ctx, &types.Event{
			ID:         types.NewEventID(),
			AgentID:    t.rc.AgentID,
			Kind:       types.EventKindScheduleCreate,
			Importance: types.ImportanceNormal,
			Timestamp:  now,
			Data: map[string]any{
				"schedule_id": sc.ID,
				"label":       label,
				"kind":        sc.Kind,
				"reminder":    true,
				"fire_at":     sc.FireAt.Format(time.RFC3339),
			},
		})
	}

	when := sc.FireAt.In(loc).Format("Mon 2 Jan 2006 15:04 MST")
	if sc.Kind == "cron" {
		return &types.ToolResult{
			Output: fmt.Sprintf("Reminder set: %q (id=%s, recurring %s, next %s). "+
				"Tell the user in plain language when it will fire.", label, sc.ID, cronExpr, when),
			ExitCode: 0,
		}, nil
	}
	return &types.ToolResult{
		Output: fmt.Sprintf("Reminder set: %q (id=%s, fires %s). "+
			"Tell the user in plain language when it will fire.", label, sc.ID, when),
		ExitCode: 0,
	}, nil
}

// ---------------------------------------------------------------- list

type SyscallReminderListTool struct {
	rc *ReminderContext
}

func NewSyscallReminderListTool(rc *ReminderContext) *SyscallReminderListTool {
	return &SyscallReminderListTool{rc: rc}
}

func (t *SyscallReminderListTool) Name() string { return "syscall.reminder.list" }
func (t *SyscallReminderListTool) Description() string {
	return "List the reminders you have set for this user, soonest first"
}

func (t *SyscallReminderListTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (t *SyscallReminderListTool) Execute(ctx context.Context, _ map[string]any) (*types.ToolResult, error) {
	rows, err := t.rc.Schedules.ListByAgent(ctx, t.rc.AgentID, []string{"armed"})
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to list reminders: %v", err), ExitCode: 1}, nil
	}

	sortSchedulesByFireAt(rows)

	var b strings.Builder
	b.WriteString("| id | label | when | what it will do |\n|---|---|---|---|\n")
	count := 0
	for _, sc := range rows {
		spec, ok := reminder.FromSchedule(sc)
		if !ok {
			// A plain schedule (e.g. the nightly organize cron). Not a
			// reminder the user set, so not this tool's business.
			continue
		}
		if count >= maxReminderList {
			break
		}
		loc, err := reminder.LoadLocation(spec.TZ)
		if err != nil {
			loc = time.Local
		}
		when := sc.FireAt.In(loc).Format("Mon 2 Jan 15:04 MST")
		if sc.Kind == "cron" {
			when = fmt.Sprintf("%s (next %s)", strings.TrimPrefix(sc.CronExpr, "TZ="+spec.TZ+" "), when)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n",
			sc.ID, mdCell(sc.Label), mdCell(when), mdCell(spec.Brief))
		count++
	}
	if count == 0 {
		return &types.ToolResult{Output: "No reminders set.", ExitCode: 0}, nil
	}
	return &types.ToolResult{Output: b.String(), ExitCode: 0}, nil
}

// mdCell keeps a value from breaking the markdown table it is rendered into.
func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\n", " ")
	return clip(s, 200)
}

// ---------------------------------------------------------------- cancel

type SyscallReminderCancelTool struct {
	rc *ReminderContext
}

func NewSyscallReminderCancelTool(rc *ReminderContext) *SyscallReminderCancelTool {
	return &SyscallReminderCancelTool{rc: rc}
}

func (t *SyscallReminderCancelTool) Name() string { return "syscall.reminder.cancel" }
func (t *SyscallReminderCancelTool) Description() string {
	return "Cancel a reminder you set. Call syscall.reminder.list first to get the id"
}

func (t *SyscallReminderCancelTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"description": "Reminder id from syscall.reminder.list",
				},
			},
			"required": []string{"id"},
		},
	}
}

func (t *SyscallReminderCancelTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id := strings.TrimSpace(stringParam(params, "id"))
	if id == "" {
		return &types.ToolResult{Output: "id is required", ExitCode: 1}, nil
	}

	sc, err := t.rc.Schedules.Get(ctx, id)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to look up reminder: %v", err), ExitCode: 1}, nil
	}
	if sc == nil {
		return &types.ToolResult{Output: fmt.Sprintf("no reminder with id %q", id), ExitCode: 1}, nil
	}
	if sc.AgentID != t.rc.AgentID {
		return &types.ToolResult{Output: "you can only cancel your own reminders", ExitCode: 1}, nil
	}
	if _, ok := reminder.FromSchedule(sc); !ok {
		// Refuse rather than silently cancelling an operational schedule the
		// user never set and cannot see.
		return &types.ToolResult{Output: fmt.Sprintf("%q is not a reminder", id), ExitCode: 1}, nil
	}

	if err := t.rc.Schedules.Cancel(ctx, id); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to cancel reminder: %v", err), ExitCode: 1}, nil
	}

	if t.rc.Emitter != nil {
		t.rc.Emitter.Emit(ctx, &types.Event{
			ID:         types.NewEventID(),
			AgentID:    t.rc.AgentID,
			Kind:       types.EventKindScheduleCancel,
			Importance: types.ImportanceNormal,
			Timestamp:  time.Now(),
			Data:       map[string]any{"schedule_id": id, "label": sc.Label, "reminder": true},
		})
	}
	return &types.ToolResult{Output: fmt.Sprintf("Reminder cancelled: %q", sc.Label), ExitCode: 0}, nil
}

// ---------------------------------------------------------------- report

// reminderReportResult is the envelope payload the client renders. It mirrors
// canvasSetResult but adds the identity and timing the report view shows.
type reminderReportResult struct {
	ReportID   string `json:"report_id"`
	ScheduleID string `json:"schedule_id,omitempty"`
	Label      string `json:"label"`
	Markdown   string `json:"markdown"`
	DueAt      string `json:"due_at"`
	Late       bool   `json:"late"`
	TZ         string `json:"tz,omitempty"`
}

type SyscallReminderReportTool struct {
	rc *ReminderContext
}

func NewSyscallReminderReportTool(rc *ReminderContext) *SyscallReminderReportTool {
	return &SyscallReminderReportTool{rc: rc}
}

func (t *SyscallReminderReportTool) Name() string { return "syscall.reminder.report" }
func (t *SyscallReminderReportTool) Description() string {
	return "Deliver the report for a reminder that just fired. Saves it and shows it to the user on the reminder canvas"
}

func (t *SyscallReminderReportTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"schedule_id": map[string]any{
					"type":        "string",
					"description": "The schedule_id from the reminder trigger message",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "Headline for the report. Defaults to the reminder's label",
				},
				"markdown": map[string]any{
					"type": "string",
					"description": "The report body in markdown. Lead with what the user needs to know, " +
						"not with a restatement of the reminder",
				},
			},
			"required": []string{"schedule_id", "markdown"},
		},
	}
}

func (t *SyscallReminderReportTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	scheduleID := strings.TrimSpace(stringParam(params, "schedule_id"))
	if scheduleID == "" {
		return &types.ToolResult{Output: "schedule_id is required (copy it from the reminder trigger message)", ExitCode: 1}, nil
	}
	markdown := strings.TrimSpace(stringParam(params, "markdown"))
	if markdown == "" {
		return &types.ToolResult{Output: "markdown is required and must be non-empty", ExitCode: 1}, nil
	}
	markdown = clip(markdown, reminderMarkdownMax)

	now := time.Now()
	// Prefer the scheduler's record of this fire; it is the only place the
	// true due time survives. Falling back to now keeps a report that arrives
	// after a restart honest rather than absent.
	fire, ok := t.rc.Fires.Take(scheduleID)
	if !ok {
		fire = reminder.Fire{ScheduleID: scheduleID, DueAt: now}
		if sc, err := t.rc.Schedules.Get(ctx, scheduleID); err == nil && sc != nil {
			if sc.AgentID != t.rc.AgentID {
				return &types.ToolResult{Output: "you can only report on your own reminders", ExitCode: 1}, nil
			}
			fire.Label = sc.Label
			if spec, isReminder := reminder.FromSchedule(sc); isReminder {
				fire.TZ = spec.TZ
			}
		}
	}

	title := clip(strings.TrimSpace(stringParam(params, "title")), reminderLabelMax)
	if title == "" {
		title = fire.Label
	}
	if title == "" {
		title = "Reminder"
	}

	rep := &store.ReminderReport{
		ID:         types.NewEventID(),
		ScheduleID: scheduleID,
		AgentID:    t.rc.AgentID,
		Label:      title,
		Markdown:   markdown,
		DueAt:      fire.DueAt,
		Late:       fire.Late,
		TZ:         fire.TZ,
	}
	// Persist before broadcasting: the envelope is best-effort and dropped
	// when no client is connected, so the row is what makes an overnight
	// reminder survive until morning.
	if err := t.rc.Reports.Create(ctx, rep); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to save reminder report: %v", err), ExitCode: 1}, nil
	}

	b, err := json.Marshal(reminderReportResult{
		ReportID:   rep.ID,
		ScheduleID: scheduleID,
		Label:      title,
		Markdown:   markdown,
		DueAt:      rep.DueAt.Format(time.RFC3339),
		Late:       rep.Late,
		TZ:         rep.TZ,
	})
	if err != nil {
		return &types.ToolResult{Output: "reminder report: " + err.Error(), ExitCode: 1}, nil
	}
	return &types.ToolResult{Output: string(b), ExitCode: 0}, nil
}

// sortSchedulesByFireAt keeps listings deterministic when a store returns rows
// in an unspecified order.
func sortSchedulesByFireAt(rows []*store.Schedule) {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].FireAt.Before(rows[j].FireAt) })
}
