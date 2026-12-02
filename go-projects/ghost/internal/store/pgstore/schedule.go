package pgstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

type SchedulePGStore struct {
	pool *pgxpool.Pool
}

func (s *SchedulePGStore) Create(ctx context.Context, sc *store.Schedule) error {
	meta, err := json.Marshal(sc.Metadata)
	if err != nil {
		return fmt.Errorf("pgstore: marshal schedule metadata: %w", err)
	}
	if sc.Status == "" {
		sc.Status = "armed"
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO schedules (id, agent_id, kind, label, message, fire_at, cron_expr, status, metadata)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`, sc.ID, sc.AgentID, sc.Kind, sc.Label, sc.Message, sc.FireAt, sc.CronExpr, sc.Status, meta)
	if err != nil {
		return fmt.Errorf("pgstore: create schedule %q: %w", sc.ID, err)
	}
	return nil
}

func (s *SchedulePGStore) Get(ctx context.Context, id string) (*store.Schedule, error) {
	sc := &store.Schedule{}
	var meta []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, agent_id, kind, label, message, fire_at,
		       COALESCE(cron_expr, ''), status, metadata, created_at, fired_at
		FROM schedules WHERE id = $1
	`, id).Scan(
		&sc.ID, &sc.AgentID, &sc.Kind, &sc.Label, &sc.Message, &sc.FireAt,
		&sc.CronExpr, &sc.Status, &meta, &sc.CreatedAt, &sc.FiredAt,
	)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pgstore: get schedule %q: %w", id, err)
	}
	if err := json.Unmarshal(meta, &sc.Metadata); err != nil {
		return nil, fmt.Errorf("pgstore: unmarshal schedule metadata: %w", err)
	}
	return sc, nil
}

func (s *SchedulePGStore) ListByAgent(ctx context.Context, agentID string, statuses []string) ([]*store.Schedule, error) {
	query := `
		SELECT id, agent_id, kind, label, message, fire_at,
		       COALESCE(cron_expr, ''), status, metadata, created_at, fired_at
		FROM schedules
	`
	var conditions []string
	var args []any
	argN := 1

	if agentID != "" {
		conditions = append(conditions, fmt.Sprintf("agent_id = $%d", argN))
		args = append(args, agentID)
		argN++
	}
	if len(statuses) > 0 {
		placeholders := make([]string, len(statuses))
		for i, st := range statuses {
			placeholders[i] = fmt.Sprintf("$%d", argN)
			args = append(args, st)
			argN++
		}
		conditions = append(conditions, fmt.Sprintf("status IN (%s)", strings.Join(placeholders, ", ")))
	}

	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY fire_at ASC"

	return s.scanSchedules(ctx, query, args)
}

func (s *SchedulePGStore) ListDue(ctx context.Context, now time.Time) ([]*store.Schedule, error) {
	query := `
		SELECT id, agent_id, kind, label, message, fire_at,
		       COALESCE(cron_expr, ''), status, metadata, created_at, fired_at
		FROM schedules
		WHERE status = 'armed' AND fire_at <= $1
		ORDER BY fire_at ASC
	`
	return s.scanSchedules(ctx, query, []any{now})
}

func (s *SchedulePGStore) MarkFired(ctx context.Context, id string, firedAt time.Time) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE schedules SET status = 'fired', fired_at = $2 WHERE id = $1
	`, id, firedAt)
	if err != nil {
		return fmt.Errorf("pgstore: mark schedule fired %q: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: schedule %q not found", id)
	}
	return nil
}

func (s *SchedulePGStore) UpdateFireAt(ctx context.Context, id string, nextFireAt time.Time) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE schedules SET fire_at = $2 WHERE id = $1 AND status = 'armed'
	`, id, nextFireAt)
	if err != nil {
		return fmt.Errorf("pgstore: update schedule fire_at %q: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: schedule %q not found or not armed", id)
	}
	return nil
}

func (s *SchedulePGStore) Cancel(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE schedules SET status = 'cancelled' WHERE id = $1 AND status = 'armed'
	`, id)
	if err != nil {
		return fmt.Errorf("pgstore: cancel schedule %q: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: schedule %q not found or not armed", id)
	}
	return nil
}

func (s *SchedulePGStore) scanSchedules(ctx context.Context, query string, args []any) ([]*store.Schedule, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("pgstore: list schedules: %w", err)
	}
	defer rows.Close()

	var schedules []*store.Schedule
	for rows.Next() {
		sc := &store.Schedule{}
		var meta []byte
		if err := rows.Scan(
			&sc.ID, &sc.AgentID, &sc.Kind, &sc.Label, &sc.Message, &sc.FireAt,
			&sc.CronExpr, &sc.Status, &meta, &sc.CreatedAt, &sc.FiredAt,
		); err != nil {
			return nil, fmt.Errorf("pgstore: scan schedule row: %w", err)
		}
		if err := json.Unmarshal(meta, &sc.Metadata); err != nil {
			return nil, fmt.Errorf("pgstore: unmarshal schedule metadata: %w", err)
		}
		schedules = append(schedules, sc)
	}
	return schedules, rows.Err()
}
