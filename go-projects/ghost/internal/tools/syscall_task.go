package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tasks"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// TaskContext bridges task syscall tools to the store, task catalog, and calling agent.
type TaskContext struct {
	Store   store.TaskStore
	Catalog *tasks.Catalog
	AgentID string
	Emitter events.Emitter // optional; when set, task mutations emit events
}

const defaultMaxAttempts = 3

// dailyExecutiveSummaryTemplate is the task template for an executive-assistant
// daily email. syscall.task.createself allows at most one new task per UTC calendar day
// once a finished task with this template exists for the same owner (see createself).
const dailyExecutiveSummaryTemplate = "daily-executive-summary"

// taskTemplateAliases maps common model abbreviations/typos to catalog template names.
var taskTemplateAliases = map[string]string{
	"security-ops-t": "security-ops-triage",
}

func resolveTaskTemplateName(name string) string {
	name = strings.TrimSpace(name)
	if canon, ok := taskTemplateAliases[name]; ok {
		return canon
	}
	return name
}

// dailyExecutiveSummaryAlreadySentTodayUTC reports whether t is a finished daily summary
// task whose UpdatedAt falls on the same UTC calendar day as now.
func dailyExecutiveSummaryAlreadySentTodayUTC(now time.Time, t *store.Task) bool {
	if t.Template != dailyExecutiveSummaryTemplate || t.Status != "finished" {
		return false
	}
	u := t.UpdatedAt.UTC()
	n := now.UTC()
	return u.Year() == n.Year() && u.Month() == n.Month() && u.Day() == n.Day()
}

// taskMaxAttempts returns the maximum number of todo→wip transitions allowed
// for a task. Uses metadata["max_attempts"] if set by the template, otherwise
// falls back to the system default.
func taskMaxAttempts(task *store.Task) int {
	if v, ok := task.Metadata["max_attempts"]; ok {
		switch n := v.(type) {
		case float64:
			return int(n)
		case int:
			return n
		}
	}
	return defaultMaxAttempts
}

// --- syscall.task.create ---

type SyscallTaskCreateTool struct {
	tc *TaskContext
}

func NewSyscallTaskCreateTool(tc *TaskContext) *SyscallTaskCreateTool {
	return &SyscallTaskCreateTool{tc: tc}
}

func (t *SyscallTaskCreateTool) Name() string { return "syscall.task.create" }
func (t *SyscallTaskCreateTool) Description() string {
	return "Create a task and assign it to an agent. Provide owner_id to assign to another agent, or omit to assign to yourself."
}

func (t *SyscallTaskCreateTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title": map[string]any{
					"type":        "string",
					"description": "Short title for the task",
				},
				"description": map[string]any{
					"type":        "string",
					"description": "Detailed description of what needs to be done",
				},
				"owner_id": map[string]any{
					"type":        "string",
					"description": "Agent ID to assign the task to (defaults to self)",
				},
				"template": map[string]any{
					"type":        "string",
					"description": "Task template name (e.g. 'business-website-initial'). Immutable after creation.",
				},
				"priority": map[string]any{
					"type":        "integer",
					"description": "Priority (higher = more important, default 0)",
				},
			},
			"required": []string{"title"},
		},
	}
}

