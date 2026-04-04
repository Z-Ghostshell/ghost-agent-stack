package chat

import (
	"context"
	"sort"
	"testing"
	"time"
)

func nopDeliver(agentID, senderID, senderName, channelName, content string) {}

func collectingDeliver(delivered *[]string) DeliverFunc {
	return func(agentID, senderID, senderName, channelName, content string) {
		*delivered = append(*delivered, agentID)
	}
}

func stubResolveTeam(members map[string][]string) ResolveTeamFunc {
	return func(teamID string) []string { return members[teamID] }
}

func stubAgentName(names map[string]string) AgentNameFunc {
	return func(id string) string { return names[id] }
}

func TestCreateChannel(t *testing.T) {
	h := NewHub(nopDeliver, nil, nil)
	ctx := context.Background()

	if err := h.CreateChannel(ctx, "general", "alice", CreateOpts{}); err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	if err := h.CreateChannel(ctx, "general", "bob", CreateOpts{}); err == nil {
		t.Fatal("expected error creating duplicate channel")
	}

	channels := h.ListChannels(ctx, "alice")
	if len(channels) != 1 || channels[0].Name != "general" {
		t.Fatalf("expected alice to be in 'general', got %+v", channels)
	}

	channels = h.ListChannels(ctx, "bob")
	if len(channels) != 0 {
		t.Fatalf("expected bob to be in no channels, got %d", len(channels))
	}
}

func TestCreateChannelWithMembers(t *testing.T) {
	h := NewHub(nopDeliver, nil, nil)
	ctx := context.Background()

	err := h.CreateChannel(ctx, "team-chat", "mod", CreateOpts{
		Members: []string{"alice", "bob"},
	})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	for _, id := range []string{"mod", "alice", "bob"} {
		chs := h.ListChannels(ctx, id)
		if len(chs) != 1 {
			t.Errorf("%s should be in 1 channel, got %d", id, len(chs))
		}
	}
}

func TestCreateChannelWithTeam(t *testing.T) {
	teamMembers := map[string][]string{"mafia": {"town-2", "town-3"}}
	h := NewHub(nopDeliver, stubResolveTeam(teamMembers), nil)
	ctx := context.Background()

	err := h.CreateChannel(ctx, "mafia-night", "moderator", CreateOpts{TeamID: "mafia"})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	for _, id := range []string{"moderator", "town-2", "town-3"} {
		chs := h.ListChannels(ctx, id)
		if len(chs) != 1 {
			t.Errorf("%s should be in 1 channel, got %d", id, len(chs))
		}
	}
}

func TestCreateChannelSkipCreator(t *testing.T) {
	teamMembers := map[string][]string{"mafia": {"town-2", "town-3"}}
	h := NewHub(nopDeliver, stubResolveTeam(teamMembers), nil)
	ctx := context.Background()

	err := h.CreateChannel(ctx, "mafia-night", "moderator", CreateOpts{TeamID: "mafia", SkipCreator: true})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	chs := h.ListChannels(ctx, "moderator")
	if len(chs) != 0 {
		t.Fatalf("moderator should not be in channel when SkipCreator, got %+v", chs)
	}
	for _, id := range []string{"town-2", "town-3"} {
		chs := h.ListChannels(ctx, id)
		if len(chs) != 1 {
			t.Errorf("%s should be in channel, got %d", id, len(chs))
		}
	}
}

func TestCreateChannelSkipCreatorEmpty(t *testing.T) {
	h := NewHub(nopDeliver, nil, nil)
	ctx := context.Background()

	err := h.CreateChannel(ctx, "empty", "alice", CreateOpts{SkipCreator: true})
	if err == nil {
		t.Fatal("expected error when skip_creator leaves no members")
	}
}

