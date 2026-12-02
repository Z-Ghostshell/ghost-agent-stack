-- Deprecate world_id: keep column, make optional.
ALTER TABLE knowledge ALTER COLUMN world_id SET DEFAULT '';
ALTER TABLE knowledge ALTER COLUMN world_id DROP NOT NULL;
ALTER TABLE tasks ALTER COLUMN world_id SET DEFAULT '';
ALTER TABLE tasks ALTER COLUMN world_id DROP NOT NULL;

-- Agent delete transaction: fix FK actions so a single
-- DELETE FROM agents WHERE id = $1 handles all cleanup atomically.
--
-- Already correct (no change needed):
--   memories.agent_id     -> ON DELETE CASCADE (migration 002)
--   agent_skills.agent_id -> ON DELETE CASCADE (migration 003)

-- Tasks: replace default NO ACTION with SET NULL.
-- Preserves tasks when an agent is deleted; clears the agent reference.
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_owner_id_fkey;
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_created_by_fkey;
ALTER TABLE tasks ADD CONSTRAINT tasks_owner_id_fkey
    FOREIGN KEY (owner_id) REFERENCES agents(id) ON DELETE SET NULL;
ALTER TABLE tasks ADD CONSTRAINT tasks_created_by_fkey
    FOREIGN KEY (created_by) REFERENCES agents(id) ON DELETE SET NULL;

-- Knowledge access: add FK to agents with CASCADE.
-- Removes the agent's permission grants; knowledge entries stay intact.
-- First, purge orphan rows whose agent_id no longer exists.
DELETE FROM knowledge_access WHERE agent_id NOT IN (SELECT id FROM agents);
ALTER TABLE knowledge_access ADD CONSTRAINT knowledge_access_agent_id_fkey
    FOREIGN KEY (agent_id) REFERENCES agents(id) ON DELETE CASCADE;
