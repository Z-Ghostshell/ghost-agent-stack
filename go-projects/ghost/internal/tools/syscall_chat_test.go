package tools_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/chat"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

func newTestChatHub() *chat.Hub {
	return chat.NewHub(
		func(agentID, senderID, senderName, channelName, content string) {},
		func(teamID string) []string {
			if teamID == "mafia" {
				return []string{"town-2", "town-3"}
			}
			return nil
		},
		func(id string) string { return strings.ToUpper(id) },
	)
}

func chatCtx(hub *chat.Hub, agentID string) *tools.ChatContext {
	return &tools.ChatContext{
		AgentID:       agentID,
		CreateChannel: hub.CreateChannel,
		SendToChannel: hub.SendToChannel,
		InviteToChannel: func(ctx context.Context, ch, inviterID, agentID string) error {
			return hub.InviteToChannel(ctx, ch, inviterID, agentID)
		},
		RemoveFromChannel: func(ctx context.Context, ch, removerID, agentID string) error {
			return hub.RemoveFromChannel(ctx, ch, removerID, agentID)
		},
		ListChannels:   hub.ListChannels,
		ChannelHistory: hub.ChannelHistory,
	}
}

func TestChatCreateTool(t *testing.T) {
	hub := newTestChatHub()
	tool := tools.NewChatCreateTool(chatCtx(hub, "moderator"))
	ctx := context.Background()

	res, err := tool.Execute(ctx, map[string]any{"name": "town-hall", "members": []any{"alice", "bob"}})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("unexpected error: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Output, "created") {
		t.Fatalf("unexpected output: %s", res.Output)
	}

	res, err = tool.Execute(ctx, map[string]any{"name": "town-hall"})
	if err != nil || res.ExitCode != 1 {
		t.Fatal("expected failure for duplicate channel")
	}
}

func TestChatCreateToolWithTeam(t *testing.T) {
	hub := newTestChatHub()
	tool := tools.NewChatCreateTool(chatCtx(hub, "moderator"))
	ctx := context.Background()

	res, _ := tool.Execute(ctx, map[string]any{"name": "mafia-night", "team_id": "mafia"})
	if res.ExitCode != 0 {
		t.Fatalf("create failed: %s", res.Output)
	}

	listTool := tools.NewChatListTool(chatCtx(hub, "town-2"))
	res, _ = listTool.Execute(ctx, nil)
	if !strings.Contains(res.Output, "mafia-night") {
		t.Fatalf("town-2 should see mafia-night, got: %s", res.Output)
	}
}

func TestChatCreateToolMissingName(t *testing.T) {
	hub := newTestChatHub()
	tool := tools.NewChatCreateTool(chatCtx(hub, "mod"))
	res, _ := tool.Execute(context.Background(), map[string]any{})
	if res.ExitCode != 1 {
		t.Fatal("expected error for missing name")
	}
}

func TestChatSendTool(t *testing.T) {
	hub := newTestChatHub()
	ctx := context.Background()

	_ = hub.CreateChannel(ctx, "general", "alice", chat.CreateOpts{Members: []string{"bob"}})

	tool := tools.NewChatSendTool(chatCtx(hub, "alice"))
	res, err := tool.Execute(ctx, map[string]any{"channel": "general", "message": "hello"})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("send failed: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Output, "1 members") {
		t.Fatalf("unexpected output: %s", res.Output)
	}
}

func TestChatSendToolNonMember(t *testing.T) {
	hub := newTestChatHub()
	ctx := context.Background()

	_ = hub.CreateChannel(ctx, "private", "alice", chat.CreateOpts{})

	tool := tools.NewChatSendTool(chatCtx(hub, "bob"))
	res, _ := tool.Execute(ctx, map[string]any{"channel": "private", "message": "sneaky"})
	if res.ExitCode != 1 {
		t.Fatal("expected error for non-member send")
	}
}

