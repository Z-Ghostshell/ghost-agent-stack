package store

import (
	"context"
	"time"
)

type ClusterConfig struct {
	EmbeddingBaseURL string
	EmbeddingAPIKey  string
	EmbeddingModel   string
	EmbeddingDim     int
	UpdatedAt        time.Time
}

func (s *Store) GetClusterConfig(ctx context.Context) (*ClusterConfig, error) {
	c := &ClusterConfig{}
	err := s.Pool.QueryRow(ctx, `
		SELECT embedding_base_url, embedding_api_key, embedding_model, embedding_dim, updated_at
		FROM cluster_config WHERE id = 1
	`).Scan(&c.EmbeddingBaseURL, &c.EmbeddingAPIKey, &c.EmbeddingModel, &c.EmbeddingDim, &c.UpdatedAt)
	return c, err
}

func (s *Store) UpsertClusterConfig(ctx context.Context, c ClusterConfig) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO cluster_config (id, embedding_base_url, embedding_api_key, embedding_model, embedding_dim, updated_at)
		VALUES (1, $1, $2, $3, $4, now())
		ON CONFLICT (id) DO UPDATE SET
			embedding_base_url = EXCLUDED.embedding_base_url,
			embedding_api_key = EXCLUDED.embedding_api_key,
			embedding_model = EXCLUDED.embedding_model,
			embedding_dim = EXCLUDED.embedding_dim,
			updated_at = now()
	`, c.EmbeddingBaseURL, c.EmbeddingAPIKey, c.EmbeddingModel, c.EmbeddingDim)
	return err
}
