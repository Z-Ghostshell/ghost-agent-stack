package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/chat"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// ChatContext bridges syscall.chat.* tools to the control plane's ChannelHub.
type ChatContext struct {
	AgentID           string
	CreateChannel     func(ctx context.Context, name, creatorID string, opts chat.CreateOpts) error
	SendToChannel     func(ctx context.Context, channel, senderID, message string) (int, error)
	InviteToChannel   func(ctx context.Context, channel, inviterID, agentID string) error
	RemoveFromChannel func(ctx context.Context, channel, removerID, agentID string) error
	ListChannels      func(ctx context.Context, agentID string) []chat.ChannelInfo
	ChannelHistory    func(ctx context.Context, channel string, limit int) ([]chat.ChannelMessage, error)
}

// --- syscall.chat.create ---

type ChatCreateTool struct{ ctx *ChatContext }

func NewChatCreateTool(ctx *ChatContext) *ChatCreateTool { return &ChatCreateTool{ctx: ctx} }

func (t *ChatCreateTool) Name() string { return "syscall.chat.create" }
func (t *ChatCreateTool) Description() string {
	return "Create a named shared channel for group communication"
}
func (t *ChatCreateTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]any{
					"type":        "string",
					"description": "Unique channel name (e.g. 'mafia-night', 'town-hall')",
				},
				"team_id": map[string]any{
					"type":        "string",
					"description": "Optional team ID; all agents in the team are auto-added as members",
				},
				"members": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Optional list of agent IDs to add as initial members",
				},
				"skip_creator": map[string]any{
					"type":        "boolean",
					"description": "If true, the creator is not added as a member (still owns invite/remove). Use for player-only town channels so the moderator does not receive every line as inbox traffic. Requires members and/or team_id.",
				},
				"gated": map[string]any{
					"type":        "boolean",
					"description": "If true, messages are stored in history but not delivered to member inboxes. Use with a moderator that grants speaking turns via syscall.ask; agents read history explicitly via syscall.chat.history.",
				},
			},
			"required": []string{"name"},
		},
	}
}

func paramBoolTrue(params map[string]any, key string) bool {
	v, ok := params[key]
	if !ok {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x == "true" || x == "1"
	default:
		return false
	}
}

func (t *ChatCreateTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	name, _ := params["name"].(string)
	if name == "" {
		return &types.ToolResult{Output: "name is required", ExitCode: 1}, nil
	}

	opts := chat.CreateOpts{
		SkipCreator: paramBoolTrue(params, "skip_creator"),
		Gated:       paramBoolTrue(params, "gated"),
	}
	if tid, ok := params["team_id"].(string); ok {
		opts.TeamID = tid
	}
	if membersRaw, ok := params["members"].([]any); ok {
		for _, m := range membersRaw {
			if s, ok := m.(string); ok {
				opts.Members = append(opts.Members, s)
			}
		}
	}

	if err := t.ctx.CreateChannel(ctx, name, t.ctx.AgentID, opts); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("failed to create channel: %v", err), ExitCode: 1}, nil
	}
	return &types.ToolResult{Output: fmt.Sprintf("channel %q created", name), ExitCode: 0}, nil
}

// --- syscall.chat.send ---

type ChatSendTool struct{ ctx *ChatContext }

func NewChatSendTool(ctx *ChatContext) *ChatSendTool { return &ChatSendTool{ctx: ctx} }

func (t *ChatSendTool) Name() string        { return "syscall.chat.send" }
func (t *ChatSendTool) Description() string { return "Send a message to a shared channel" }
func (t *ChatSendTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"channel": map[string]any{
					"type":        "string",
					"description": "Channel name as returned by syscall.chat.list (no leading # required; both \"town-hall\" and \"#town-hall\" work)",
				},
				"message": map[string]any{
					"type":        "string",
					"description": "The message content",
				},
			},
			"required": []string{"channel", "message"},
		},
	}
}

func (t *ChatSendTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	ch, _ := params["channel"].(string)
	message, _ := params["message"].(string)
	if ch == "" || message == "" {
		return &types.ToolResult{Output: "channel and message are required", ExitCode: 1}, nil
	}

	n, err := t.ctx.SendToChannel(ctx, ch, t.ctx.AgentID, message)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("send failed: %v", err), ExitCode: 1}, nil
	}
	return &types.ToolResult{Output: fmt.Sprintf("sent to %d members in #%s", n, ch), ExitCode: 0}, nil
}

// --- syscall.chat.invite ---

type ChatInviteTool struct{ ctx *ChatContext }

func NewChatInviteTool(ctx *ChatContext) *ChatInviteTool { return &ChatInviteTool{ctx: ctx} }