func TestChatInviteTool(t *testing.T) {
	hub := newTestChatHub()
	ctx := context.Background()

	_ = hub.CreateChannel(ctx, "club", "alice", chat.CreateOpts{})

	tool := tools.NewChatInviteTool(chatCtx(hub, "alice"))
	res, _ := tool.Execute(ctx, map[string]any{"channel": "club", "agent_id": "bob"})
	if res.ExitCode != 0 {
		t.Fatalf("invite failed: %s", res.Output)
	}

	nonCreator := tools.NewChatInviteTool(chatCtx(hub, "bob"))
	res, _ = nonCreator.Execute(ctx, map[string]any{"channel": "club", "agent_id": "charlie"})
	if res.ExitCode != 1 {
		t.Fatal("non-creator should not be able to invite")
	}
}

func TestChatRemoveTool(t *testing.T) {
	hub := newTestChatHub()
	ctx := context.Background()

	_ = hub.CreateChannel(ctx, "club", "alice", chat.CreateOpts{Members: []string{"bob"}})

	tool := tools.NewChatRemoveTool(chatCtx(hub, "alice"))
	res, _ := tool.Execute(ctx, map[string]any{"channel": "club", "agent_id": "bob"})
	if res.ExitCode != 0 {
		t.Fatalf("remove failed: %s", res.Output)
	}

	listTool := tools.NewChatListTool(chatCtx(hub, "bob"))
	res, _ = listTool.Execute(ctx, nil)
	if strings.Contains(res.Output, "club") {
		t.Fatal("bob should no longer be in club")
	}
}

func TestChatListTool(t *testing.T) {
	hub := newTestChatHub()
	ctx := context.Background()

	_ = hub.CreateChannel(ctx, "a", "alice", chat.CreateOpts{})
	_ = hub.CreateChannel(ctx, "b", "alice", chat.CreateOpts{})

	tool := tools.NewChatListTool(chatCtx(hub, "alice"))
	res, _ := tool.Execute(ctx, nil)
	if res.ExitCode != 0 {
		t.Fatalf("list failed: %s", res.Output)
	}
	if !strings.Contains(res.Output, "a (creator:") || !strings.Contains(res.Output, "b (creator:") {
		t.Fatalf("expected both channels, got: %s", res.Output)
	}
}

func TestChatListToolEmpty(t *testing.T) {
	hub := newTestChatHub()
	tool := tools.NewChatListTool(chatCtx(hub, "alice"))
	res, _ := tool.Execute(context.Background(), nil)
	if !strings.Contains(res.Output, "not in any channels") {
		t.Fatalf("expected empty result, got: %s", res.Output)
	}
}

func TestChatHistoryTool(t *testing.T) {
	hub := newTestChatHub()
	ctx := context.Background()

	_ = hub.CreateChannel(ctx, "log", "alice", chat.CreateOpts{})
	for i := 0; i < 3; i++ {
		_, _ = hub.SendToChannel(ctx, "log", "alice", "msg")
	}

	tool := tools.NewChatHistoryTool(chatCtx(hub, "alice"))
	res, _ := tool.Execute(ctx, map[string]any{"channel": "log", "limit": float64(2)})
	if res.ExitCode != 0 {
		t.Fatalf("history failed: %s", res.Output)
	}

	var msgs []chat.ChannelMessage
	if err := json.Unmarshal([]byte(res.Output), &msgs); err != nil {
		t.Fatalf("failed to parse history output: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgs))
	}
}

func TestChatHistoryToolEmpty(t *testing.T) {
	hub := newTestChatHub()
	ctx := context.Background()

	_ = hub.CreateChannel(ctx, "empty", "alice", chat.CreateOpts{})

	tool := tools.NewChatHistoryTool(chatCtx(hub, "alice"))
	res, _ := tool.Execute(ctx, map[string]any{"channel": "empty"})
	if !strings.Contains(res.Output, "no messages") {
		t.Fatalf("expected empty message, got: %s", res.Output)
	}
}

func TestChatHistoryToolNotFound(t *testing.T) {
	hub := newTestChatHub()
	tool := tools.NewChatHistoryTool(chatCtx(hub, "alice"))
	res, _ := tool.Execute(context.Background(), map[string]any{"channel": "nope"})
	if res.ExitCode != 1 {
		t.Fatal("expected error for non-existent channel")
	}
}
