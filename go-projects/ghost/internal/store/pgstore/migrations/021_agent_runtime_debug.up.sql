-- Per-agent runtime / deep debug settings (separate from config.md and config_overrides).
CREATE TABLE IF NOT EXISTS agent_runtime_debug (
    agent_id            TEXT PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE,
    deep_debug_enabled  BOOLEAN        NOT NULL DEFAULT false,
    tables_allowlist    JSONB          NOT NULL DEFAULT '[]'::jsonb,
    max_bundle_bytes    INTEGER        NOT NULL DEFAULT 0,
    redact_secrets      BOOLEAN        NOT NULL DEFAULT true,
    created_at          TIMESTAMPTZ    NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ    NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_agent_runtime_debug_enabled ON agent_runtime_debug (deep_debug_enabled) WHERE deep_debug_enabled = true;
