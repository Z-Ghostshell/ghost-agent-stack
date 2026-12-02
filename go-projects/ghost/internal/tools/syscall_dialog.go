package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialog"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialogctx"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/memory"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// DialogContext bundles the per-agent dialog wiring made available to the
// syscall.dialog.* tools. Constructed once at agent provision time alongside
// VaultContext / ChatContext. See go-projects/ghost/docs/dialog-syscall.md.
type DialogContext struct {
	AgentID string
	Index   *dialog.Index
	Writer  *dialog.VaultWriter
	Memory  memory.Provider
}

// NewDialogContext returns a DialogContext for an agent. The caller is
// responsible for passing nil when the agent has dialogs disabled.
func NewDialogContext(agentID string, ix *dialog.Index, writer *dialog.VaultWriter, mem memory.Provider) *DialogContext {
	return &DialogContext{AgentID: agentID, Index: ix, Writer: writer, Memory: mem}
}

func (c *DialogContext) ready() bool { return c != nil && c.Index != nil }

func (c *DialogContext) userAccessAllowed(ctx context.Context) bool {
	if !c.ready() {
		return false
	}
	activeID := dialogctx.From(ctx)
	if activeID == "" {
		return true
	}
	_, err := c.Index.FindByIDAndKind(activeID, dialog.KindUser)
	return err == nil
}

func dialogErr(err error) *types.ToolResult {
	return &types.ToolResult{Output: fmt.Sprintf("dialog: %v", err), ExitCode: 1}
}

func dialogJSON(v any) *types.ToolResult {
	b, _ := json.MarshalIndent(v, "", "  ")
	return &types.ToolResult{Output: string(b), ExitCode: 0}
}

// --- syscall.dialog.list -----------------------------------------------------

type SyscallDialogListTool struct{ dc *DialogContext }

func NewSyscallDialogListTool(dc *DialogContext) *SyscallDialogListTool {
	return &SyscallDialogListTool{dc: dc}
}
func (t *SyscallDialogListTool) Name() string { return "syscall.dialog.list" }
func (t *SyscallDialogListTool) Description() string {
	return "List live dialogs for this agent (not yet expired). Useful before consolidation."
}
func (t *SyscallDialogListTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}
func (t *SyscallDialogListTool) ActionCost() int { return 1 }
func (t *SyscallDialogListTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	if !t.dc.ready() {
		return dialogErr(fmt.Errorf("dialogs are not enabled for this agent")), nil
	}
	if !t.dc.userAccessAllowed(ctx) {
		return dialogErr(fmt.Errorf("user dialogs are unavailable from this dialog kind")), nil
	}
	entries := t.dc.Index.List(time.Now())
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		out = append(out, map[string]any{
			"id":                     e.ID,
			"kind":                   e.Kind,
			"source":                 e.Source,
			"title":                  e.Title,
			"created_at":             e.CreatedAt,
			"updated_at":             e.UpdatedAt,
			"expires_at":             e.ExpiresAt,
			"turn_count":             e.TurnCount,
			"consolidated_memory_id": e.ConsolidatedMemoryID,
		})
	}
	return dialogJSON(map[string]any{"dialogs": out}), nil
}

// --- syscall.dialog.read -----------------------------------------------------

type SyscallDialogReadTool struct{ dc *DialogContext }