func (t *SyscallTaskCreateTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	title, _ := params["title"].(string)
	if title == "" {
		return &types.ToolResult{Output: "title is required", ExitCode: 1}, nil
	}

	description, _ := params["description"].(string)
	ownerID, _ := params["owner_id"].(string)
	if ownerID == "" {
		ownerID = t.tc.AgentID
	}
	template, _ := params["template"].(string)
	template = resolveTaskTemplateName(template)

	var tmpl *tasks.TaskTemplate
	if template != "" && t.tc.Catalog != nil {
		var ok bool
		tmpl, ok = t.tc.Catalog.Get(template)
		if !ok {
			return &types.ToolResult{Output: fmt.Sprintf("task template %q not found in catalog", template), ExitCode: 1}, nil
		}
	}

	priority := 0
	if p, ok := params["priority"].(float64); ok {
		priority = int(p)
	}

	status := "todo"
	if tmpl != nil && tmpl.HasIntake {
		status = "intake"
	}

	meta := map[string]any{}
	if tmpl != nil && tmpl.MaxAttempts > 0 {
		meta["max_attempts"] = tmpl.MaxAttempts
	}

	task := &store.Task{
		ID:          types.NewEventID(),
		OwnerID:     ownerID,
		CreatedBy:   t.tc.AgentID,
		Template:    template,
		Title:       title,
		Description: description,
		Status:      status,
		Priority:    priority,
		Metadata:    meta,
		IntakeData:  map[string]any{},
	}

	if err := t.tc.Store.Create(ctx, task); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to create task: %v", err), ExitCode: 1}, nil
	}

	if t.tc.Emitter != nil {
		t.tc.Emitter.Emit(ctx, &types.Event{
			ID:         types.NewEventID(),
			AgentID:    t.tc.AgentID,
			Kind:       types.EventKindTaskCreate,
			Importance: types.ImportanceHigh,
			Timestamp:  time.Now(),
			Data: map[string]any{
				"task_id":    task.ID,
				"title":      title,
				"owner_id":   ownerID,
				"created_by": t.tc.AgentID,
				"priority":   priority,
			},
		})
	}

	return &types.ToolResult{
		Output:   fmt.Sprintf("Task created: %s (id=%s, owner=%s, status=%s, priority=%d)", title, task.ID, ownerID, status, priority),
		ExitCode: 0,
	}, nil
}

// --- syscall.task.list ---

type SyscallTaskListTool struct {
	tc *TaskContext
}

func NewSyscallTaskListTool(tc *TaskContext) *SyscallTaskListTool {
	return &SyscallTaskListTool{tc: tc}
}

func (t *SyscallTaskListTool) Name() string { return "syscall.task.list" }
func (t *SyscallTaskListTool) Description() string {
	return "List tasks (ID, title, status, template, updated time). Defaults to your own tasks. Filter by status."
}

func (t *SyscallTaskListTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"owner_id": map[string]any{
					"type":        "string",
					"description": "Agent ID to list tasks for (defaults to self)",
				},
				"status": map[string]any{
					"type":        "string",
					"description": "Comma-separated statuses to filter by (e.g. 'todo,wip'). Omit for all.",
				},
			},
		},
	}
}

func (t *SyscallTaskListTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	ownerID, _ := params["owner_id"].(string)
	if ownerID == "" {
		ownerID = t.tc.AgentID
	}

	var statuses []string
	if s, ok := params["status"].(string); ok && s != "" {
		for _, st := range strings.Split(s, ",") {
			st = strings.TrimSpace(st)
			if st != "" {
				statuses = append(statuses, st)
			}
		}
	}

	taskList, err := t.tc.Store.List(ctx, ownerID, statuses)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to list tasks: %v", err), ExitCode: 1}, nil
	}

	if len(taskList) == 0 {
		return &types.ToolResult{Output: "No tasks found.", ExitCode: 0}, nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "| ID | Title | Status | Template | Updated (UTC) |\n")
	fmt.Fprintf(&b, "|----|-------|--------|----------|---------------|\n")
	for _, task := range taskList {
		tmpl := task.Template
		if tmpl == "" {
			tmpl = "-"
		}
		updated := task.UpdatedAt.UTC().Format("2006-01-02 15:04:05")
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", task.ID, task.Title, task.Status, tmpl, updated)
	}
	fmt.Fprintf(&b, "\nTotal: %d tasks\n", len(taskList))

	return &types.ToolResult{Output: b.String(), ExitCode: 0}, nil
}

// --- syscall.task.brief ---

type SyscallTaskBriefTool struct {
	tc *TaskContext
}

func NewSyscallTaskBriefTool(tc *TaskContext) *SyscallTaskBriefTool {
	return &SyscallTaskBriefTool{tc: tc}
}

func (t *SyscallTaskBriefTool) Name() string { return "syscall.task.brief" }
func (t *SyscallTaskBriefTool) Description() string {
	return "Get a task's title and description without loading the full template"
}

