-- Add team_id to knowledge_access; each row grants to either agent_id or team_id (not both).
ALTER TABLE knowledge_access ADD COLUMN team_id TEXT NOT NULL DEFAULT '';
ALTER TABLE knowledge_access ALTER COLUMN agent_id SET DEFAULT '';

-- Drop FK so team-only rows (agent_id = '') are allowed.
ALTER TABLE knowledge_access DROP CONSTRAINT IF EXISTS knowledge_access_agent_id_fkey;

ALTER TABLE knowledge_access ADD CONSTRAINT knowledge_access_agent_or_team
    CHECK ((agent_id != '' AND team_id = '') OR (agent_id = '' AND team_id != ''));

ALTER TABLE knowledge_access DROP CONSTRAINT knowledge_access_pkey;
ALTER TABLE knowledge_access ADD PRIMARY KEY (knowledge_id, permission, agent_id, team_id);

CREATE INDEX IF NOT EXISTS idx_knowledge_access_team ON knowledge_access (team_id) WHERE team_id != '';
