DROP INDEX IF EXISTS idx_memories_agent_source;
ALTER TABLE memories DROP COLUMN IF EXISTS source;
