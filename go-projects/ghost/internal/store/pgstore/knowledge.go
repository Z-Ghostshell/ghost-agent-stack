package pgstore

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

type KnowledgePGStore struct {
	pool *pgxpool.Pool
}

const knowledgeCols = `id, COALESCE(owner_id, ''), COALESCE(team_id, ''), COALESCE(world_id, ''), created_by, title, content, created_at, updated_at`
const knowledgeColsAliased = `k.id, COALESCE(k.owner_id, ''), COALESCE(k.team_id, ''), COALESCE(k.world_id, ''), k.created_by, k.title, k.content, k.created_at, k.updated_at`

func scanKnowledge(row pgx.Row) (*store.Knowledge, error) {
	var k store.Knowledge
	err := row.Scan(&k.ID, &k.OwnerID, &k.TeamID, &k.WorldID, &k.CreatedBy, &k.Title, &k.Content, &k.CreatedAt, &k.UpdatedAt)
	return &k, err
}

func scanKnowledgeRows(rows pgx.Rows) ([]*store.Knowledge, error) {
	var result []*store.Knowledge
	for rows.Next() {
		var k store.Knowledge
		if err := rows.Scan(&k.ID, &k.OwnerID, &k.TeamID, &k.WorldID, &k.CreatedBy, &k.Title, &k.Content, &k.CreatedAt, &k.UpdatedAt); err != nil {
			return nil, fmt.Errorf("pgstore: scan knowledge row: %w", err)
		}
		result = append(result, &k)
	}
	return result, rows.Err()
}

func (s *KnowledgePGStore) Create(ctx context.Context, k *store.Knowledge) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO knowledge (id, owner_id, team_id, world_id, created_by, title, content)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, k.ID, k.OwnerID, k.TeamID, k.WorldID, k.CreatedBy, k.Title, k.Content)
	if err != nil {
		return fmt.Errorf("pgstore: create knowledge %q: %w", k.ID, err)
	}
	return nil
}

func (s *KnowledgePGStore) Get(ctx context.Context, id string) (*store.Knowledge, error) {
	k, err := scanKnowledge(s.pool.QueryRow(ctx, `SELECT `+knowledgeCols+` FROM knowledge WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("pgstore: knowledge %q not found", id)
	}
	if err != nil {
		return nil, fmt.Errorf("pgstore: get knowledge %q: %w", id, err)
	}
	return k, nil
}

func (s *KnowledgePGStore) Update(ctx context.Context, k *store.Knowledge) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE knowledge SET title = $2, content = $3, updated_at = now()
		WHERE id = $1
	`, k.ID, k.Title, k.Content)
	if err != nil {
		return fmt.Errorf("pgstore: update knowledge %q: %w", k.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: knowledge %q not found", k.ID)
	}
	return nil
}

func (s *KnowledgePGStore) Delete(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM knowledge WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("pgstore: delete knowledge %q: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: knowledge %q not found", id)
	}
	return nil
}

func (s *KnowledgePGStore) List(ctx context.Context, worldID string) ([]*store.Knowledge, error) {
	query := `SELECT ` + knowledgeCols + ` FROM knowledge`
	var args []any
	if worldID != "" {
		query += ` WHERE world_id = $1`
		args = append(args, worldID)
	}
	query += ` ORDER BY created_at`

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("pgstore: list knowledge: %w", err)
	}
	defer rows.Close()
	return scanKnowledgeRows(rows)
}

func (s *KnowledgePGStore) ListByTeam(ctx context.Context, teamID string) ([]*store.Knowledge, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+knowledgeCols+` FROM knowledge WHERE team_id = $1 ORDER BY created_at`, teamID)
	if err != nil {
		return nil, fmt.Errorf("pgstore: list knowledge by team %q: %w", teamID, err)
	}
	defer rows.Close()
	return scanKnowledgeRows(rows)
}

