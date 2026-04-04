CREATE TABLE IF NOT EXISTS agents (
    id               TEXT PRIMARY KEY,
    archetype        TEXT NOT NULL,
    name             TEXT NOT NULL,
    owner_id         TEXT NOT NULL DEFAULT '',
    world_id         TEXT NOT NULL DEFAULT '',
    kind             TEXT NOT NULL DEFAULT 'persistent',
    status           TEXT NOT NULL DEFAULT 'stopped',
    config_overrides JSONB NOT NULL DEFAULT '{}',
    metadata         JSONB NOT NULL DEFAULT '{}',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_active_at   TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_agents_world ON agents (world_id);
CREATE INDEX IF NOT EXISTS idx_agents_archetype ON agents (archetype);
CREATE INDEX IF NOT EXISTS idx_agents_owner ON agents (owner_id) WHERE owner_id != '';
