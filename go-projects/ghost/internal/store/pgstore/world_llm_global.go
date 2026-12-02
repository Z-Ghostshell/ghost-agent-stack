package pgstore

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// WorldLLMGlobalStore persists merged global LLM patch per world_id (empty string allowed).
type WorldLLMGlobalStore struct {
	pool *pgxpool.Pool
}

// Get returns the stored patch JSON for worldID, or nil if no row exists.
func (s *WorldLLMGlobalStore) Get(ctx context.Context, worldID string) (patch []byte, err error) {
	var raw []byte
	err = s.pool.QueryRow(ctx, `
		SELECT patch FROM world_llm_global WHERE world_id = $1
	`, worldID).Scan(&raw)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("pgstore: world_llm_global get %q: %w", worldID, err)
	}
	return raw, nil
}

// Upsert stores the merged global patch JSON for worldID.
func (s *WorldLLMGlobalStore) Upsert(ctx context.Context, worldID string, patch json.RawMessage) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO world_llm_global (world_id, patch, updated_at)
		VALUES ($1, $2::jsonb, now())
		ON CONFLICT (world_id) DO UPDATE SET patch = EXCLUDED.patch, updated_at = now()
	`, worldID, patch)
	if err != nil {
		return fmt.Errorf("pgstore: world_llm_global upsert %q: %w", worldID, err)
	}
	return nil
}

// Delete removes the global patch row for worldID.
func (s *WorldLLMGlobalStore) Delete(ctx context.Context, worldID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM world_llm_global WHERE world_id = $1`, worldID)
	if err != nil {
		return fmt.Errorf("pgstore: world_llm_global delete %q: %w", worldID, err)
	}
	return nil
}