func (t *SyscallTaskBriefTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"description": "The task ID",
				},
			},
			"required": []string{"id"},
		},
	}
}

func (t *SyscallTaskBriefTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, _ := params["id"].(string)
	if id == "" {
		return &types.ToolResult{Output: "task id is required", ExitCode: 1}, nil
	}

	task, err := t.tc.Store.Get(ctx, id)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to get task: %v", err), ExitCode: 1}, nil
	}
	if task == nil {
		return &types.ToolResult{Output: fmt.Sprintf("task %q not found", id), ExitCode: 1}, nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", task.Title)
	fmt.Fprintf(&b, "- **Status**: %s\n", task.Status)
	if task.Template != "" {
		fmt.Fprintf(&b, "- **Template**: %s\n", task.Template)
	}
	if task.Description != "" {
		fmt.Fprintf(&b, "\n%s\n", task.Description)
	}

	return &types.ToolResult{Output: b.String(), ExitCode: 0}, nil
}

// --- syscall.task.get ---

type SyscallTaskGetTool struct {
	tc *TaskContext
}

func NewSyscallTaskGetTool(tc *TaskContext) *SyscallTaskGetTool {
	return &SyscallTaskGetTool{tc: tc}
}

func (t *SyscallTaskGetTool) Name() string { return "syscall.task.get" }
func (t *SyscallTaskGetTool) Description() string {
	return "Get full details of a task by ID, including template instructions if the task has one"
}

func (t *SyscallTaskGetTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"description": "The task ID",
				},
			},
			"required": []string{"id"},
		},
	}
}

func (t *SyscallTaskGetTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, _ := params["id"].(string)
	if id == "" {
		return &types.ToolResult{Output: "task id is required", ExitCode: 1}, nil
	}

	task, err := t.tc.Store.Get(ctx, id)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to get task: %v", err), ExitCode: 1}, nil
	}
	if task == nil {
		return &types.ToolResult{Output: fmt.Sprintf("task %q not found", id), ExitCode: 1}, nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", task.Title)
	fmt.Fprintf(&b, "- **ID**: %s\n", task.ID)
	fmt.Fprintf(&b, "- **Status**: %s\n", task.Status)
	fmt.Fprintf(&b, "- **Priority**: %d\n", task.Priority)
	fmt.Fprintf(&b, "- **Owner**: %s\n", task.OwnerID)
	fmt.Fprintf(&b, "- **Created by**: %s\n", task.CreatedBy)
	fmt.Fprintf(&b, "- **Created**: %s\n", task.CreatedAt.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "- **Updated**: %s\n", task.UpdatedAt.Format("2006-01-02 15:04:05"))
	if task.Template != "" {
		fmt.Fprintf(&b, "- **Template**: %s\n", task.Template)
	}
	if task.Description != "" {
		fmt.Fprintf(&b, "\n## Description\n\n%s\n", task.Description)
	}
	if len(task.Metadata) > 0 {
		metaJSON, err := json.MarshalIndent(task.Metadata, "", "  ")
		if err == nil {
			fmt.Fprintf(&b, "\n## Metadata\n\n```json\n%s\n```\n", metaJSON)
		}
	}

	if task.Template != "" && t.tc.Catalog != nil {
		if tmpl, ok := t.tc.Catalog.Get(task.Template); ok {
			if tmpl.Body != "" {
				fmt.Fprintf(&b, "\n## Task Instructions\n\n%s\n", tmpl.Body)
			}
			if tmpl.HasIntake {
				fmt.Fprintf(&b, "\n## Intake\n\n")
				if task.Status == "intake" {
					missing := tmpl.MissingIntakeFields(task.IntakeData)
					fmt.Fprintf(&b, "**Status**: collecting (%d of %d required fields filled)\n\n", len(tmpl.RequiredIntakeFields())-len(missing), len(tmpl.RequiredIntakeFields()))
					if len(missing) > 0 {
						fmt.Fprintf(&b, "**Missing fields**: %s\n\n", strings.Join(missing, ", "))
					}
				} else {
					fmt.Fprintf(&b, "**Status**: complete\n\n")
				}
				for _, f := range tmpl.IntakeFields {
					req := ""
					if f.Required {
						req = " (required)"
					}
					val := ""
					if v, ok := task.IntakeData[f.Name]; ok && v != nil {
						val = fmt.Sprintf(" = %v", v)
					}
					fmt.Fprintf(&b, "- **%s**%s: %s%s\n", f.Name, req, f.Prompt, val)
				}
			}
		}
	}

	return &types.ToolResult{Output: b.String(), ExitCode: 0}, nil
}

