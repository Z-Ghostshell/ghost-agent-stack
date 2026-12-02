package pgstore

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

// AgentRuntimeDebugStore implements store.AgentRuntimeDebugStore.
type AgentRuntimeDebugStore struct {
	pool *pgxpool.Pool
}

func (s *AgentRuntimeDebugStore) Get(ctx context.Context, agentID string) (*store.AgentRuntimeDebug, error) {
	var raw []byte
	var row store.AgentRuntimeDebug
	err := s.pool.QueryRow(ctx, `
		SELECT agent_id, deep_debug_enabled, tables_allowlist, max_bundle_bytes, redact_secrets, created_at, updated_at
		FROM agent_runtime_debug WHERE agent_id = $1
	`, agentID).Scan(
		&row.AgentID, &row.DeepDebugEnabled, &raw, &row.MaxBundleBytes, &row.RedactSecrets, &row.CreatedAt, &row.UpdatedAt,
	)
	if err == pgx.ErrNoRows {
		return &store.AgentRuntimeDebug{AgentID: agentID, RedactSecrets: true}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pgstore: get agent_runtime_debug %q: %w", agentID, err)
	}
	if err := json.Unmarshal(raw, &row.TablesAllowlist); err != nil {
		return nil, fmt.Errorf("pgstore: unmarshal tables_allowlist: %w", err)
	}
	if row.TablesAllowlist == nil {
		row.TablesAllowlist = []string{}
	}
	return &row, nil
}

func (s *AgentRuntimeDebugStore) Upsert(ctx context.Context, row *store.AgentRuntimeDebug) error {
	allow, err := json.Marshal(row.TablesAllowlist)
	if err != nil {
		return fmt.Errorf("pgstore: marshal tables_allowlist: %w", err)
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO agent_runtime_debug (agent_id, deep_debug_enabled, tables_allowlist, max_bundle_bytes, redact_secrets, updated_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (agent_id) DO UPDATE SET
			deep_debug_enabled = EXCLUDED.deep_debug_enabled,
			tables_allowlist = EXCLUDED.tables_allowlist,
			max_bundle_bytes = EXCLUDED.max_bundle_bytes,
			redact_secrets = EXCLUDED.redact_secrets,
			updated_at = now()
	`, row.AgentID, row.DeepDebugEnabled, allow, row.MaxBundleBytes, row.RedactSecrets)
	if err != nil {
		return fmt.Errorf("pgstore: upsert agent_runtime_debug %q: %w", row.AgentID, err)
	}
	return nil
}
