-- memories.source: dual-feed tagging for the dialog feature.
--   'turn'           — appended by the per-turn save in saveMemory (default, every successful activation).
--   'dialog_archive' — appended by syscall.dialog.consolidate_mark when the agent
--                      explicitly archives a dialog into long-term memory.
-- See go-projects/ghost/docs/dialog.md and dialog-schema.md.
ALTER TABLE memories
    ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'turn'
        CHECK (source IN ('turn', 'dialog_archive'));

CREATE INDEX IF NOT EXISTS idx_memories_agent_source
    ON memories (agent_id, source, created_at DESC);