// --- syscall.task.getself ---

type SyscallTaskGetSelfTool struct {
	tc *TaskContext
}

func NewSyscallTaskGetSelfTool(tc *TaskContext) *SyscallTaskGetSelfTool {
	return &SyscallTaskGetSelfTool{tc: tc}
}

func (t *SyscallTaskGetSelfTool) Name() string { return "syscall.task.getself" }
func (t *SyscallTaskGetSelfTool) Description() string {
	return "Get full details of one of your own tasks, including template instructions and intake data"
}

func (t *SyscallTaskGetSelfTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"description": "The task ID",
				},
			},
			"required": []string{"id"},
		},
	}
}

func (t *SyscallTaskGetSelfTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, _ := params["id"].(string)
	if id == "" {
		return &types.ToolResult{Output: "task id is required", ExitCode: 1}, nil
	}

	task, err := t.tc.Store.Get(ctx, id)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to get task: %v", err), ExitCode: 1}, nil
	}
	if task == nil {
		return &types.ToolResult{Output: fmt.Sprintf("task %q not found", id), ExitCode: 1}, nil
	}
	if task.OwnerID != t.tc.AgentID {
		return &types.ToolResult{Output: "you can only get your own tasks", ExitCode: 1}, nil
	}

	return NewSyscallTaskGetTool(t.tc).Execute(ctx, params)
}

// --- syscall.task.update ---

type SyscallTaskUpdateTool struct {
	tc *TaskContext
}

func NewSyscallTaskUpdateTool(tc *TaskContext) *SyscallTaskUpdateTool {
	return &SyscallTaskUpdateTool{tc: tc}
}

func (t *SyscallTaskUpdateTool) Name() string { return "syscall.task.update" }
func (t *SyscallTaskUpdateTool) Description() string {
	return "Update a task's status (todo, wip, cancelled, finished) or reassign it"
}

func (t *SyscallTaskUpdateTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"description": "The task ID to update",
				},
				"status": map[string]any{
					"type":        "string",
					"description": "New status: todo, wip, cancelled, or finished",
				},
				"owner_id": map[string]any{
					"type":        "string",
					"description": "Reassign to a different agent (optional)",
				},
			},
			"required": []string{"id"},
		},
	}
}

func (t *SyscallTaskUpdateTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, _ := params["id"].(string)
	if id == "" {
		return &types.ToolResult{Output: "task id is required", ExitCode: 1}, nil
	}

	newStatus, hasStatus := params["status"].(string)
	hasStatus = hasStatus && newStatus != ""
	newOwner, hasOwner := params["owner_id"].(string)
	hasOwner = hasOwner && newOwner != ""

	if !hasStatus && !hasOwner {
		return &types.ToolResult{Output: "provide at least status or owner_id to update", ExitCode: 1}, nil
	}

	validStatuses := map[string]bool{"intake": true, "todo": true, "wip": true, "cancelled": true, "finished": true}
	if hasStatus && !validStatuses[newStatus] {
		return &types.ToolResult{
			Output:   fmt.Sprintf("invalid status %q: must be intake, todo, wip, cancelled, or finished", newStatus),
			ExitCode: 1,
		}, nil
	}

	task, err := t.tc.Store.Get(ctx, id)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to get task: %v", err), ExitCode: 1}, nil
	}
	if task == nil {
		return &types.ToolResult{Output: fmt.Sprintf("task %q not found", id), ExitCode: 1}, nil
	}

	if hasStatus && store.IsTerminalTaskStatus(task.Status) {
		return &types.ToolResult{
			Output:   fmt.Sprintf("task %q is in terminal state %q and cannot be updated", id, task.Status),
			ExitCode: 1,
		}, nil
	}

	if hasStatus && task.Status == "todo" && newStatus == "wip" {
		task.Attempts++
		maxAttempts := taskMaxAttempts(task)
		if task.Attempts > maxAttempts {
			task.Status = "cancelled"
			task.Description += "\n\n[auto-cancelled: exceeded max attempts]"
			if err := t.tc.Store.Update(ctx, task); err != nil {
				return &types.ToolResult{Output: fmt.Sprintf("failed to update task: %v", err), ExitCode: 1}, nil
			}
			return &types.ToolResult{
				Output:   fmt.Sprintf("Task %s auto-cancelled: exceeded %d attempts", id, maxAttempts),
				ExitCode: 0,
			}, nil
		}
	}

	if hasStatus {
		task.Status = newStatus
	}
	if hasOwner {
		task.OwnerID = newOwner
	}

	if err := t.tc.Store.Update(ctx, task); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to update task: %v", err), ExitCode: 1}, nil
	}

	return &types.ToolResult{
		Output:   fmt.Sprintf("Task %s updated (status=%s, owner=%s)", id, task.Status, task.OwnerID),
		ExitCode: 0,
	}, nil
}