func NewSyscallDialogReadTool(dc *DialogContext) *SyscallDialogReadTool {
	return &SyscallDialogReadTool{dc: dc}
}
func (t *SyscallDialogReadTool) Name() string { return "syscall.dialog.read" }
func (t *SyscallDialogReadTool) Description() string {
	return "Read raw turns of a dialog by id. Optional turn_from/turn_to limits."
}
func (t *SyscallDialogReadTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"dialog_id": map[string]any{"type": "string"},
				"turn_from": map[string]any{"type": "integer"},
				"turn_to":   map[string]any{"type": "integer"},
			},
			"required": []string{"dialog_id"},
		},
	}
}
func (t *SyscallDialogReadTool) ActionCost() int { return 2 }
func (t *SyscallDialogReadTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	if !t.dc.ready() {
		return dialogErr(fmt.Errorf("dialogs are not enabled for this agent")), nil
	}
	if !t.dc.userAccessAllowed(ctx) {
		return dialogErr(fmt.Errorf("user dialogs are unavailable from this dialog kind")), nil
	}
	dialogID, _ := params["dialog_id"].(string)
	if dialogID == "" {
		return dialogErr(fmt.Errorf("dialog_id is required")), nil
	}
	entry, err := t.dc.Index.FindByIDAndKind(dialogID, dialog.KindUser)
	if err != nil {
		return dialogErr(err), nil
	}
	from := intParam(params, "turn_from", 1)
	to := intParam(params, "turn_to", entry.TurnCount)
	if from < 1 {
		from = 1
	}
	if to > entry.TurnCount {
		to = entry.TurnCount
	}
	if t.dc.Writer == nil || !t.dc.Writer.Configured() {
		return dialogErr(fmt.Errorf("vault writer not configured")), nil
	}
	turns := make([]map[string]any, 0, to-from+1)
	for n := from; n <= to; n++ {
		body, err := t.dc.Writer.ReadTurn(ctx, dialogID, n)
		if err != nil {
			continue
		}
		turns = append(turns, map[string]any{"turn": n, "body": body})
	}
	return dialogJSON(map[string]any{
		"dialog_id":  dialogID,
		"turn_count": entry.TurnCount,
		"title":      entry.Title,
		"turns":      turns,
	}), nil
}

// --- syscall.dialog.consolidate_mark -----------------------------------------

type SyscallDialogConsolidateMarkTool struct{ dc *DialogContext }

func NewSyscallDialogConsolidateMarkTool(dc *DialogContext) *SyscallDialogConsolidateMarkTool {
	return &SyscallDialogConsolidateMarkTool{dc: dc}
}
func (t *SyscallDialogConsolidateMarkTool) Name() string { return "syscall.dialog.consolidate_mark" }
func (t *SyscallDialogConsolidateMarkTool) Description() string {
	return "Archive a dialog into long-term memory: writes a memory row tagged dialog_archive and marks the dialog as consolidated. The dialog body remains in GhostVault until its TTL expires."
}
func (t *SyscallDialogConsolidateMarkTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"dialog_id": map[string]any{"type": "string"},
				"summary":   map[string]any{"type": "string", "description": "Short memory-ready summary of the dialog."},
			},
			"required": []string{"dialog_id", "summary"},
		},
	}
}
func (t *SyscallDialogConsolidateMarkTool) ActionCost() int { return 3 }
func (t *SyscallDialogConsolidateMarkTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	if !t.dc.ready() {
		return dialogErr(fmt.Errorf("dialogs are not enabled for this agent")), nil
	}
	if !t.dc.userAccessAllowed(ctx) {
		return dialogErr(fmt.Errorf("user dialogs are unavailable from this dialog kind")), nil
	}
	dialogID, _ := params["dialog_id"].(string)
	summary, _ := params["summary"].(string)
	if dialogID == "" || summary == "" {
		return dialogErr(fmt.Errorf("dialog_id and summary are required")), nil
	}
	if _, err := t.dc.Index.FindByIDAndKind(dialogID, dialog.KindUser); err != nil {
		return dialogErr(err), nil
	}
	if t.dc.Memory == nil {
		return dialogErr(fmt.Errorf("memory provider not configured")), nil
	}
	if err := t.dc.Memory.Save(summary, memory.SourceDialogArchive); err != nil {
		return dialogErr(fmt.Errorf("memory save: %w", err)), nil
	}
	// The Provider does not currently return the row id; we still mark the
	// dialog as consolidated so the UI can show the archived state.
	if err := t.dc.Index.MarkConsolidated(dialogID, "", time.Now()); err != nil {
		return dialogErr(fmt.Errorf("mark consolidated: %w", err)), nil
	}
	return dialogJSON(map[string]any{
		"dialog_id":    dialogID,
		"consolidated": true,
	}), nil
}

// intParam pulls an integer from the loose JSON map. JSON numbers decode as
// float64 by default; we accept either int or float64.
func intParam(params map[string]any, key string, def int) int {
	if v, ok := params[key]; ok {
		switch x := v.(type) {
		case int:
			return x
		case int64:
			return int(x)
		case float64:
			return int(x)
		}
	}
	return def
}
