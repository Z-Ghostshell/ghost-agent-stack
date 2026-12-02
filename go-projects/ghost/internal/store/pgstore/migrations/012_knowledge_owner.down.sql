DROP INDEX IF EXISTS idx_knowledge_owner;
DROP INDEX IF EXISTS idx_knowledge_team;
ALTER TABLE knowledge DROP COLUMN IF EXISTS team_id;
ALTER TABLE knowledge DROP COLUMN IF EXISTS owner_id;
