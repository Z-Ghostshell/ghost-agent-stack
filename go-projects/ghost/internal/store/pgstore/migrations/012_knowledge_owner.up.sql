-- Add owner_id and team_id to knowledge for ownership and team scoping.
ALTER TABLE knowledge ADD COLUMN owner_id TEXT NOT NULL DEFAULT '';
ALTER TABLE knowledge ADD COLUMN team_id TEXT NOT NULL DEFAULT '';

-- Backfill owner_id from created_by (skip system-created entries).
UPDATE knowledge SET owner_id = created_by
WHERE created_by != '' AND created_by != 'bizs-system';

-- Backfill team_id from knowledge_access team grants.
UPDATE knowledge k SET team_id = (
    SELECT ka.team_id FROM knowledge_access ka
    WHERE ka.knowledge_id = k.id AND ka.team_id != ''
    LIMIT 1
) WHERE EXISTS (
    SELECT 1 FROM knowledge_access ka
    WHERE ka.knowledge_id = k.id AND ka.team_id != ''
);

CREATE INDEX IF NOT EXISTS idx_knowledge_team ON knowledge (team_id) WHERE team_id != '';
CREATE INDEX IF NOT EXISTS idx_knowledge_owner ON knowledge (owner_id) WHERE owner_id != '';

-- Remove owner write grants now covered by implicit owner_id permission.
DELETE FROM knowledge_access ka
USING knowledge k
WHERE ka.knowledge_id = k.id
  AND ka.agent_id = k.owner_id
  AND ka.agent_id != ''
  AND ka.permission = 'write';

-- Remove team read grants now covered by implicit team_id read.
DELETE FROM knowledge_access ka
USING knowledge k
WHERE ka.knowledge_id = k.id
  AND ka.team_id = k.team_id
  AND ka.team_id != ''
  AND ka.permission = 'read';
