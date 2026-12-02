package chat

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// NormalizeChannelName trims whitespace and strips one leading '#' so agents
// can pass "#Townfolks" or "Townfolks" and resolve the same channel.
func NormalizeChannelName(name string) string {
	s := strings.TrimSpace(name)
	if strings.HasPrefix(s, "#") {
		s = strings.TrimSpace(s[1:])
	}
	return s
}

const defaultMessageCapacity = 1000

// ChannelMessage is a single message in a shared channel with sender attribution.
type ChannelMessage struct {
	ID         string    `json:"id"`
	Channel    string    `json:"channel"`
	SenderID   string    `json:"sender_id"`
	SenderName string    `json:"sender_name"`
	Content    string    `json:"content"`
	Timestamp  time.Time `json:"timestamp"`
}

// ChannelInfo is a summary of a shared channel returned by list operations.
type ChannelInfo struct {
	Name      string   `json:"name"`
	CreatorID string   `json:"creator_id"`
	Members   []string `json:"members"`
	Gated     bool     `json:"gated,omitempty"`
}

// CreateOpts controls how a channel is created.
type CreateOpts struct {
	TeamID  string
	Members []string
	// SkipCreator, when true, does not add the creator to the member list. The
	// creator still owns the channel (invite/remove). Use for moderator-created
	// player-only rooms so every chat line does not fan out to the moderator inbox.
	SkipCreator bool
	// Gated, when true, suppresses inbox delivery for messages sent to this
	// channel. Messages are still stored in history and forwarded to external
	// subscribers (dashboard WebSocket). Use with a moderator that grants
	// speaking turns via syscall.ask so agents read history explicitly instead
	// of being woken by every fan-out message.
	Gated bool
}

// DeliverFunc sends a channel message to an agent's inbox.
type DeliverFunc func(agentID, senderID, senderName, channelName, content string)

// ResolveTeamFunc returns agent IDs belonging to a team.
type ResolveTeamFunc func(teamID string) []string

// AgentNameFunc returns the display name for an agent ID.
type AgentNameFunc func(agentID string) string

// SharedChannel is a named multicast group with membership and message history.
type SharedChannel struct {
	Name      string
	CreatorID string
	Members   map[string]struct{}
	// Gated suppresses inbox delivery; messages are recorded in history and
	// pushed to external subscribers only.
	Gated bool

	mu   sync.RWMutex
	msgs []ChannelMessage
	head int
	full bool
	cap  int

	subs map[*ChannelSub]struct{}
}

func newSharedChannel(name, creatorID string, capacity int) *SharedChannel {
	if capacity <= 0 {
		capacity = defaultMessageCapacity
	}
	return &SharedChannel{
		Name:      name,
		CreatorID: creatorID,
		Members:   make(map[string]struct{}),
		msgs:      make([]ChannelMessage, capacity),
		cap:       capacity,
		subs:      make(map[*ChannelSub]struct{}),
	}
}

func (ch *SharedChannel) appendMessage(msg ChannelMessage) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	ch.msgs[ch.head] = msg
	ch.head = (ch.head + 1) % ch.cap
	if ch.head == 0 && !ch.full {
		ch.full = true
	}
	for sub := range ch.subs {
		select {
		case sub.C <- msg:
		default:
		}
	}
}

func (ch *SharedChannel) history(limit int) []ChannelMessage {
	ch.mu.RLock()
	defer ch.mu.RUnlock()

	var count int
	if ch.full {
		count = ch.cap
	} else {
		count = ch.head
	}
	if limit > 0 && limit < count {
		count = limit
	}
	if count == 0 {
		return nil
	}

	result := make([]ChannelMessage, count)
	var total int
	if ch.full {
		total = ch.cap
	} else {
		total = ch.head
	}
	start := total - count
	if ch.full {
		for i := 0; i < count; i++ {
			idx := (ch.head + start + i) % ch.cap
			result[i] = ch.msgs[idx]
		}
	} else {
		copy(result, ch.msgs[start:start+count])
	}
	return result
}

func (ch *SharedChannel) subscribe() *ChannelSub {
	sub := &ChannelSub{C: make(chan ChannelMessage, 64)}
	ch.mu.Lock()
	ch.subs[sub] = struct{}{}
	ch.mu.Unlock()
	return sub
}

func (ch *SharedChannel) unsubscribe(sub *ChannelSub) {
	ch.mu.Lock()
	delete(ch.subs, sub)
	ch.mu.Unlock()
	close(sub.C)
}

func (ch *SharedChannel) memberList() []string {
	members := make([]string, 0, len(ch.Members))
	for id := range ch.Members {
		members = append(members, id)
	}
	return members
}

// ChannelSub is an external subscription to a channel's message stream.
type ChannelSub struct {
	C chan ChannelMessage
}

// Hub manages all shared channels in a world.
type Hub struct {
	mu       sync.RWMutex
	channels map[string]*SharedChannel

	deliver     DeliverFunc
	resolveTeam ResolveTeamFunc
	agentName   AgentNameFunc
}

// NewHub creates a ChannelHub with the given callback functions.
func NewHub(deliver DeliverFunc, resolveTeam ResolveTeamFunc, agentName AgentNameFunc) *Hub {
	return &Hub{
		channels:    make(map[string]*SharedChannel),
		deliver:     deliver,
		resolveTeam: resolveTeam,
		agentName:   agentName,
	}
}