// --- syscall.task.updateself ---

type SyscallTaskUpdateSelfTool struct {
	tc *TaskContext
}

func NewSyscallTaskUpdateSelfTool(tc *TaskContext) *SyscallTaskUpdateSelfTool {
	return &SyscallTaskUpdateSelfTool{tc: tc}
}

func (t *SyscallTaskUpdateSelfTool) Name() string { return "syscall.task.updateself" }
func (t *SyscallTaskUpdateSelfTool) Description() string {
	return "Update your own task's title, description, status, or priority. Template cannot be changed."
}

func (t *SyscallTaskUpdateSelfTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"description": "The task ID to update",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "New title (optional)",
				},
				"description": map[string]any{
					"type":        "string",
					"description": "New description (optional)",
				},
				"status": map[string]any{
					"type":        "string",
					"description": "New status: todo, wip, cancelled, or finished",
				},
				"priority": map[string]any{
					"type":        "integer",
					"description": "New priority (optional)",
				},
			},
			"required": []string{"id"},
		},
	}
}

func (t *SyscallTaskUpdateSelfTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, _ := params["id"].(string)
	if id == "" {
		return &types.ToolResult{Output: "task id is required", ExitCode: 1}, nil
	}

	task, err := t.tc.Store.Get(ctx, id)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to get task: %v", err), ExitCode: 1}, nil
	}
	if task == nil {
		return &types.ToolResult{Output: fmt.Sprintf("task %q not found", id), ExitCode: 1}, nil
	}

	if task.OwnerID != t.tc.AgentID {
		return &types.ToolResult{Output: "you can only update your own tasks", ExitCode: 1}, nil
	}

	changed := false

	if newTitle, ok := params["title"].(string); ok && newTitle != "" {
		task.Title = newTitle
		changed = true
	}
	if newDesc, ok := params["description"].(string); ok && newDesc != "" {
		task.Description = newDesc
		changed = true
	}
	if newStatus, ok := params["status"].(string); ok && newStatus != "" {
		validStatuses := map[string]bool{"intake": true, "todo": true, "wip": true, "cancelled": true, "finished": true}
		if !validStatuses[newStatus] {
			return &types.ToolResult{
				Output:   fmt.Sprintf("invalid status %q: must be intake, todo, wip, cancelled, or finished", newStatus),
				ExitCode: 1,
			}, nil
		}
		if store.IsTerminalTaskStatus(task.Status) {
			return &types.ToolResult{
				Output:   fmt.Sprintf("task %q is in terminal state %q and cannot be updated", id, task.Status),
				ExitCode: 1,
			}, nil
		}
		if task.Status == "todo" && newStatus == "wip" {
			task.Attempts++
			maxAttempts := taskMaxAttempts(task)
			if task.Attempts > maxAttempts {
				task.Status = "cancelled"
				task.Description += "\n\n[auto-cancelled: exceeded max attempts]"
				if err := t.tc.Store.Update(ctx, task); err != nil {
					return &types.ToolResult{Output: fmt.Sprintf("failed to update task: %v", err), ExitCode: 1}, nil
				}
				return &types.ToolResult{
					Output:   fmt.Sprintf("Task %s auto-cancelled: exceeded %d attempts", id, maxAttempts),
					ExitCode: 0,
				}, nil
			}
		}
		task.Status = newStatus
		changed = true
	}
	if newPriority, ok := params["priority"].(float64); ok {
		task.Priority = int(newPriority)
		changed = true
	}

	if !changed {
		return &types.ToolResult{Output: "nothing to update", ExitCode: 1}, nil
	}

	if err := t.tc.Store.Update(ctx, task); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to update task: %v", err), ExitCode: 1}, nil
	}

	return &types.ToolResult{
		Output:   fmt.Sprintf("Task %s updated (title=%q, status=%s)", id, task.Title, task.Status),
		ExitCode: 0,
	}, nil
}