func (s *KnowledgePGStore) DeleteByTeam(ctx context.Context, teamID string) (int, error) {
	if teamID == "" {
		return 0, errors.New("pgstore: team_id must be non-empty for bulk delete")
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM knowledge WHERE team_id = $1`, teamID)
	if err != nil {
		return 0, fmt.Errorf("pgstore: delete knowledge by team %q: %w", teamID, err)
	}
	return int(tag.RowsAffected()), nil
}

func (s *KnowledgePGStore) DeleteAll(ctx context.Context) (int, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM knowledge`)
	if err != nil {
		return 0, fmt.Errorf("pgstore: delete all knowledge: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// --- Access control ---

func (s *KnowledgePGStore) GrantAccess(ctx context.Context, knowledgeID, agentID, teamID, permission string) error {
	if (agentID != "") == (teamID != "") {
		return errors.New("pgstore: exactly one of agentID or teamID must be non-empty")
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO knowledge_access (knowledge_id, agent_id, team_id, permission)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (knowledge_id, permission, agent_id, team_id) DO NOTHING
	`, knowledgeID, agentID, teamID, permission)
	if err != nil {
		return fmt.Errorf("pgstore: grant %s on %q: %w", permission, knowledgeID, err)
	}
	return nil
}

func (s *KnowledgePGStore) RevokeAccess(ctx context.Context, knowledgeID, agentID, teamID, permission string) error {
	if (agentID != "") == (teamID != "") {
		return errors.New("pgstore: exactly one of agentID or teamID must be non-empty")
	}
	_, err := s.pool.Exec(ctx, `
		DELETE FROM knowledge_access
		WHERE knowledge_id = $1 AND permission = $2 AND (agent_id = $3 OR team_id = $4)
	`, knowledgeID, permission, agentID, teamID)
	if err != nil {
		return fmt.Errorf("pgstore: revoke %s on %q: %w", permission, knowledgeID, err)
	}
	return nil
}

func (s *KnowledgePGStore) SetAccessList(ctx context.Context, knowledgeID string, entries []store.KnowledgeAccess) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pgstore: begin tx for set access: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM knowledge_access WHERE knowledge_id = $1`, knowledgeID); err != nil {
		return fmt.Errorf("pgstore: clear access for %q: %w", knowledgeID, err)
	}

	for _, e := range entries {
		if (e.AgentID != "") == (e.TeamID != "") {
			return fmt.Errorf("pgstore: each access entry must have exactly one of agent_id or team_id set")
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO knowledge_access (knowledge_id, agent_id, team_id, permission)
			VALUES ($1, $2, $3, $4)
		`, knowledgeID, e.AgentID, e.TeamID, e.Permission); err != nil {
			return fmt.Errorf("pgstore: insert access %s on %q: %w", e.Permission, knowledgeID, err)
		}
	}

	return tx.Commit(ctx)
}

func (s *KnowledgePGStore) ListAccess(ctx context.Context, knowledgeID string) ([]store.KnowledgeAccess, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT knowledge_id, agent_id, COALESCE(team_id, ''), permission, granted_at
		FROM knowledge_access
		WHERE knowledge_id = $1
		ORDER BY agent_id, team_id, permission
	`, knowledgeID)
	if err != nil {
		return nil, fmt.Errorf("pgstore: list access for %q: %w", knowledgeID, err)
	}
	defer rows.Close()

	var result []store.KnowledgeAccess
	for rows.Next() {
		var a store.KnowledgeAccess
		if err := rows.Scan(&a.KnowledgeID, &a.AgentID, &a.TeamID, &a.Permission, &a.GrantedAt); err != nil {
			return nil, fmt.Errorf("pgstore: scan access row: %w", err)
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

// --- Agent-scoped queries with implicit owner/team access ---

// ForAgent returns all knowledge entries the agent can access via ownership,
// team membership (implicit read), or explicit knowledge_access grants.
func (s *KnowledgePGStore) ForAgent(ctx context.Context, agentID string) ([]*store.Knowledge, error) {
	var teamID string
	_ = s.pool.QueryRow(ctx, `SELECT COALESCE(team_id, '') FROM agents WHERE id = $1`, agentID).Scan(&teamID)

	// Team matches require a non-empty team id on both sides — same rule as
	// HasPermission (empty team_id must not make every un-teamed agent see all
	// un-teamed knowledge).
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT `+knowledgeColsAliased+`
		FROM knowledge k
		LEFT JOIN knowledge_access ka ON ka.knowledge_id = k.id
		WHERE k.owner_id = $1
		   OR ($2 <> '' AND k.team_id = $2)
		   OR ka.agent_id = $1
		   OR ($2 <> '' AND ka.team_id = $2)
		ORDER BY k.created_at
	`, agentID, teamID)
	if err != nil {
		return nil, fmt.Errorf("pgstore: knowledge for agent %q: %w", agentID, err)
	}
	defer rows.Close()
	return scanKnowledgeRows(rows)
}

// HasPermission checks whether the agent has the requested permission on a knowledge entry.
// Access is granted by (in order): ownership (implicit write+read), team membership
// (implicit read), or explicit knowledge_access rows.
func (s *KnowledgePGStore) HasPermission(ctx context.Context, knowledgeID, agentID, permission string) (bool, error) {
	var ownerID, knowledgeTeamID string
	err := s.pool.QueryRow(ctx,
		`SELECT COALESCE(owner_id, ''), COALESCE(team_id, '') FROM knowledge WHERE id = $1`,
		knowledgeID).Scan(&ownerID, &knowledgeTeamID)
	if err != nil {
		return false, fmt.Errorf("pgstore: check permission on %q for %q: %w", knowledgeID, agentID, err)
	}

	if ownerID != "" && ownerID == agentID {
		return true, nil
	}

	if permission == "read" && knowledgeTeamID != "" {
		var agentTeamID string
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(team_id, '') FROM agents WHERE id = $1`, agentID).Scan(&agentTeamID)
		if agentTeamID != "" && agentTeamID == knowledgeTeamID {
			return true, nil
		}
	}

	// Fall through to explicit ACL check.
	var exists bool
	query := `SELECT EXISTS(SELECT 1 FROM knowledge_access WHERE knowledge_id = $1 AND (agent_id = $2 OR team_id = $3)`

	var agentTeamID string
	_ = s.pool.QueryRow(ctx, `SELECT COALESCE(team_id, '') FROM agents WHERE id = $1`, agentID).Scan(&agentTeamID)
	args := []any{knowledgeID, agentID, agentTeamID}

	if permission == "read" {
		query += ` AND permission IN ('read', 'write'))`
	} else {
		query += ` AND permission = $4)`
		args = append(args, permission)
	}

	if err := s.pool.QueryRow(ctx, query, args...).Scan(&exists); err != nil {
		return false, fmt.Errorf("pgstore: check permission on %q for %q: %w", knowledgeID, agentID, err)
	}
	return exists, nil
}

// --- Ownership lifecycle ---

func (s *KnowledgePGStore) TransferOwner(ctx context.Context, knowledgeID, newOwnerID string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE knowledge SET owner_id = $2, updated_at = now() WHERE id = $1`,
		knowledgeID, newOwnerID)
	if err != nil {
		return fmt.Errorf("pgstore: transfer knowledge %q: %w", knowledgeID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pgstore: knowledge %q not found", knowledgeID)
	}
	return nil
}

func (s *KnowledgePGStore) OrphanByOwner(ctx context.Context, agentID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE knowledge SET owner_id = '' WHERE owner_id = $1`, agentID)
	if err != nil {
		return fmt.Errorf("pgstore: orphan knowledge for agent %q: %w", agentID, err)
	}
	return nil
}

func (s *KnowledgePGStore) RevokeAllAgentAccess(ctx context.Context, agentID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM knowledge_access WHERE agent_id = $1`, agentID)
	if err != nil {
		return fmt.Errorf("pgstore: revoke all access for agent %q: %w", agentID, err)
	}
	return nil
}

// GarbageCollect deletes knowledge entries that have no owner, a non-empty team_id,
// and no remaining access grants. Global knowledge (team_id=”) is never collected.
func (s *KnowledgePGStore) GarbageCollect(ctx context.Context) (int, error) {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM knowledge
		WHERE owner_id = ''
		  AND team_id != ''
		  AND NOT EXISTS (SELECT 1 FROM knowledge_access WHERE knowledge_id = knowledge.id)
	`)
	if err != nil {
		return 0, fmt.Errorf("pgstore: knowledge gc: %w", err)
	}
	return int(tag.RowsAffected()), nil
}