// CreateChannel creates a new named channel. The creator is automatically added as a member.
func (h *Hub) CreateChannel(_ context.Context, name, creatorID string, opts CreateOpts) error {
	name = NormalizeChannelName(name)
	if name == "" {
		return fmt.Errorf("channel name is required")
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	if _, exists := h.channels[name]; exists {
		return fmt.Errorf("channel %q already exists", name)
	}

	ch := newSharedChannel(name, creatorID, 0)
	ch.Gated = opts.Gated

	if !opts.SkipCreator {
		ch.Members[creatorID] = struct{}{}
	}

	if opts.TeamID != "" && h.resolveTeam != nil {
		for _, id := range h.resolveTeam(opts.TeamID) {
			ch.Members[id] = struct{}{}
		}
	}
	for _, id := range opts.Members {
		ch.Members[id] = struct{}{}
	}

	if len(ch.Members) == 0 {
		return fmt.Errorf("channel must have at least one member (add members/team_id, or omit skip_creator)")
	}

	h.channels[name] = ch
	return nil
}

// SendToChannel posts a message to a channel. The sender must be a member.
// The message is delivered to all other members' inboxes and to all external subscribers.
func (h *Hub) SendToChannel(_ context.Context, channelName, senderID, message string) (int, error) {
	channelName = NormalizeChannelName(channelName)
	h.mu.RLock()
	ch, ok := h.channels[channelName]
	h.mu.RUnlock()
	if !ok {
		return 0, fmt.Errorf("channel %q not found", channelName)
	}

	if _, member := ch.Members[senderID]; !member {
		return 0, fmt.Errorf("agent %q is not a member of channel %q", senderID, channelName)
	}

	senderName := senderID
	if h.agentName != nil {
		if n := h.agentName(senderID); n != "" {
			senderName = n
		}
	}

	canon := ch.Name
	msg := ChannelMessage{
		ID:         uuid.Must(uuid.NewV7()).String(),
		Channel:    canon,
		SenderID:   senderID,
		SenderName: senderName,
		Content:    message,
		Timestamp:  time.Now(),
	}

	ch.appendMessage(msg)

	sent := 0
	if h.deliver != nil && !ch.Gated {
		for memberID := range ch.Members {
			if memberID == senderID {
				continue
			}
			h.deliver(memberID, senderID, senderName, canon, message)
			sent++
		}
	}

	return sent, nil
}

// InviteToChannel adds an agent to a channel. Only the creator may invite.
func (h *Hub) InviteToChannel(_ context.Context, channelName, inviterID, agentID string) error {
	channelName = NormalizeChannelName(channelName)
	h.mu.RLock()
	ch, ok := h.channels[channelName]
	h.mu.RUnlock()
	if !ok {
		return fmt.Errorf("channel %q not found", channelName)
	}
	if ch.CreatorID != inviterID {
		return fmt.Errorf("only the channel creator can invite members")
	}
	ch.Members[agentID] = struct{}{}
	return nil
}

// RemoveFromChannel removes an agent from a channel. Only the creator may remove.
func (h *Hub) RemoveFromChannel(_ context.Context, channelName, removerID, agentID string) error {
	channelName = NormalizeChannelName(channelName)
	h.mu.RLock()
	ch, ok := h.channels[channelName]
	h.mu.RUnlock()
	if !ok {
		return fmt.Errorf("channel %q not found", channelName)
	}
	if ch.CreatorID != removerID {
		return fmt.Errorf("only the channel creator can remove members")
	}
	delete(ch.Members, agentID)
	return nil
}

// ListChannels returns channels that the given agent is a member of.
func (h *Hub) ListChannels(_ context.Context, agentID string) []ChannelInfo {
	h.mu.RLock()
	defer h.mu.RUnlock()

	var result []ChannelInfo
	for _, ch := range h.channels {
		if _, ok := ch.Members[agentID]; ok {
			result = append(result, ChannelInfo{
				Name:      ch.Name,
				CreatorID: ch.CreatorID,
				Members:   ch.memberList(),
				Gated:     ch.Gated,
			})
		}
	}
	return result
}

// ChannelHistory returns the most recent messages from a channel.
func (h *Hub) ChannelHistory(_ context.Context, channelName string, limit int) ([]ChannelMessage, error) {
	channelName = NormalizeChannelName(channelName)
	h.mu.RLock()
	ch, ok := h.channels[channelName]
	h.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("channel %q not found", channelName)
	}
	if limit <= 0 {
		limit = 50
	}
	return ch.history(limit), nil
}

// Subscribe returns a ChannelSub that receives all new messages for the named channel.
// Call Unsubscribe when done.
func (h *Hub) Subscribe(channelName string) (*ChannelSub, error) {
	channelName = NormalizeChannelName(channelName)
	h.mu.RLock()
	ch, ok := h.channels[channelName]
	h.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("channel %q not found", channelName)
	}
	return ch.subscribe(), nil
}

// Unsubscribe removes a subscription from a channel.
func (h *Hub) Unsubscribe(channelName string, sub *ChannelSub) {
	channelName = NormalizeChannelName(channelName)
	h.mu.RLock()
	ch, ok := h.channels[channelName]
	h.mu.RUnlock()
	if !ok {
		return
	}
	ch.unsubscribe(sub)
}

// Clear removes all channels and closes subscriber streams (e.g. on world unload).
func (h *Hub) Clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ch := range h.channels {
		ch.mu.Lock()
		for sub := range ch.subs {
			delete(ch.subs, sub)
			close(sub.C)
		}
		ch.mu.Unlock()
	}
	h.channels = make(map[string]*SharedChannel)
}

// ListAllChannels returns summaries of all channels (for admin/API use).
func (h *Hub) ListAllChannels() []ChannelInfo {
	h.mu.RLock()
	defer h.mu.RUnlock()

	result := make([]ChannelInfo, 0, len(h.channels))
	for _, ch := range h.channels {
		result = append(result, ChannelInfo{
			Name:      ch.Name,
			CreatorID: ch.CreatorID,
			Members:   ch.memberList(),
			Gated:     ch.Gated,
		})
	}
	return result
}
