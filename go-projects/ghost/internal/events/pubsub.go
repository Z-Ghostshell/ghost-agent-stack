package events

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"

	"cloud.google.com/go/pubsub" //nolint:staticcheck // TODO: migrate to pubsub/v2

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// PubSubPublisher publishes events to Google Cloud Pub/Sub.
// Each event is published as a JSON message with agent_id, kind, and
// importance as message attributes for server-side filtering.
type PubSubPublisher struct {
	topic  *pubsub.Topic
	client *pubsub.Client
}

// PubSubConfig holds Google Pub/Sub connection parameters.
type PubSubConfig struct {
	ProjectID string // GCP project ID
	TopicID   string // Pub/Sub topic ID (e.g. "gis-events")
}

// NewPubSubPublisher creates a client and verifies the topic exists.
func NewPubSubPublisher(ctx context.Context, cfg PubSubConfig) (*PubSubPublisher, error) {
	client, err := pubsub.NewClient(ctx, cfg.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("events/pubsub: create client: %w", err)
	}

	topic := client.Topic(cfg.TopicID)
	exists, err := topic.Exists(ctx)
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("events/pubsub: check topic: %w", err)
	}
	if !exists {
		_ = client.Close()
		return nil, fmt.Errorf("events/pubsub: topic %q does not exist in project %q", cfg.TopicID, cfg.ProjectID)
	}

	slog.Info("Google Pub/Sub event publisher connected", "project", cfg.ProjectID, "topic", cfg.TopicID)
	return &PubSubPublisher{topic: topic, client: client}, nil
}

func (p *PubSubPublisher) Publish(ctx context.Context, event *types.Event) error {
	data, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("events/pubsub: marshal: %w", err)
	}

	msg := &pubsub.Message{
		Data: data,
		Attributes: map[string]string{
			"agent_id":   event.AgentID,
			"kind":       string(event.Kind),
			"importance": strconv.Itoa(int(event.Importance)),
		},
	}
	if event.Archetype != "" {
		msg.Attributes["archetype"] = event.Archetype
	}

	result := p.topic.Publish(ctx, msg)
	_, err = result.Get(ctx)
	return err
}

func (p *PubSubPublisher) Close() error {
	p.topic.Stop()
	return p.client.Close()
}

var _ Publisher = (*PubSubPublisher)(nil)