// --- syscall.task.createself ---

type SyscallTaskCreateSelfTool struct {
	tc *TaskContext
}

func NewSyscallTaskCreateSelfTool(tc *TaskContext) *SyscallTaskCreateSelfTool {
	return &SyscallTaskCreateSelfTool{tc: tc}
}

func (t *SyscallTaskCreateSelfTool) Name() string { return "syscall.task.createself" }
func (t *SyscallTaskCreateSelfTool) Description() string {
	return "Create a task for yourself from a task template. Use task.get to load the full instructions."
}

func (t *SyscallTaskCreateSelfTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title": map[string]any{
					"type":        "string",
					"description": "Short title for the task",
				},
				"description": map[string]any{
					"type":        "string",
					"description": "Detailed description of what needs to be done",
				},
				"template": map[string]any{
					"type":        "string",
					"description": "Task template name (e.g. 'business-website-initial')",
				},
				"priority": map[string]any{
					"type":        "integer",
					"description": "Priority (higher = more important, default 0)",
				},
			},
			"required": []string{"title", "template"},
		},
	}
}

func (t *SyscallTaskCreateSelfTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	title, _ := params["title"].(string)
	if title == "" {
		return &types.ToolResult{Output: "title is required", ExitCode: 1}, nil
	}

	template, _ := params["template"].(string)
	if template == "" {
		return &types.ToolResult{Output: "template is required", ExitCode: 1}, nil
	}
	template = resolveTaskTemplateName(template)

	var tmpl *tasks.TaskTemplate
	if t.tc.Catalog != nil {
		var ok bool
		tmpl, ok = t.tc.Catalog.Get(template)
		if !ok {
			return &types.ToolResult{Output: fmt.Sprintf("task template %q not found in catalog", template), ExitCode: 1}, nil
		}
	}

	existing, _ := t.tc.Store.List(ctx, t.tc.AgentID, []string{"intake", "todo", "wip"})
	for _, e := range existing {
		if e.Template == template {
			return &types.ToolResult{
				Output:   fmt.Sprintf("task from template %q already exists (id=%s, status=%s); skipping creation", template, e.ID, e.Status),
				ExitCode: 0,
			}, nil
		}
	}

	// At most one daily executive summary task per UTC calendar day after one has finished.
	if template == dailyExecutiveSummaryTemplate {
		finished, err := t.tc.Store.List(ctx, t.tc.AgentID, []string{"finished"})
		if err == nil {
			now := time.Now()
			for _, ft := range finished {
				if dailyExecutiveSummaryAlreadySentTodayUTC(now, ft) {
					return &types.ToolResult{
						Output:   fmt.Sprintf("daily executive summary already completed today (UTC) (id=%s); skipping creation", ft.ID),
						ExitCode: 0,
					}, nil
				}
			}
		}
	}

	description, _ := params["description"].(string)
	priority := 0
	if p, ok := params["priority"].(float64); ok {
		priority = int(p)
	}

	status := "todo"
	if tmpl != nil && tmpl.HasIntake {
		status = "intake"
	}

	meta := map[string]any{}
	if tmpl != nil && tmpl.MaxAttempts > 0 {
		meta["max_attempts"] = tmpl.MaxAttempts
	}

	task := &store.Task{
		ID:          types.NewEventID(),
		OwnerID:     t.tc.AgentID,
		CreatedBy:   t.tc.AgentID,
		Template:    template,
		Title:       title,
		Description: description,
		Status:      status,
		Priority:    priority,
		Metadata:    meta,
		IntakeData:  map[string]any{},
	}

	if err := t.tc.Store.Create(ctx, task); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to create task: %v", err), ExitCode: 1}, nil
	}

	if t.tc.Emitter != nil {
		t.tc.Emitter.Emit(ctx, &types.Event{
			ID:         types.NewEventID(),
			AgentID:    t.tc.AgentID,
			Kind:       types.EventKindTaskCreate,
			Importance: types.ImportanceHigh,
			Timestamp:  time.Now(),
			Data: map[string]any{
				"task_id":    task.ID,
				"title":      title,
				"owner_id":   t.tc.AgentID,
				"created_by": t.tc.AgentID,
				"template":   template,
				"priority":   priority,
			},
		})
	}

	return &types.ToolResult{
		Output:   fmt.Sprintf("Task created for self: %s (id=%s, template=%s, status=%s, priority=%d)", title, task.ID, template, status, priority),
		ExitCode: 0,
	}, nil
}

