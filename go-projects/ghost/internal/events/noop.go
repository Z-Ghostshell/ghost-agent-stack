package events

import (
	"context"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// NoopPublisher discards all events. Used when no external publisher is configured.
type NoopPublisher struct{}

func (NoopPublisher) Publish(_ context.Context, _ *types.Event) error { return nil }
func (NoopPublisher) Close() error                                    { return nil }

var _ Publisher = NoopPublisher{}
