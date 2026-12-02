package pgstore

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

type MemoryPGStore struct {
	pool *pgxpool.Pool
}

func (s *MemoryPGStore) Save(ctx context.Context, agentID string, content string, turnNumber int, tokenEstimate int, source store.MemorySource) error {
	if source == "" {
		source = store.MemorySourceTurn
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO memories (agent_id, content, turn_number, token_estimate, source)
		VALUES ($1, $2, $3, $4, $5)
	`, agentID, content, turnNumber, tokenEstimate, string(source))
	if err != nil {
		return fmt.Errorf("pgstore: save memory for %q: %w", agentID, err)
	}
	return nil
}

// Retrieve returns memories newest-first, stopping once the cumulative
// token count exceeds tokenBudget. If tokenBudget <= 0, all memories are returned.
func (s *MemoryPGStore) Retrieve(ctx context.Context, agentID string, tokenBudget int) ([]store.Memory, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, agent_id, content, turn_number, token_estimate, source, created_at
		FROM memories
		WHERE agent_id = $1
		ORDER BY created_at DESC
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("pgstore: retrieve memories for %q: %w", agentID, err)
	}
	defer rows.Close()

	var memories []store.Memory
	totalTokens := 0
	for rows.Next() {
		var m store.Memory
		var src string
		if err := rows.Scan(&m.ID, &m.AgentID, &m.Content, &m.TurnNumber, &m.TokenEstimate, &src, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("pgstore: scan memory row: %w", err)
		}
		m.Source = store.MemorySource(src)
		if tokenBudget > 0 && totalTokens+m.TokenEstimate > tokenBudget && len(memories) > 0 {
			break
		}
		totalTokens += m.TokenEstimate
		memories = append(memories, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pgstore: iterate memories: %w", err)
	}

	// Reverse to chronological order (oldest first) for prompt assembly.
	for i, j := 0, len(memories)-1; i < j; i, j = i+1, j-1 {
		memories[i], memories[j] = memories[j], memories[i]
	}
	return memories, nil
}

// Prune deletes the oldest memories beyond keepCount for an agent.
// Returns the number of rows deleted.
func (s *MemoryPGStore) Prune(ctx context.Context, agentID string, keepCount int) (int, error) {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM memories
		WHERE agent_id = $1 AND id NOT IN (
			SELECT id FROM memories
			WHERE agent_id = $1
			ORDER BY created_at DESC
			LIMIT $2
		)
	`, agentID, keepCount)
	if err != nil {
		return 0, fmt.Errorf("pgstore: prune memories for %q: %w", agentID, err)
	}
	return int(tag.RowsAffected()), nil
}

// Consolidate atomically replaces all entries except the keepRecent most recent
// with a single consolidated entry. The consolidated entry's created_at is
// backdated to 1 second before the oldest kept entry so Retrieve returns it first.
func (s *MemoryPGStore) Consolidate(ctx context.Context, agentID string, consolidated string, keepRecent int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pgstore: consolidate begin tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	// Find the created_at of the oldest entry we will keep.
	var anchorTime *time.Time
	err = tx.QueryRow(ctx, `
		SELECT MIN(created_at) FROM (
			SELECT created_at FROM memories
			WHERE agent_id = $1
			ORDER BY created_at DESC
			LIMIT $2
		) sub
	`, agentID, keepRecent).Scan(&anchorTime)
	if err != nil || anchorTime == nil {
		return fmt.Errorf("pgstore: consolidate anchor query: %w", err)
	}

	// Delete everything except the keepRecent most recent.
	_, err = tx.Exec(ctx, `
		DELETE FROM memories
		WHERE agent_id = $1 AND id NOT IN (
			SELECT id FROM memories
			WHERE agent_id = $1
			ORDER BY created_at DESC
			LIMIT $2
		)
	`, agentID, keepRecent)
	if err != nil {
		return fmt.Errorf("pgstore: consolidate delete: %w", err)
	}

	// Insert the consolidated entry backdated before the kept entries.
	consolidatedAt := anchorTime.Add(-time.Second)
	tokenEst := len(consolidated) / 4
	if tokenEst == 0 && len(consolidated) > 0 {
		tokenEst = 1
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO memories (agent_id, content, turn_number, token_estimate, source, created_at)
		VALUES ($1, $2, 0, $3, $4, $5)
	`, agentID, consolidated, tokenEst, string(store.MemorySourceTurn), consolidatedAt)
	if err != nil {
		return fmt.Errorf("pgstore: consolidate insert: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pgstore: consolidate commit: %w", err)
	}
	return nil
}

func (s *MemoryPGStore) TotalTokens(ctx context.Context, agentID string) (int, error) {
	var total int
	err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(token_estimate), 0) FROM memories WHERE agent_id = $1
	`, agentID).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("pgstore: total tokens for %q: %w", agentID, err)
	}
	return total, nil
}

// DeleteAll removes every memory row for all agents.
func (s *MemoryPGStore) DeleteAll(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM memories`)
	if err != nil {
		return 0, fmt.Errorf("pgstore: delete all memories: %w", err)
	}
	return tag.RowsAffected(), nil
}
