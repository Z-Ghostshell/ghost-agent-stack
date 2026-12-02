package pgstore

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

type SkillPGStore struct {
	pool *pgxpool.Pool
}

func (s *SkillPGStore) Acquire(ctx context.Context, agentID, skillName string) error {
	return s.AcquireWithOrigin(ctx, agentID, skillName, "agent")
}

func (s *SkillPGStore) AcquireWithOrigin(ctx context.Context, agentID, skillName, origin string) error {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO agent_skills (agent_id, skill_name, active, origin)
		VALUES ($1, $2, true, $3)
		ON CONFLICT (agent_id, skill_name) DO NOTHING
	`, agentID, skillName, origin)
	if err != nil {
		return fmt.Errorf("pgstore: acquire skill %q for %q: %w", skillName, agentID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: skill %q already acquired by %q", skillName, agentID)
	}
	return nil
}

func (s *SkillPGStore) EnsureCore(ctx context.Context, agentID, skillName string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO agent_skills (agent_id, skill_name, active, origin)
		VALUES ($1, $2, true, 'core')
		ON CONFLICT (agent_id, skill_name) DO UPDATE SET
			active = true,
			origin = CASE WHEN agent_skills.origin = 'user' THEN 'user' ELSE 'core' END
	`, agentID, skillName)
	if err != nil {
		return fmt.Errorf("pgstore: ensure core skill %q for %q: %w", skillName, agentID, err)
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

func (s *SkillPGStore) DropIfOrigin(ctx context.Context, agentID, skillName string, origins ...string) error {
	if len(origins) == 0 {
		return fmt.Errorf("pgstore: drop if origin requires at least one origin")
	}
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM agent_skills
		WHERE agent_id = $1 AND skill_name = $2 AND origin = ANY($3)
	`, agentID, skillName, origins)
	if err != nil {
		return fmt.Errorf("pgstore: drop skill %q for %q: %w", skillName, agentID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: skill %q not acquired by %q with allowed origin", skillName, agentID)
	}
	return nil
}

func (s *SkillPGStore) SetUserSkills(ctx context.Context, agentID string, skillNames []string) (added, removed []string, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("pgstore: begin set user skills: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		SELECT skill_name FROM agent_skills
		WHERE agent_id = $1 AND origin = 'user' AND active = true
	`, agentID)
	if err != nil {
		return nil, nil, fmt.Errorf("pgstore: list user skills: %w", err)
	}
	current := make(map[string]struct{})
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("pgstore: scan user skill: %w", err)
		}
		current[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, err
	}
	rows.Close()

	desired := make(map[string]struct{}, len(skillNames))
	for _, name := range skillNames {
		desired[name] = struct{}{}
	}

	for name := range current {
		if _, ok := desired[name]; !ok {
			if _, err := tx.Exec(ctx, `
				DELETE FROM agent_skills
				WHERE agent_id = $1 AND skill_name = $2 AND origin = 'user'
			`, agentID, name); err != nil {
				return nil, nil, fmt.Errorf("pgstore: remove user skill %q: %w", name, err)
			}
			removed = append(removed, name)
		}
	}

	for name := range desired {
		if _, ok := current[name]; ok {
			continue
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO agent_skills (agent_id, skill_name, active, origin)
			VALUES ($1, $2, true, 'user')
			ON CONFLICT (agent_id, skill_name) DO UPDATE SET
				active = true,
				origin = CASE WHEN agent_skills.origin = 'core' THEN 'core' ELSE 'user' END
		`, agentID, name)
		if err != nil {
			return nil, nil, fmt.Errorf("pgstore: add user skill %q: %w", name, err)
		}
		if tag.RowsAffected() > 0 {
			added = append(added, name)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, nil, fmt.Errorf("pgstore: commit user skills: %w", err)
	}
	return added, removed, nil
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
		SELECT agent_id, skill_name, active, COALESCE(origin, 'agent'), acquired_at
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
		if err := rows.Scan(&e.AgentID, &e.SkillName, &e.Active, &e.Origin, &e.AcquiredAt); err != nil {
			return nil, fmt.Errorf("pgstore: scan skill entry: %w", err)
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