func TestNormalizeChannelName(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Townfolks", "Townfolks"},
		{"#Townfolks", "Townfolks"},
		{"  #town-hall  ", "town-hall"},
		{"", ""},
	}
	for _, tc := range tests {
		if got := NormalizeChannelName(tc.in); got != tc.want {
			t.Errorf("NormalizeChannelName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSendToChannelWithHashName(t *testing.T) {
	var delivered []string
	h := NewHub(collectingDeliver(&delivered), nil, nil)
	ctx := context.Background()

	_ = h.CreateChannel(ctx, "general", "alice", CreateOpts{Members: []string{"bob"}})

	n, err := h.SendToChannel(ctx, "#general", "alice", "hello")
	if err != nil {
		t.Fatalf("SendToChannel: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 delivery, got %d", n)
	}
	if len(delivered) != 1 || delivered[0] != "bob" {
		t.Fatalf("unexpected deliveries: %v", delivered)
	}
}

func TestSendToChannel(t *testing.T) {
	var delivered []string
	names := map[string]string{"alice": "Alice", "bob": "Bob"}
	h := NewHub(collectingDeliver(&delivered), nil, stubAgentName(names))
	ctx := context.Background()

	_ = h.CreateChannel(ctx, "general", "alice", CreateOpts{Members: []string{"bob", "charlie"}})

	n, err := h.SendToChannel(ctx, "general", "alice", "hello everyone")
	if err != nil {
		t.Fatalf("SendToChannel: %v", err)
	}
	if n != 2 {
		t.Fatalf("expected 2 deliveries, got %d", n)
	}

	sort.Strings(delivered)
	if delivered[0] != "bob" || delivered[1] != "charlie" {
		t.Fatalf("unexpected deliveries: %v", delivered)
	}
}

func TestSendToChannelNonMember(t *testing.T) {
	h := NewHub(nopDeliver, nil, nil)
	ctx := context.Background()

	_ = h.CreateChannel(ctx, "private", "alice", CreateOpts{})
	_, err := h.SendToChannel(ctx, "private", "bob", "sneaky")
	if err == nil {
		t.Fatal("expected error sending as non-member")
	}
}

func TestSendToChannelNotFound(t *testing.T) {
	h := NewHub(nopDeliver, nil, nil)
	_, err := h.SendToChannel(context.Background(), "nope", "alice", "hi")
	if err == nil {
		t.Fatal("expected error for non-existent channel")
	}
}

func TestChannelHistory(t *testing.T) {
	h := NewHub(nopDeliver, nil, nil)
	ctx := context.Background()

	_ = h.CreateChannel(ctx, "log", "alice", CreateOpts{})

	for i := 0; i < 5; i++ {
		_, _ = h.SendToChannel(ctx, "log", "alice", "msg")
	}

	msgs, err := h.ChannelHistory(ctx, "log", 3)
	if err != nil {
		t.Fatalf("ChannelHistory: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(msgs))
	}

	msgs, err = h.ChannelHistory(ctx, "log", 0)
	if err != nil {
		t.Fatalf("ChannelHistory: %v", err)
	}
	if len(msgs) != 5 {
		t.Fatalf("expected 5 messages with default limit, got %d", len(msgs))
	}
}

func TestHistoryRingBufferWrap(t *testing.T) {
	h := NewHub(nopDeliver, nil, nil)
	ctx := context.Background()

	_ = h.CreateChannel(ctx, "tiny", "alice", CreateOpts{})

	ch := h.channels["tiny"]
	ch.mu.Lock()
	ch.msgs = make([]ChannelMessage, 3)
	ch.cap = 3
	ch.mu.Unlock()

	for i := 0; i < 5; i++ {
		_, _ = h.SendToChannel(ctx, "tiny", "alice", "msg")
	}

	msgs, _ := h.ChannelHistory(ctx, "tiny", 10)
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages after wrap, got %d", len(msgs))
	}
}

func TestInviteAndRemove(t *testing.T) {
	h := NewHub(nopDeliver, nil, nil)
	ctx := context.Background()

	_ = h.CreateChannel(ctx, "club", "alice", CreateOpts{})

	if err := h.InviteToChannel(ctx, "club", "alice", "bob"); err != nil {
		t.Fatalf("InviteToChannel: %v", err)
	}

	chs := h.ListChannels(ctx, "bob")
	if len(chs) != 1 {
		t.Fatal("bob should be in club after invite")
	}

	if err := h.InviteToChannel(ctx, "club", "bob", "charlie"); err == nil {
		t.Fatal("non-creator should not be able to invite")
	}

	if err := h.RemoveFromChannel(ctx, "club", "alice", "bob"); err != nil {
		t.Fatalf("RemoveFromChannel: %v", err)
	}

	chs = h.ListChannels(ctx, "bob")
	if len(chs) != 0 {
		t.Fatal("bob should not be in club after removal")
	}

	if err := h.RemoveFromChannel(ctx, "club", "bob", "alice"); err == nil {
		t.Fatal("non-creator should not be able to remove")
	}
}

func TestSubscribe(t *testing.T) {
	h := NewHub(nopDeliver, nil, nil)
	ctx := context.Background()

	_ = h.CreateChannel(ctx, "live", "alice", CreateOpts{})

	sub, err := h.Subscribe("live")
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer h.Unsubscribe("live", sub)

	_, _ = h.SendToChannel(ctx, "live", "alice", "hello")

	select {
	case msg := <-sub.C:
		if msg.Content != "hello" || msg.SenderID != "alice" {
			t.Fatalf("unexpected message: %+v", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for subscription message")
	}
}

func TestListAllChannels(t *testing.T) {
	h := NewHub(nopDeliver, nil, nil)
	ctx := context.Background()

	_ = h.CreateChannel(ctx, "a", "alice", CreateOpts{})
	_ = h.CreateChannel(ctx, "b", "bob", CreateOpts{})

	all := h.ListAllChannels()
	if len(all) != 2 {
		t.Fatalf("expected 2 channels, got %d", len(all))
	}
}
