package pgstore

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

// defaultReminderReportLimit bounds an unbounded ListByAgent so a long-lived
// agent cannot return thousands of rows to the app's boot query.
const defaultReminderReportLimit = 50

type ReminderReportPGStore struct {
	pool *pgxpool.Pool
}

const reminderReportCols = `id, COALESCE(schedule_id, ''), agent_id, label, markdown,
	       due_at, late, tz, read_at, created_at`

func (s *ReminderReportPGStore) Create(ctx context.Context, r *store.ReminderReport) error {
	var scheduleID any
	if r.ScheduleID != "" {
		scheduleID = r.ScheduleID
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO reminder_reports (id, schedule_id, agent_id, label, markdown, due_at, late, tz)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, r.ID, scheduleID, r.AgentID, r.Label, r.Markdown, r.DueAt, r.Late, r.TZ)
	if err != nil {
		return fmt.Errorf("pgstore: create reminder report %q: %w", r.ID, err)
	}
	return nil
}

func (s *ReminderReportPGStore) Get(ctx context.Context, id string) (*store.ReminderReport, error) {
	r := &store.ReminderReport{}
	err := s.pool.QueryRow(ctx, `
		SELECT `+reminderReportCols+`
		FROM reminder_reports WHERE id = $1
	`, id).Scan(
		&r.ID, &r.ScheduleID, &r.AgentID, &r.Label, &r.Markdown,
		&r.DueAt, &r.Late, &r.TZ, &r.ReadAt, &r.CreatedAt,
	)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pgstore: get reminder report %q: %w", id, err)
	}
	return r, nil
}

func (s *ReminderReportPGStore) ListByAgent(ctx context.Context, agentID string, unreadOnly bool, limit int) ([]*store.ReminderReport, error) {
	if limit <= 0 {
		limit = defaultReminderReportLimit
	}
	query := `SELECT ` + reminderReportCols + ` FROM reminder_reports WHERE agent_id = $1`
	if unreadOnly {
		query += ` AND read_at IS NULL`
	}
	query += ` ORDER BY created_at DESC LIMIT $2`

	rows, err := s.pool.Query(ctx, query, agentID, limit)
	if err != nil {
		return nil, fmt.Errorf("pgstore: list reminder reports: %w", err)
	}
	defer rows.Close()

	var reports []*store.ReminderReport
	for rows.Next() {
		r := &store.ReminderReport{}
		if err := rows.Scan(
			&r.ID, &r.ScheduleID, &r.AgentID, &r.Label, &r.Markdown,
			&r.DueAt, &r.Late, &r.TZ, &r.ReadAt, &r.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("pgstore: scan reminder report row: %w", err)
		}
		reports = append(reports, r)
	}
	return reports, rows.Err()
}

func (s *ReminderReportPGStore) MarkRead(ctx context.Context, id string, readAt time.Time) error {
	// Idempotent: re-reading a report keeps the first read time, so "unread
	// since" stays meaningful if the user opens it twice.
	tag, err := s.pool.Exec(ctx, `
		UPDATE reminder_reports SET read_at = $2 WHERE id = $1 AND read_at IS NULL
	`, id, readAt)
	if err != nil {
		return fmt.Errorf("pgstore: mark reminder report read %q: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		// Either already read or gone. Distinguish so a caller marking a
		// deleted report does not look like success.
		var exists bool
		if err := s.pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM reminder_reports WHERE id = $1)`, id,
		).Scan(&exists); err != nil {
			return fmt.Errorf("pgstore: mark reminder report read %q: %w", id, err)
		}
		if !exists {
			return fmt.Errorf("pgstore: reminder report %q not found", id)
		}
	}
	return nil
}
