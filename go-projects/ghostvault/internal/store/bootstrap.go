package store

import (
	"context"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/config"
)

// BootstrapClusterConfig seeds the singleton row from file/env defaults when DB fields are empty.
func (s *Store) BootstrapClusterConfig(ctx context.Context, cfg config.Config) (*ClusterConfig, error) {
	cur, err := s.GetClusterConfig(ctx)
	if err != nil {
		return nil, err
	}
	merged := *cur
	if merged.EmbeddingBaseURL == "" && cfg.OpenAIBaseURL != "" {
		merged.EmbeddingBaseURL = cfg.OpenAIBaseURL
	}
	if merged.EmbeddingAPIKey == "" && cfg.OpenAIAPIKey != "" {
		merged.EmbeddingAPIKey = cfg.OpenAIAPIKey
	}
	if merged.EmbeddingModel == "" {
		merged.EmbeddingModel = cfg.Embedding.Model
	}
	if merged.EmbeddingDim == 0 {
		merged.EmbeddingDim = cfg.Embedding.Dim
	}
	if err := s.UpsertClusterConfig(ctx, merged); err != nil {
		return nil, err
	}
	return s.GetClusterConfig(ctx)
}
