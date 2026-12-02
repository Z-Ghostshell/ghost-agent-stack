package channel

import "context"

// Channel is the interface for external communication channels
// (Slack, Discord, Web UI, etc.) that connect users to agents.
//
// Each channel implementation bridges its platform's messaging protocol
// to the agent's Send/Subscribe model.
type Channel interface {
	// Name returns the channel type identifier (e.g. "slack", "discord", "webui").
	Name() string

	// Start connects to the external platform and begins routing messages.
	// It should block until ctx is cancelled or a fatal error occurs.
	Start(ctx context.Context) error

	// Stop performs graceful shutdown of the channel.
	Stop() error
}
