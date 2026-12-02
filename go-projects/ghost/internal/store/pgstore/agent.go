package pgstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

type AgentStore struct {
	pool *pgxpool.Pool
}

func (s *AgentStore) Create(ctx context.Context, a *store.Agent) error {
	overrides, err := json.Marshal(a.ConfigOverrides)
	if err != nil {
		return fmt.Errorf("pgstore: marshal config_overrides: %w", err)
	}
	meta, err := json.Marshal(a.Metadata)
	if err != nil {
		return fmt.Errorf("pgstore: marshal metadata: %w", err)
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO agents (id, archetype, name, owner_id, world_id, team_id, kind, status, config_overrides, metadata)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`, a.ID, a.Archetype, a.Name, a.OwnerID, a.WorldID, a.TeamID, a.Kind, a.Status, overrides, meta)
	if err != nil {
		return fmt.Errorf("pgstore: create agent %q: %w", a.ID, err)
	}
	return nil
}

func (s *AgentStore) Get(ctx context.Context, id string) (*store.Agent, error) {
	a := &store.Agent{}
	var overrides, meta []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, archetype, name, owner_id, world_id, COALESCE(team_id, ''), kind, status,
		       config_overrides, metadata, created_at, updated_at, last_active_at
		FROM agents WHERE id = $1
	`, id).Scan(
		&a.ID, &a.Archetype, &a.Name, &a.OwnerID, &a.WorldID, &a.TeamID,
		&a.Kind, &a.Status, &overrides, &meta,
		&a.CreatedAt, &a.UpdatedAt, &a.LastActiveAt,
	)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pgstore: get agent %q: %w", id, err)
	}
	if err := json.Unmarshal(overrides, &a.ConfigOverrides); err != nil {
		return nil, fmt.Errorf("pgstore: unmarshal config_overrides: %w", err)
	}
	if err := json.Unmarshal(meta, &a.Metadata); err != nil {
		return nil, fmt.Errorf("pgstore: unmarshal metadata: %w", err)
	}
	return a, nil
}

func (s *AgentStore) Update(ctx context.Context, a *store.Agent) error {
	overrides, err := json.Marshal(a.ConfigOverrides)
	if err != nil {
		return fmt.Errorf("pgstore: marshal config_overrides: %w", err)
	}
	meta, err := json.Marshal(a.Metadata)
	if err != nil {
		return fmt.Errorf("pgstore: marshal metadata: %w", err)
	}

	tag, err := s.pool.Exec(ctx, `
		UPDATE agents
		SET archetype = $2, name = $3, owner_id = $4, world_id = $5, team_id = $6,
		    kind = $7, status = $8, config_overrides = $9, metadata = $10,
		    updated_at = now()
		WHERE id = $1
	`, a.ID, a.Archetype, a.Name, a.OwnerID, a.WorldID, a.TeamID, a.Kind, a.Status, overrides, meta)
	if err != nil {
		return fmt.Errorf("pgstore: update agent %q: %w", a.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: agent %q not found", a.ID)
	}
	return nil
}

func (s *AgentStore) Delete(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM agents WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("pgstore: delete agent %q: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: agent %q not found", id)
	}
	return nil
}

func (s *AgentStore) List(ctx context.Context, filter store.AgentFilter) ([]*store.Agent, error) {
	query := `
		SELECT id, archetype, name, owner_id, world_id, COALESCE(team_id, ''), kind, status,
		       config_overrides, metadata, created_at, updated_at, last_active_at
		FROM agents
	`
	var conditions []string
	var args []any
	argN := 1

	if filter.WorldID != "" {
		conditions = append(conditions, fmt.Sprintf("world_id = $%d", argN))
		args = append(args, filter.WorldID)
		argN++
	}
	if filter.Archetype != "" {
		conditions = append(conditions, fmt.Sprintf("archetype = $%d", argN))
		args = append(args, filter.Archetype)
		argN++
	}
	if filter.Status != "" {
		conditions = append(conditions, fmt.Sprintf("status = $%d", argN))
		args = append(args, filter.Status)
		argN++
	}
	if filter.OwnerID != "" {
		conditions = append(conditions, fmt.Sprintf("owner_id = $%d", argN))
		args = append(args, filter.OwnerID)
	}

	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY created_at"

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("pgstore: list agents: %w", err)
	}
	defer rows.Close()

	var agents []*store.Agent
	for rows.Next() {
		a := &store.Agent{}
		var overrides, meta []byte
		if err := rows.Scan(
			&a.ID, &a.Archetype, &a.Name, &a.OwnerID, &a.WorldID, &a.TeamID,
			&a.Kind, &a.Status, &overrides, &meta,
			&a.CreatedAt, &a.UpdatedAt, &a.LastActiveAt,
		); err != nil {
			return nil, fmt.Errorf("pgstore: scan agent row: %w", err)
		}
		if err := json.Unmarshal(overrides, &a.ConfigOverrides); err != nil {
			return nil, fmt.Errorf("pgstore: unmarshal config_overrides: %w", err)
		}
		if err := json.Unmarshal(meta, &a.Metadata); err != nil {
			return nil, fmt.Errorf("pgstore: unmarshal metadata: %w", err)
		}
		agents = append(agents, a)
	}
	return agents, rows.Err()
}

func (s *AgentStore) UpdateStatus(ctx context.Context, id string, status string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE agents SET status = $2, updated_at = now() WHERE id = $1
	`, id, status)
	if err != nil {
		return fmt.Errorf("pgstore: update status for %q: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: agent %q not found", id)
	}
	return nil
}

func (s *AgentStore) Touch(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE agents SET last_active_at = now(), updated_at = now() WHERE id = $1
	`, id)
	if err != nil {
		return fmt.Errorf("pgstore: touch agent %q: %w", id, err)
	}
	return nil
}

func (s *AgentStore) CleanData(ctx context.Context, id string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pgstore: begin clean tx for %q: %w", id, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "DELETE FROM memories WHERE agent_id = $1", id); err != nil {
		return fmt.Errorf("pgstore: clean memories for %q: %w", id, err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM agent_skills WHERE agent_id = $1", id); err != nil {
		return fmt.Errorf("pgstore: clean skills for %q: %w", id, err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE agents SET last_active_at = NULL, updated_at = now() WHERE id = $1
	`, id); err != nil {
		return fmt.Errorf("pgstore: reset agent %q timestamps: %w", id, err)
	}

	return tx.Commit(ctx)
}
