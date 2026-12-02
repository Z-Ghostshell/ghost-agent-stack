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

type TaskPGStore struct {
	pool *pgxpool.Pool
}

func (s *TaskPGStore) Create(ctx context.Context, t *store.Task) error {
	meta, err := json.Marshal(t.Metadata)
	if err != nil {
		return fmt.Errorf("pgstore: marshal task metadata: %w", err)
	}
	if t.Status == "" {
		t.Status = "todo"
	}
	intakeData, err := json.Marshal(t.IntakeData)
	if err != nil {
		return fmt.Errorf("pgstore: marshal task intake_data: %w", err)
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO tasks (id, world_id, owner_id, created_by, template, title, description, status, priority, metadata, intake_data, attempts)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`, t.ID, t.WorldID, t.OwnerID, t.CreatedBy, t.Template, t.Title, t.Description, t.Status, t.Priority, meta, intakeData, t.Attempts)
	if err != nil {
		return fmt.Errorf("pgstore: create task %q: %w", t.ID, err)
	}
	return nil
}

func (s *TaskPGStore) Get(ctx context.Context, id string) (*store.Task, error) {
	t := &store.Task{}
	var meta, intakeRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, COALESCE(world_id, ''), COALESCE(owner_id, ''), COALESCE(created_by, ''),
		       template, title, description, status, priority, metadata, intake_data, attempts, created_at, updated_at
		FROM tasks WHERE id = $1
	`, id).Scan(
		&t.ID, &t.WorldID, &t.OwnerID, &t.CreatedBy, &t.Template, &t.Title, &t.Description,
		&t.Status, &t.Priority, &meta, &intakeRaw, &t.Attempts, &t.CreatedAt, &t.UpdatedAt,
	)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pgstore: get task %q: %w", id, err)
	}
	if err := json.Unmarshal(meta, &t.Metadata); err != nil {
		return nil, fmt.Errorf("pgstore: unmarshal task metadata: %w", err)
	}
	if len(intakeRaw) > 0 {
		if err := json.Unmarshal(intakeRaw, &t.IntakeData); err != nil {
			return nil, fmt.Errorf("pgstore: unmarshal task intake_data: %w", err)
		}
	}
	return t, nil
}

func (s *TaskPGStore) List(ctx context.Context, ownerID string, statuses []string) ([]*store.Task, error) {
	query := `
		SELECT id, COALESCE(world_id, ''), COALESCE(owner_id, ''), COALESCE(created_by, ''),
		       template, title, description, status, priority, metadata, intake_data, attempts, created_at, updated_at
		FROM tasks
	`
	var conditions []string
	var args []any
	argN := 1

	if ownerID != "" {
		conditions = append(conditions, fmt.Sprintf("owner_id = $%d", argN))
		args = append(args, ownerID)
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
	query += " ORDER BY priority DESC, created_at"

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("pgstore: list tasks: %w", err)
	}
	defer rows.Close()

	var tasks []*store.Task
	for rows.Next() {
		t := &store.Task{}
		var meta, intakeRaw []byte
		if err := rows.Scan(
			&t.ID, &t.WorldID, &t.OwnerID, &t.CreatedBy, &t.Template, &t.Title, &t.Description,
			&t.Status, &t.Priority, &meta, &intakeRaw, &t.Attempts, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("pgstore: scan task row: %w", err)
		}
		if err := json.Unmarshal(meta, &t.Metadata); err != nil {
			return nil, fmt.Errorf("pgstore: unmarshal task metadata: %w", err)
		}
		if len(intakeRaw) > 0 {
			if err := json.Unmarshal(intakeRaw, &t.IntakeData); err != nil {
				return nil, fmt.Errorf("pgstore: unmarshal task intake_data: %w", err)
			}
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

func (s *TaskPGStore) ListPaged(ctx context.Context, ownerID string, statuses []string, limit, offset int) (*store.TaskListResult, error) {
	query := `
		SELECT id, COALESCE(world_id, ''), COALESCE(owner_id, ''), COALESCE(created_by, ''),
		       template, title, description, status, priority, metadata, intake_data, attempts, created_at, updated_at,
		       COUNT(*) OVER() AS total_count
		FROM tasks
	`
	var conditions []string
	var args []any
	argN := 1

	if ownerID != "" {
		conditions = append(conditions, fmt.Sprintf("owner_id = $%d", argN))
		args = append(args, ownerID)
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
	query += " ORDER BY updated_at DESC, created_at DESC"

	if limit > 0 {
		query += fmt.Sprintf(" LIMIT $%d", argN)
		args = append(args, limit)
		argN++
		query += fmt.Sprintf(" OFFSET $%d", argN)
		args = append(args, offset)
	}

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("pgstore: list tasks paged: %w", err)
	}
	defer rows.Close()

	var tasks []*store.Task
	total := 0
	for rows.Next() {
		t := &store.Task{}
		var meta, intakeRaw []byte
		var rowTotal int
		if err := rows.Scan(
			&t.ID, &t.WorldID, &t.OwnerID, &t.CreatedBy, &t.Template, &t.Title, &t.Description,
			&t.Status, &t.Priority, &meta, &intakeRaw, &t.Attempts, &t.CreatedAt, &t.UpdatedAt,
			&rowTotal,
		); err != nil {
			return nil, fmt.Errorf("pgstore: scan task row (paged): %w", err)
		}
		if err := json.Unmarshal(meta, &t.Metadata); err != nil {
			return nil, fmt.Errorf("pgstore: unmarshal task metadata: %w", err)
		}
		if len(intakeRaw) > 0 {
			if err := json.Unmarshal(intakeRaw, &t.IntakeData); err != nil {
				return nil, fmt.Errorf("pgstore: unmarshal task intake_data: %w", err)
			}
		}
		total = rowTotal
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if tasks == nil {
		tasks = []*store.Task{}
	}
	return &store.TaskListResult{Tasks: tasks, Total: total}, nil
}

func (s *TaskPGStore) UpdateStatus(ctx context.Context, id string, status string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE tasks SET status = $2, updated_at = now() WHERE id = $1
	`, id, status)
	if err != nil {
		return fmt.Errorf("pgstore: update task status %q: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: task %q not found", id)
	}
	return nil
}

func (s *TaskPGStore) Update(ctx context.Context, t *store.Task) error {
	meta, err := json.Marshal(t.Metadata)
	if err != nil {
		return fmt.Errorf("pgstore: marshal task metadata: %w", err)
	}
	intakeData, err := json.Marshal(t.IntakeData)
	if err != nil {
		return fmt.Errorf("pgstore: marshal task intake_data: %w", err)
	}

	tag, err := s.pool.Exec(ctx, `
		UPDATE tasks
		SET owner_id = $2, title = $3, description = $4, status = $5,
		    priority = $6, metadata = $7, intake_data = $8, attempts = $9, updated_at = now()
		WHERE id = $1
	`, t.ID, t.OwnerID, t.Title, t.Description, t.Status, t.Priority, meta, intakeData, t.Attempts)
	if err != nil {
		return fmt.Errorf("pgstore: update task %q: %w", t.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: task %q not found", t.ID)
	}
	return nil
}

func (s *TaskPGStore) DeleteAll(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM tasks`)
	if err != nil {
		return 0, fmt.Errorf("pgstore: delete all tasks: %w", err)
	}
	return tag.RowsAffected(), nil
}
