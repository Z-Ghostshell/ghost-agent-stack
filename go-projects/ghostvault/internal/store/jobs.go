package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) ClaimJob(ctx context.Context, workerID string) (*Job, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	j := &Job{}
	err = tx.QueryRow(ctx, `
		SELECT id, version_id, tenant_id, status, attempts, error, locked_by, locked_at, available_at, created_at, updated_at
		FROM index_jobs
		WHERE status = 'pending' AND available_at <= now()
		ORDER BY available_at
		LIMIT 1
		FOR UPDATE SKIP LOCKED
	`).Scan(&j.ID, &j.VersionID, &j.TenantID, &j.Status, &j.Attempts, &j.Error, &j.LockedBy, &j.LockedAt, &j.AvailableAt, &j.CreatedAt, &j.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE index_jobs SET status='running', locked_by=$1, locked_at=now(), updated_at=now()
		WHERE id=$2
	`, workerID, j.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	j.Status = "running"
	return j, nil
}

func (s *Store) MarkJobDone(ctx context.Context, jobID uuid.UUID) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE index_jobs SET status='done', error=NULL, locked_by=NULL, locked_at=NULL, updated_at=now()
		WHERE id=$1
	`, jobID)
	return err
}

func (s *Store) MarkJobFailed(ctx context.Context, jobID uuid.UUID, msg string, attempts, maxAttempts int, backoff time.Duration) error {
	if attempts >= maxAttempts {
		_, err := s.Pool.Exec(ctx, `
			UPDATE index_jobs SET status='failed', error=$1, attempts=$2, locked_by=NULL, locked_at=NULL, updated_at=now()
			WHERE id=$3
		`, msg, attempts, jobID)
		return err
	}
	_, err := s.Pool.Exec(ctx, `
		UPDATE index_jobs SET status='pending', error=$1, attempts=$2, locked_by=NULL, locked_at=NULL,
			available_at=now() + $3::interval, updated_at=now()
		WHERE id=$4
	`, msg, attempts, backoff.String(), jobID)
	return err
}

func (s *Store) RequeueStuckJobs(ctx context.Context, timeout time.Duration) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE index_jobs
		SET status='pending', locked_by=NULL, locked_at=NULL, updated_at=now(), available_at=now()
		WHERE status='running' AND locked_at < now() - $1::interval
	`, timeout.String())
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *Store) ListJobs(ctx context.Context, tenantID uuid.UUID, status string, limit int) ([]*Job, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `
		SELECT id, version_id, tenant_id, status, attempts, error, locked_by, locked_at, available_at, created_at, updated_at
		FROM index_jobs WHERE tenant_id = $1
	`
	args := []any{tenantID}
	if status != "" {
		q += ` AND status = $2`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC LIMIT ` + itoa(limit)
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Job
	for rows.Next() {
		j := &Job{}
		if err := rows.Scan(&j.ID, &j.VersionID, &j.TenantID, &j.Status, &j.Attempts, &j.Error, &j.LockedBy, &j.LockedAt, &j.AvailableAt, &j.CreatedAt, &j.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func itoa(n int) string {
	if n <= 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
