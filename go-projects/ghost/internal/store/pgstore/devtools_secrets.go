package pgstore

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

// DevtoolsSecretsPGStore implements store.DevtoolsSecretsStore.
type DevtoolsSecretsPGStore struct {
	pool *pgxpool.Pool
}

func scanDevtoolsSecret(row pgx.Row) (*store.DevtoolsSecret, error) {
	var s store.DevtoolsSecret
	var teamID, agentID *string
	err := row.Scan(&s.ID, &s.Scope, &teamID, &agentID, &s.SecretKey, &s.ValueEnc, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if teamID != nil {
		s.TeamID = *teamID
	}
	if agentID != nil {
		s.AgentID = *agentID
	}
	return &s, nil
}

// ListAll returns every secret row (including ciphertext).
func (s *DevtoolsSecretsPGStore) ListAll(ctx context.Context) ([]*store.DevtoolsSecret, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, scope, team_id, agent_id, secret_key, value_enc, created_at, updated_at
		FROM devtools_secrets
		ORDER BY scope, COALESCE(team_id, ''), COALESCE(agent_id, ''), secret_key
	`)
	if err != nil {
		return nil, fmt.Errorf("pgstore: list devtools_secrets: %w", err)
	}
	defer rows.Close()
	var out []*store.DevtoolsSecret
	for rows.Next() {
		rec, err := scanDevtoolsSecret(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ListForAgent returns rows applicable when resolving env for an agent.
func (s *DevtoolsSecretsPGStore) ListForAgent(ctx context.Context, teamID, agentID string) ([]*store.DevtoolsSecret, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, scope, team_id, agent_id, secret_key, value_enc, created_at, updated_at
		FROM devtools_secrets
		WHERE scope = 'global'
		   OR (scope = 'team' AND team_id = $1 AND $1 <> '')
		   OR (scope = 'agent' AND agent_id = $2)
	`, teamID, agentID)
	if err != nil {
		return nil, fmt.Errorf("pgstore: list devtools_secrets for agent: %w", err)
	}
	defer rows.Close()
	var out []*store.DevtoolsSecret
	for rows.Next() {
		rec, err := scanDevtoolsSecret(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// Upsert inserts or updates a secret by scope + natural key.
func (s *DevtoolsSecretsPGStore) Upsert(ctx context.Context, scope, teamID, agentID, secretKey string, valueEnc []byte) (string, error) {
	switch scope {
	case "global":
		var id string
		err := s.pool.QueryRow(ctx, `
			INSERT INTO devtools_secrets (scope, team_id, agent_id, secret_key, value_enc)
			VALUES ('global', NULL, NULL, $1, $2)
			ON CONFLICT (secret_key) WHERE scope = 'global'
			DO UPDATE SET value_enc = EXCLUDED.value_enc, updated_at = now()
			RETURNING id::text
		`, secretKey, valueEnc).Scan(&id)
		if err != nil {
			return "", fmt.Errorf("pgstore: upsert global devtools secret: %w", err)
		}
		return id, nil
	case "team":
		var id string
		err := s.pool.QueryRow(ctx, `
			INSERT INTO devtools_secrets (scope, team_id, agent_id, secret_key, value_enc)
			VALUES ('team', $1, NULL, $2, $3)
			ON CONFLICT (team_id, secret_key) WHERE scope = 'team'
			DO UPDATE SET value_enc = EXCLUDED.value_enc, updated_at = now()
			RETURNING id::text
		`, teamID, secretKey, valueEnc).Scan(&id)
		if err != nil {
			return "", fmt.Errorf("pgstore: upsert team devtools secret: %w", err)
		}
		return id, nil
	case "agent":
		var id string
		err := s.pool.QueryRow(ctx, `
			INSERT INTO devtools_secrets (scope, team_id, agent_id, secret_key, value_enc)
			VALUES ('agent', NULL, $1, $2, $3)
			ON CONFLICT (agent_id, secret_key) WHERE scope = 'agent'
			DO UPDATE SET value_enc = EXCLUDED.value_enc, updated_at = now()
			RETURNING id::text
		`, agentID, secretKey, valueEnc).Scan(&id)
		if err != nil {
			return "", fmt.Errorf("pgstore: upsert agent devtools secret: %w", err)
		}
		return id, nil
	default:
		return "", fmt.Errorf("pgstore: invalid devtools secret scope %q", scope)
	}
}

// Delete removes a row and returns scope identifiers and secret_key for refresh routing.
func (s *DevtoolsSecretsPGStore) Delete(ctx context.Context, id string) (scopeOut, teamIDOut, agentIDOut, secretKeyOut string, err error) {
	err = s.pool.QueryRow(ctx, `
		DELETE FROM devtools_secrets WHERE id = $1::uuid
		RETURNING scope, COALESCE(team_id, ''), COALESCE(agent_id, ''), secret_key
	`, id).Scan(&scopeOut, &teamIDOut, &agentIDOut, &secretKeyOut)
	if err == pgx.ErrNoRows {
		return "", "", "", "", fmt.Errorf("pgstore: devtools secret %q not found", id)
	}
	if err != nil {
		return "", "", "", "", fmt.Errorf("pgstore: delete devtools secret: %w", err)
	}
	return scopeOut, teamIDOut, agentIDOut, secretKeyOut, nil
}
