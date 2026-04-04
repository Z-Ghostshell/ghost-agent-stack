package pgstore

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost/internal/store"
)

type SkillPGStore struct {
	pool *pgxpool.Pool
}

func (s *SkillPGStore) Acquire(ctx context.Context, agentID, skillName string) error {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO agent_skills (agent_id, skill_name, active)
		VALUES ($1, $2, true)
		ON CONFLICT (agent_id, skill_name) DO NOTHING
	`, agentID, skillName)
	if err != nil {
		return fmt.Errorf("pgstore: acquire skill %q for %q: %w", skillName, agentID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: skill %q already acquired by %q", skillName, agentID)
	}
	return nil
}

func (s *SkillPGStore) Drop(ctx context.Context, agentID, skillName string) error {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM agent_skills WHERE agent_id = $1 AND skill_name = $2
	`, agentID, skillName)
	if err != nil {
		return fmt.Errorf("pgstore: drop skill %q for %q: %w", skillName, agentID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: skill %q not acquired by %q", skillName, agentID)
	}
	return nil
}

func (s *SkillPGStore) SetActive(ctx context.Context, agentID, skillName string, active bool) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE agent_skills SET active = $3 WHERE agent_id = $1 AND skill_name = $2
	`, agentID, skillName, active)
	if err != nil {
		return fmt.Errorf("pgstore: set active for skill %q: %w", skillName, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: skill %q not acquired by %q", skillName, agentID)
	}
	return nil
}

func (s *SkillPGStore) Active(ctx context.Context, agentID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT skill_name FROM agent_skills
		WHERE agent_id = $1 AND active = true
		ORDER BY acquired_at
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("pgstore: active skills for %q: %w", agentID, err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("pgstore: scan skill name: %w", err)
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (s *SkillPGStore) All(ctx context.Context, agentID string) ([]store.SkillEntry, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT agent_id, skill_name, active, acquired_at
		FROM agent_skills
		WHERE agent_id = $1
		ORDER BY acquired_at
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("pgstore: all skills for %q: %w", agentID, err)
	}
	defer rows.Close()

	var entries []store.SkillEntry
	for rows.Next() {
		var e store.SkillEntry
		if err := rows.Scan(&e.AgentID, &e.SkillName, &e.Active, &e.AcquiredAt); err != nil {
			return nil, fmt.Errorf("pgstore: scan skill entry: %w", err)
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
