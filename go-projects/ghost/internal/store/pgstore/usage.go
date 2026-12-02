package pgstore

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

type TokenUsagePGStore struct {
	pool *pgxpool.Pool
}

func (s *TokenUsagePGStore) Upsert(ctx context.Context, buckets []store.TokenUsageBucket) error {
	if len(buckets) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pgstore: begin upsert tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	for _, b := range buckets {
		_, err := tx.Exec(ctx, `
			INSERT INTO token_usage_daily (agent_id, provider, model, day, input_tokens, output_tokens, action_points, calls, llm_failures)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (agent_id, provider, model, day)
			DO UPDATE SET
				input_tokens  = token_usage_daily.input_tokens  + EXCLUDED.input_tokens,
				output_tokens = token_usage_daily.output_tokens + EXCLUDED.output_tokens,
				action_points = token_usage_daily.action_points + EXCLUDED.action_points,
				calls         = token_usage_daily.calls         + EXCLUDED.calls,
				llm_failures  = token_usage_daily.llm_failures  + EXCLUDED.llm_failures
		`, b.AgentID, b.Provider, b.Model, b.Day, b.InputTokens, b.OutputTokens, b.ActionPoints, b.Calls, b.LLMFailures)
		if err != nil {
			return fmt.Errorf("pgstore: upsert token usage for %q: %w", b.AgentID, err)
		}
	}
	return tx.Commit(ctx)
}

func (s *TokenUsagePGStore) QuerySince(ctx context.Context, cutoff time.Time) ([]store.TokenUsageBucket, error) {
	var query string
	var args []any
	if cutoff.IsZero() {
		query = `
			SELECT agent_id, provider, model,
			       SUM(input_tokens), SUM(output_tokens), SUM(action_points), SUM(calls), SUM(llm_failures)
			FROM token_usage_daily
			GROUP BY agent_id, provider, model
		`
	} else {
		query = `
			SELECT agent_id, provider, model,
			       SUM(input_tokens), SUM(output_tokens), SUM(action_points), SUM(calls), SUM(llm_failures)
			FROM token_usage_daily
			WHERE day >= $1
			GROUP BY agent_id, provider, model
		`
		args = append(args, cutoff)
	}

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("pgstore: query token usage: %w", err)
	}
	defer rows.Close()

	var out []store.TokenUsageBucket
	for rows.Next() {
		var b store.TokenUsageBucket
		if err := rows.Scan(&b.AgentID, &b.Provider, &b.Model, &b.InputTokens, &b.OutputTokens, &b.ActionPoints, &b.Calls, &b.LLMFailures); err != nil {
			return nil, fmt.Errorf("pgstore: scan token usage row: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *TokenUsagePGStore) Reset(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `TRUNCATE token_usage_daily`)
	if err != nil {
		return fmt.Errorf("pgstore: truncate token_usage_daily: %w", err)
	}
	return nil
}
