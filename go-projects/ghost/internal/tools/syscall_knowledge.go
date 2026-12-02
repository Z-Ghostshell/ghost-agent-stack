package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// KnowledgeContext bridges knowledge syscall tools to the store and calling agent.
type KnowledgeContext struct {
	Store       store.KnowledgeStore
	AgentID     string
	AgentTeamID string // resolved from agents table at registration time
}

// --- syscall.knowledge.list ---

type SyscallKnowledgeListTool struct {
	kc *KnowledgeContext
}

func NewSyscallKnowledgeListTool(kc *KnowledgeContext) *SyscallKnowledgeListTool {
	return &SyscallKnowledgeListTool{kc: kc}
}

func (t *SyscallKnowledgeListTool) Name() string { return "syscall.knowledge.list" }
func (t *SyscallKnowledgeListTool) Description() string {
	return "List all knowledge entries this agent has access to"
}

func (t *SyscallKnowledgeListTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (t *SyscallKnowledgeListTool) Execute(ctx context.Context, _ map[string]any) (*types.ToolResult, error) {
	entries, err := t.kc.Store.ForAgent(ctx, t.kc.AgentID)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to list knowledge: %v", err), ExitCode: 1}, nil
	}

	if len(entries) == 0 {
		return &types.ToolResult{Output: "No knowledge entries accessible.", ExitCode: 0}, nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "| ID | Title | Updated |\n")
	fmt.Fprintf(&b, "|----|-------|---------|\n")
	for _, k := range entries {
		fmt.Fprintf(&b, "| %s | %s | %s |\n", k.ID, k.Title, k.UpdatedAt.Format("2006-01-02 15:04"))
	}
	fmt.Fprintf(&b, "\nTotal: %d entries\n", len(entries))

	return &types.ToolResult{Output: b.String(), ExitCode: 0}, nil
}

// --- syscall.knowledge.read ---

type SyscallKnowledgeReadTool struct {
	kc *KnowledgeContext
}

func NewSyscallKnowledgeReadTool(kc *KnowledgeContext) *SyscallKnowledgeReadTool {
	return &SyscallKnowledgeReadTool{kc: kc}
}

func (t *SyscallKnowledgeReadTool) Name() string { return "syscall.knowledge.read" }
func (t *SyscallKnowledgeReadTool) Description() string {
	return "Read the full content of a knowledge entry by ID"
}

func (t *SyscallKnowledgeReadTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"description": "The ID of the knowledge entry to read (use the exact id from your briefing or syscall.knowledge.list)",
				},
			},
			"required": []string{"id"},
		},
	}
}

func (t *SyscallKnowledgeReadTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, _ := params["id"].(string)
	if id == "" {
		return &types.ToolResult{Output: "knowledge id is required", ExitCode: 1}, nil
	}

	ok, err := t.kc.Store.HasPermission(ctx, id, t.kc.AgentID, "read")
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("permission check failed: %v", err), ExitCode: 1}, nil
	}
	if !ok {
		return &types.ToolResult{Output: fmt.Sprintf("access denied: no read permission on %q", id), ExitCode: 1}, nil
	}

	k, err := t.kc.Store.Get(ctx, id)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to read knowledge %q: %v", id, err), ExitCode: 1}, nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s", k.Title, k.Content)
	return &types.ToolResult{Output: b.String(), ExitCode: 0}, nil
}

// --- syscall.knowledge.write ---

type SyscallKnowledgeWriteTool struct {
	kc *KnowledgeContext
}

func NewSyscallKnowledgeWriteTool(kc *KnowledgeContext) *SyscallKnowledgeWriteTool {
	return &SyscallKnowledgeWriteTool{kc: kc}
}

func (t *SyscallKnowledgeWriteTool) Name() string { return "syscall.knowledge.write" }
func (t *SyscallKnowledgeWriteTool) Description() string {
	return "Update the content of a knowledge entry by ID (requires write permission)"
}

func (t *SyscallKnowledgeWriteTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"description": "The ID of the knowledge entry to update",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "New title (optional, omit to keep current)",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "New content for the knowledge entry",
				},
			},
			"required": []string{"id", "content"},
		},
	}
}

func (t *SyscallKnowledgeWriteTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, _ := params["id"].(string)
	content, _ := params["content"].(string)
	if id == "" || content == "" {
		return &types.ToolResult{Output: "id and content are required", ExitCode: 1}, nil
	}

	ok, err := t.kc.Store.HasPermission(ctx, id, t.kc.AgentID, "write")
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("permission check failed: %v", err), ExitCode: 1}, nil
	}
	if !ok {
		return &types.ToolResult{Output: fmt.Sprintf("access denied: no write permission on %q", id), ExitCode: 1}, nil
	}

	k, err := t.kc.Store.Get(ctx, id)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to get knowledge %q: %v", id, err), ExitCode: 1}, nil
	}

	k.Content = content
	if title, ok := params["title"].(string); ok && title != "" {
		k.Title = title
	}

	if err := t.kc.Store.Update(ctx, k); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to update knowledge %q: %v", id, err), ExitCode: 1}, nil
	}

	return &types.ToolResult{Output: fmt.Sprintf("knowledge %q updated", id), ExitCode: 0}, nil
}

// --- syscall.knowledge.create ---

type SyscallKnowledgeCreateTool struct {
	kc *KnowledgeContext
}

func NewSyscallKnowledgeCreateTool(kc *KnowledgeContext) *SyscallKnowledgeCreateTool {
	return &SyscallKnowledgeCreateTool{kc: kc}
}

func (t *SyscallKnowledgeCreateTool) Name() string { return "syscall.knowledge.create" }
func (t *SyscallKnowledgeCreateTool) Description() string {
	return "Create a new knowledge entry owned by this agent. Optional grant_read_to_agents / grant_read_to_team / grant_write_to_agents / grant_write_to_team apply ACLs in the same call (after create)."
}

func (t *SyscallKnowledgeCreateTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title": map[string]any{
					"type":        "string",
					"description": "Title for the new knowledge entry",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "Content body for the new knowledge entry",
				},
				"team_visibility": map[string]any{
					"type":        "string",
					"description": "Team access level: 'read', 'write', or 'none' for owner-only.",
					"enum":        []string{"none", "read", "write"},
				},
				"grant_read_to_agents": map[string]any{
					"type":        "array",
					"description": "Optional agent ids to grant read immediately after create (world roster).",
					"items":       map[string]any{"type": "string"},
				},
				"grant_read_to_team": map[string]any{
					"type":        "string",
					"description": "Optional team id to grant read to all members immediately after create.",
				},
				"grant_write_to_agents": map[string]any{
					"type":        "array",
					"description": "Optional agent ids to grant write immediately after create (implies read for updates).",
					"items":       map[string]any{"type": "string"},
				},
				"grant_write_to_team": map[string]any{
					"type":        "string",
					"description": "Optional team id to grant write to all members immediately after create.",
				},
			},
			"required": []string{"title", "content"},
		},
	}
}

func (t *SyscallKnowledgeCreateTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	title, _ := params["title"].(string)
	content, _ := params["content"].(string)
	if title == "" || content == "" {
		return &types.ToolResult{Output: "title and content are required", ExitCode: 1}, nil
	}

	teamVisibility, _ := params["team_visibility"].(string)

	id := types.NewEventID()
	k := &store.Knowledge{
		ID:        id,
		OwnerID:   t.kc.AgentID,
		TeamID:    t.kc.AgentTeamID,
		CreatedBy: t.kc.AgentID,
		Title:     title,
		Content:   content,
	}

	if err := t.kc.Store.Create(ctx, k); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to create knowledge: %v", err), ExitCode: 1}, nil
	}

	if teamVisibility != "" && teamVisibility != "none" && t.kc.AgentTeamID != "" {
		if err := t.kc.Store.GrantAccess(ctx, id, "", t.kc.AgentTeamID, teamVisibility); err != nil {
			return &types.ToolResult{Output: fmt.Sprintf("created %q but failed to grant team access: %v", id, err), ExitCode: 1}, nil
		}
	}

	for _, aid := range stringSliceParam(params, "grant_read_to_agents") {
		if err := t.kc.Store.GrantAccess(ctx, id, aid, "", "read"); err != nil {
			return &types.ToolResult{Output: fmt.Sprintf("created %q but failed to grant read to agent %q: %v", id, aid, err), ExitCode: 1}, nil
		}
	}
	if gTeam, _ := params["grant_read_to_team"].(string); gTeam != "" {
		if err := t.kc.Store.GrantAccess(ctx, id, "", gTeam, "read"); err != nil {
			return &types.ToolResult{Output: fmt.Sprintf("created %q but failed to grant read to team %q: %v", id, gTeam, err), ExitCode: 1}, nil
		}
	}

	for _, aid := range stringSliceParam(params, "grant_write_to_agents") {
		if err := t.kc.Store.GrantAccess(ctx, id, aid, "", "write"); err != nil {
			return &types.ToolResult{Output: fmt.Sprintf("created %q but failed to grant write to agent %q: %v", id, aid, err), ExitCode: 1}, nil
		}
	}
	if gTeam, _ := params["grant_write_to_team"].(string); gTeam != "" {
		if err := t.kc.Store.GrantAccess(ctx, id, "", gTeam, "write"); err != nil {
			return &types.ToolResult{Output: fmt.Sprintf("created %q but failed to grant write to team %q: %v", id, gTeam, err), ExitCode: 1}, nil
		}
	}

	return &types.ToolResult{Output: fmt.Sprintf("knowledge created: id=%s title=%q", id, title), ExitCode: 0}, nil
}

