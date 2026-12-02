CREATE TABLE IF NOT EXISTS memories (
    id              BIGSERIAL PRIMARY KEY,
    agent_id        TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    content         TEXT NOT NULL,
    turn_number     INT NOT NULL,
    token_estimate  INT NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_memories_agent_time ON memories (agent_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_memories_agent_turn ON memories (agent_id, turn_number DESC);
