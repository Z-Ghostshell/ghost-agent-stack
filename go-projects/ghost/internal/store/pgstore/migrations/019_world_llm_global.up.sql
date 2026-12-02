CREATE TABLE IF NOT EXISTS world_llm_global (
    world_id TEXT PRIMARY KEY,
    patch JSONB NOT NULL DEFAULT '{}',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
