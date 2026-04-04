CREATE TABLE IF NOT EXISTS knowledge (
    id          TEXT PRIMARY KEY,
    world_id    TEXT NOT NULL,
    title       TEXT NOT NULL,
    content     TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_knowledge_world ON knowledge (world_id);

CREATE TABLE IF NOT EXISTS knowledge_access (
    knowledge_id TEXT NOT NULL REFERENCES knowledge(id) ON DELETE CASCADE,
    agent_id     TEXT NOT NULL,
    permission   TEXT NOT NULL CHECK (permission IN ('read', 'write')),
    granted_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (knowledge_id, agent_id, permission)
);

CREATE INDEX IF NOT EXISTS idx_knowledge_access_agent ON knowledge_access (agent_id);