func stringSliceParam(params map[string]any, key string) []string {
	raw, ok := params[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		var out []string
		for _, s := range v {
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		var out []string
		for _, e := range v {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// --- syscall.knowledge.delete ---

type SyscallKnowledgeDeleteTool struct {
	kc *KnowledgeContext
}

func NewSyscallKnowledgeDeleteTool(kc *KnowledgeContext) *SyscallKnowledgeDeleteTool {
	return &SyscallKnowledgeDeleteTool{kc: kc}
}

func (t *SyscallKnowledgeDeleteTool) Name() string { return "syscall.knowledge.delete" }
func (t *SyscallKnowledgeDeleteTool) Description() string {
	return "Delete a knowledge entry by ID (requires write permission)"
}

func (t *SyscallKnowledgeDeleteTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"description": "The ID of the knowledge entry to delete",
				},
			},
			"required": []string{"id"},
		},
	}
}

func (t *SyscallKnowledgeDeleteTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, _ := params["id"].(string)
	if id == "" {
		return &types.ToolResult{Output: "knowledge id is required", ExitCode: 1}, nil
	}

	ok, err := t.kc.Store.HasPermission(ctx, id, t.kc.AgentID, "write")
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("permission check failed: %v", err), ExitCode: 1}, nil
	}
	if !ok {
		return &types.ToolResult{Output: fmt.Sprintf("access denied: no write permission on %q", id), ExitCode: 1}, nil
	}

	if err := t.kc.Store.Delete(ctx, id); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to delete knowledge %q: %v", id, err), ExitCode: 1}, nil
	}

	return &types.ToolResult{Output: fmt.Sprintf("knowledge %q deleted", id), ExitCode: 0}, nil
}

// --- syscall.knowledge.grant ---

type SyscallKnowledgeGrantTool struct {
	kc *KnowledgeContext
}

func NewSyscallKnowledgeGrantTool(kc *KnowledgeContext) *SyscallKnowledgeGrantTool {
	return &SyscallKnowledgeGrantTool{kc: kc}
}

func (t *SyscallKnowledgeGrantTool) Name() string { return "syscall.knowledge.grant" }
func (t *SyscallKnowledgeGrantTool) Description() string {
	return "Grant read or write on a knowledge entry to another agent or team (requires write permission on that entry)"
}

func (t *SyscallKnowledgeGrantTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{
					"type":        "string",
					"description": "The knowledge entry id",
				},
				"agent_id": map[string]any{
					"type":        "string",
					"description": "Grant to this agent (omit if using team_id)",
				},
				"team_id": map[string]any{
					"type":        "string",
					"description": "Grant to this team (omit if using agent_id)",
				},
				"permission": map[string]any{
					"type":        "string",
					"description": "read or write",
					"enum":        []string{"read", "write"},
				},
			},
			"required": []string{"id", "permission"},
		},
	}
}

func (t *SyscallKnowledgeGrantTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, _ := params["id"].(string)
	permission, _ := params["permission"].(string)
	agentID, _ := params["agent_id"].(string)
	teamID, _ := params["team_id"].(string)

	if id == "" || permission == "" {
		return &types.ToolResult{Output: "id and permission are required", ExitCode: 1}, nil
	}
	if permission != "read" && permission != "write" {
		return &types.ToolResult{Output: "permission must be read or write", ExitCode: 1}, nil
	}
	if (agentID != "") == (teamID != "") {
		return &types.ToolResult{Output: "exactly one of agent_id or team_id must be set", ExitCode: 1}, nil
	}

	ok, err := t.kc.Store.HasPermission(ctx, id, t.kc.AgentID, "write")
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("permission check failed: %v", err), ExitCode: 1}, nil
	}
	if !ok {
		return &types.ToolResult{Output: fmt.Sprintf("access denied: no write permission on %q (required to grant access)", id), ExitCode: 1}, nil
	}

	if err := t.kc.Store.GrantAccess(ctx, id, agentID, teamID, permission); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("grant failed: %v", err), ExitCode: 1}, nil
	}

	target := agentID
	if target == "" {
		target = "team:" + teamID
	}
	return &types.ToolResult{Output: fmt.Sprintf("granted %s on %q to %s", permission, id, target), ExitCode: 0}, nil
}