func (t *ChatInviteTool) Name() string        { return "syscall.chat.invite" }
func (t *ChatInviteTool) Description() string { return "Invite an agent to a shared channel" }
func (t *ChatInviteTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"channel": map[string]any{
					"type":        "string",
					"description": "Channel name",
				},
				"agent_id": map[string]any{
					"type":        "string",
					"description": "ID of the agent to invite",
				},
			},
			"required": []string{"channel", "agent_id"},
		},
	}
}

func (t *ChatInviteTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	ch, _ := params["channel"].(string)
	agentID, _ := params["agent_id"].(string)
	if ch == "" || agentID == "" {
		return &types.ToolResult{Output: "channel and agent_id are required", ExitCode: 1}, nil
	}

	if err := t.ctx.InviteToChannel(ctx, ch, t.ctx.AgentID, agentID); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("invite failed: %v", err), ExitCode: 1}, nil
	}
	return &types.ToolResult{Output: fmt.Sprintf("invited %s to #%s", agentID, ch), ExitCode: 0}, nil
}

// --- syscall.chat.remove ---

type ChatRemoveTool struct{ ctx *ChatContext }

func NewChatRemoveTool(ctx *ChatContext) *ChatRemoveTool { return &ChatRemoveTool{ctx: ctx} }

func (t *ChatRemoveTool) Name() string        { return "syscall.chat.remove" }
func (t *ChatRemoveTool) Description() string { return "Remove an agent from a shared channel" }
func (t *ChatRemoveTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"channel": map[string]any{
					"type":        "string",
					"description": "Channel name",
				},
				"agent_id": map[string]any{
					"type":        "string",
					"description": "ID of the agent to remove",
				},
			},
			"required": []string{"channel", "agent_id"},
		},
	}
}

func (t *ChatRemoveTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	ch, _ := params["channel"].(string)
	agentID, _ := params["agent_id"].(string)
	if ch == "" || agentID == "" {
		return &types.ToolResult{Output: "channel and agent_id are required", ExitCode: 1}, nil
	}

	if err := t.ctx.RemoveFromChannel(ctx, ch, t.ctx.AgentID, agentID); err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("remove failed: %v", err), ExitCode: 1}, nil
	}
	return &types.ToolResult{Output: fmt.Sprintf("removed %s from #%s", agentID, ch), ExitCode: 0}, nil
}

// --- syscall.chat.list ---

type ChatListTool struct{ ctx *ChatContext }

func NewChatListTool(ctx *ChatContext) *ChatListTool { return &ChatListTool{ctx: ctx} }

func (t *ChatListTool) Name() string        { return "syscall.chat.list" }
func (t *ChatListTool) Description() string { return "List shared channels you belong to" }
func (t *ChatListTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (t *ChatListTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	channels := t.ctx.ListChannels(ctx, t.ctx.AgentID)
	if len(channels) == 0 {
		return &types.ToolResult{Output: "you are not in any channels", ExitCode: 0}, nil
	}
	var sb strings.Builder
	for _, ch := range channels {
		gatedTag := ""
		if ch.Gated {
			gatedTag = ", gated"
		}
		fmt.Fprintf(&sb, "%s (creator: %s, members: %s%s)\n", ch.Name, ch.CreatorID, strings.Join(ch.Members, ", "), gatedTag)
	}
	return &types.ToolResult{Output: sb.String(), ExitCode: 0}, nil
}

// --- syscall.chat.history ---

type ChatHistoryTool struct{ ctx *ChatContext }

func NewChatHistoryTool(ctx *ChatContext) *ChatHistoryTool { return &ChatHistoryTool{ctx: ctx} }

func (t *ChatHistoryTool) Name() string        { return "syscall.chat.history" }
func (t *ChatHistoryTool) Description() string { return "Read recent messages from a shared channel" }
func (t *ChatHistoryTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"channel": map[string]any{
					"type":        "string",
					"description": "Channel name",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "Maximum number of messages to return (default 50)",
				},
			},
			"required": []string{"channel"},
		},
	}
}

func (t *ChatHistoryTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	ch, _ := params["channel"].(string)
	if ch == "" {
		return &types.ToolResult{Output: "channel is required", ExitCode: 1}, nil
	}
	limit := 50
	if v, ok := params["limit"].(float64); ok && v > 0 {
		limit = int(v)
	}

	msgs, err := t.ctx.ChannelHistory(ctx, ch, limit)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("history failed: %v", err), ExitCode: 1}, nil
	}
	if len(msgs) == 0 {
		return &types.ToolResult{Output: "no messages in #" + ch, ExitCode: 0}, nil
	}

	data, _ := json.Marshal(msgs)
	return &types.ToolResult{Output: string(data), ExitCode: 0}, nil
}
