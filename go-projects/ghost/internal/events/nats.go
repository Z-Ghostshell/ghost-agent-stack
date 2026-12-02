package events

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// NATSPublisher publishes events to NATS JetStream.
// Subject pattern: gis.events.{agent_id}.{kind}
type NATSPublisher struct {
	nc     *nats.Conn
	js     jetstream.JetStream
	stream string
}

// NATSConfig holds NATS connection parameters.
type NATSConfig struct {
	URL    string // e.g. "nats://localhost:4222"
	Stream string // JetStream stream name, default "GIS_EVENTS"
}

// NewNATSPublisher connects to NATS and ensures the JetStream stream exists.
func NewNATSPublisher(ctx context.Context, cfg NATSConfig) (*NATSPublisher, error) {
	nc, err := nats.Connect(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("events/nats: connect: %w", err)
	}

	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("events/nats: jetstream: %w", err)
	}

	streamName := cfg.Stream
	if streamName == "" {
		streamName = "GIS_EVENTS"
	}

	_, err = js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:     streamName,
		Subjects: []string{"gis.events.>"},
		MaxAge:   7 * 24 * 3600_000_000_000, // 7 days
	})
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("events/nats: create stream: %w", err)
	}

	slog.Info("NATS event publisher connected", "url", cfg.URL, "stream", streamName)
	return &NATSPublisher{nc: nc, js: js, stream: streamName}, nil
}

func (p *NATSPublisher) Publish(_ context.Context, event *types.Event) error {
	data, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("events/nats: marshal: %w", err)
	}
	subject := fmt.Sprintf("gis.events.%s.%s", event.AgentID, event.Kind)
	_, err = p.js.Publish(context.Background(), subject, data)
	return err
}

func (p *NATSPublisher) Close() error {
	p.nc.Close()
	return nil
}

var _ Publisher = (*NATSPublisher)(nil)
