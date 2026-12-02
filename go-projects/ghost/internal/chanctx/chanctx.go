package chanctx

import "context"

// ChannelContext provides callbacks for tools to interact with the channel
// (Slack, Discord, etc.) that originated the current request.
// Created per-request by the channel implementation and attached to the Envelope.
type ChannelContext struct {
	// SendMessage posts a message to the channel/thread. Required when context is present.
	SendMessage func(text string) error
	// SendProgress posts a progress/activity update to the channel. Used by tools
	// (e.g. cursor-agent streaming) to send incremental status that the frontend
	// groups into an activity bubble. Optional; callers should fall back to
	// SendMessage when nil.
	SendProgress func(text string) error
	// Handoff reassigns the current conversation to another agent. Optional; if nil,
	// handoff is not supported (e.g. API or WebSocket channel).
	Handoff func(agentID string, summary string) error
}

type ctxKey struct{}

// With returns a copy of ctx carrying cc.
func With(ctx context.Context, cc *ChannelContext) context.Context {
	return context.WithValue(ctx, ctxKey{}, cc)
}

// From extracts the ChannelContext from ctx, or nil if absent.
func From(ctx context.Context) *ChannelContext {
	cc, _ := ctx.Value(ctxKey{}).(*ChannelContext)
	return cc
}