// --- syscall.task.intake ---

type SyscallTaskIntakeTool struct {
	tc *TaskContext
}

func NewSyscallTaskIntakeTool(tc *TaskContext) *SyscallTaskIntakeTool {
	return &SyscallTaskIntakeTool{tc: tc}
}

func (t *SyscallTaskIntakeTool) Name() string { return "syscall.task.intake" }
func (t *SyscallTaskIntakeTool) Description() string {
	return "Fill intake fields for a task in 'intake' state. When all required fields are filled, the task automatically transitions to 'todo'."
}

func (t *SyscallTaskIntakeTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"description": "The task ID",
				},
				"data": map[string]any{
					"type":        "object",
					"description": "Key-value map of intake field names to their values",
				},
			},
			"required": []string{"id", "data"},
		},
	}
}

func (t *SyscallTaskIntakeTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, _ := params["id"].(string)
	if id == "" {
		return &types.ToolResult{Output: "task id is required", ExitCode: 1}, nil
	}

	data, _ := params["data"].(map[string]any)
	if len(data) == 0 {
		return &types.ToolResult{Output: "data is required (provide intake field values)", ExitCode: 1}, nil
	}

	task, err := t.tc.Store.Get(ctx, id)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to get task: %v", err), ExitCode: 1}, nil
	}
	if task == nil {
		return &types.ToolResult{Output: fmt.Sprintf("task %q not found", id), ExitCode: 1}, nil
	}
	if task.Status != "intake" {
		return &types.ToolResult{Output: fmt.Sprintf("task %q is not in intake state (status=%s)", id, task.Status), ExitCode: 1}, nil
	}

	if task.IntakeData == nil {
		task.IntakeData = map[string]any{}
	}
	for k, v := range data {
		task.IntakeData[k] = v
	}

	var missingFields []string
	if task.Template != "" && t.tc.Catalog != nil {
		if tmpl, ok := t.tc.Catalog.Get(task.Template); ok && tmpl.HasIntake {
			missingFields = tmpl.MissingIntakeFields(task.IntakeData)
		}
	}

	if len(missingFields) == 0 {
		task.Status = "todo"
	}

	if err := t.tc.Store.Update(ctx, task); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to update task: %v", err), ExitCode: 1}, nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Intake updated for task %q (status=%s)\n", task.Title, task.Status)
	if len(missingFields) > 0 {
		fmt.Fprintf(&b, "Missing fields: %s\n", strings.Join(missingFields, ", "))
	} else {
		b.WriteString("All required fields filled — task moved to todo.\n")
	}
	return &types.ToolResult{Output: b.String(), ExitCode: 0}, nil
}
