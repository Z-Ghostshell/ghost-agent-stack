CREATE TABLE IF NOT EXISTS devtools_secrets (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    scope      TEXT NOT NULL CHECK (scope IN ('global', 'team', 'agent')),
    team_id    TEXT,
    agent_id   TEXT,
    secret_key TEXT NOT NULL,
    value_enc  BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT devtools_secrets_scope_target_chk CHECK (
        (scope = 'global' AND team_id IS NULL AND agent_id IS NULL) OR
        (scope = 'team' AND team_id IS NOT NULL AND LENGTH(TRIM(team_id)) > 0 AND agent_id IS NULL) OR
        (scope = 'agent' AND agent_id IS NOT NULL AND LENGTH(TRIM(agent_id)) > 0 AND team_id IS NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_devtools_secrets_global_key
    ON devtools_secrets (secret_key) WHERE scope = 'global';
CREATE UNIQUE INDEX IF NOT EXISTS idx_devtools_secrets_team_key
    ON devtools_secrets (team_id, secret_key) WHERE scope = 'team';
CREATE UNIQUE INDEX IF NOT EXISTS idx_devtools_secrets_agent_key
    ON devtools_secrets (agent_id, secret_key) WHERE scope = 'agent';
CREATE INDEX IF NOT EXISTS idx_devtools_secrets_team_lookup
    ON devtools_secrets (team_id) WHERE scope = 'team';
CREATE INDEX IF NOT EXISTS idx_devtools_secrets_agent_lookup
    ON devtools_secrets (agent_id) WHERE scope = 'agent';
