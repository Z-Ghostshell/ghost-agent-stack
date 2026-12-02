CREATE TABLE IF NOT EXISTS schedules (
    id         TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
    agent_id   TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL CHECK (kind IN ('once', 'cron')),
    label      TEXT NOT NULL,
    message    TEXT NOT NULL DEFAULT '',
    fire_at    TIMESTAMPTZ NOT NULL,
    cron_expr  TEXT,
    status     TEXT NOT NULL DEFAULT 'armed'
               CHECK (status IN ('armed', 'fired', 'cancelled')),
    metadata   JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    fired_at   TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_schedules_armed ON schedules (status, fire_at)
    WHERE status = 'armed';
CREATE INDEX IF NOT EXISTS idx_schedules_agent ON schedules (agent_id, status);
