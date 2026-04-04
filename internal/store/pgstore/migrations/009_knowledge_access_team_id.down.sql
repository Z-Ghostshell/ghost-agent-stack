DROP INDEX IF EXISTS idx_knowledge_access_team;

ALTER TABLE knowledge_access DROP CONSTRAINT IF EXISTS knowledge_access_pkey;
-- Remove team-only rows so old PK (knowledge_id, agent_id, permission) is unique.
DELETE FROM knowledge_access WHERE agent_id = '';
ALTER TABLE knowledge_access ADD PRIMARY KEY (knowledge_id, agent_id, permission);

ALTER TABLE knowledge_access DROP CONSTRAINT IF EXISTS knowledge_access_agent_or_team;
ALTER TABLE knowledge_access DROP COLUMN IF EXISTS team_id;
ALTER TABLE knowledge_access ALTER COLUMN agent_id DROP DEFAULT;

ALTER TABLE knowledge_access ADD CONSTRAINT knowledge_access_agent_id_fkey
    FOREIGN KEY (agent_id) REFERENCES agents(id) ON DELETE CASCADE;
