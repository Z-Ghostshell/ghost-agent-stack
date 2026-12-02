package events

import (
	"context"
	"log/slog"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// Publisher pushes events to an external message bus (NATS, etc.).
type Publisher interface {
	Publish(ctx context.Context, event *types.Event) error
	Close() error
}

// StoreEmitter implements Emitter by appending to a Store and optionally
// forwarding to an external Publisher.
type StoreEmitter struct {
	store     Store
	publisher Publisher
}

func NewStoreEmitter(store Store, publisher Publisher) *StoreEmitter {
	return &StoreEmitter{store: store, publisher: publisher}
}

func (e *StoreEmitter) Emit(ctx context.Context, event *types.Event) {
	if err := e.store.Append(ctx, event); err != nil {
		slog.Error("events: failed to append event", "event_id", event.ID, "error", err)
	}
	if e.publisher != nil {
		if err := e.publisher.Publish(ctx, event); err != nil {
			slog.Error("events: failed to publish event", "event_id", event.ID, "error", err)
		}
	}
}

var _ Emitter = (*StoreEmitter)(nil)
