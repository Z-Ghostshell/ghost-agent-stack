package pgstore

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

type ToolUsagePGStore struct {
	pool *pgxpool.Pool
}

func (s *ToolUsagePGStore) Upsert(ctx context.Context, buckets []store.ToolUsageBucket) error {
	if len(buckets) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pgstore: begin tool upsert tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	for _, b := range buckets {
		_, err := tx.Exec(ctx, `
			INSERT INTO tool_usage_daily (tool_name, day, calls, output_bytes)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (tool_name, day)
			DO UPDATE SET
				calls        = tool_usage_daily.calls        + EXCLUDED.calls,
				output_bytes = tool_usage_daily.output_bytes + EXCLUDED.output_bytes
		`, b.ToolName, b.Day, b.Calls, b.OutputBytes)
		if err != nil {
			return fmt.Errorf("pgstore: upsert tool usage for %q: %w", b.ToolName, err)
		}
	}
	return tx.Commit(ctx)
}

func (s *ToolUsagePGStore) QuerySince(ctx context.Context, cutoff time.Time) ([]store.ToolUsageBucket, error) {
	var query string
	var args []any
	if cutoff.IsZero() {
		query = `
			SELECT tool_name, SUM(calls), SUM(output_bytes)
			FROM tool_usage_daily
			GROUP BY tool_name
		`
	} else {
		query = `
			SELECT tool_name, SUM(calls), SUM(output_bytes)
			FROM tool_usage_daily
			WHERE day >= $1
			GROUP BY tool_name
		`
		args = append(args, cutoff)
	}

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("pgstore: query tool usage: %w", err)
	}
	defer rows.Close()

	var out []store.ToolUsageBucket
	for rows.Next() {
		var b store.ToolUsageBucket
		if err := rows.Scan(&b.ToolName, &b.Calls, &b.OutputBytes); err != nil {
			return nil, fmt.Errorf("pgstore: scan tool usage row: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *ToolUsagePGStore) Reset(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `TRUNCATE tool_usage_daily`)
	if err != nil {
		return fmt.Errorf("pgstore: truncate tool_usage_daily: %w", err)
	}
	return nil
}
