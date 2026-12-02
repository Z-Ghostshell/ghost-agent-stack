-- Revert knowledge_access FK
ALTER TABLE knowledge_access DROP CONSTRAINT IF EXISTS knowledge_access_agent_id_fkey;

-- Revert tasks FKs to original NO ACTION
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_owner_id_fkey;
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_created_by_fkey;
ALTER TABLE tasks ADD CONSTRAINT tasks_owner_id_fkey
    FOREIGN KEY (owner_id) REFERENCES agents(id);
ALTER TABLE tasks ADD CONSTRAINT tasks_created_by_fkey
    FOREIGN KEY (created_by) REFERENCES agents(id);

-- Restore world_id NOT NULL
ALTER TABLE tasks ALTER COLUMN world_id SET NOT NULL;
ALTER TABLE tasks ALTER COLUMN world_id DROP DEFAULT;
ALTER TABLE knowledge ALTER COLUMN world_id SET NOT NULL;
ALTER TABLE knowledge ALTER COLUMN world_id DROP DEFAULT;
