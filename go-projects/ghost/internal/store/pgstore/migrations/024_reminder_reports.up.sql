-- Reports produced when a reminder schedule fires.
--
-- A reminder is a `schedules` row carrying metadata.reminder (see
-- docs/reminders.md); this table holds what the agent wrote when it fired.
-- It exists because canvas envelopes are transient: Agent.broadcast drops the
-- payload when no client is subscribed, so a reminder that fires at 3am while
-- the desktop app is closed would otherwise be lost. The row is the record;
-- the envelope is only a live fast-path.
CREATE TABLE IF NOT EXISTS reminder_reports (
    id          TEXT PRIMARY KEY DEFAULT gen_random_uuid()::text,
    schedule_id TEXT REFERENCES schedules(id) ON DELETE SET NULL,
    agent_id    TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    label       TEXT NOT NULL,
    markdown    TEXT NOT NULL,
    -- Wall-clock the schedule was due, which is not fired_at when the machine
    -- was asleep. The UI renders "was due Tue 9:00 AM" from the gap.
    due_at      TIMESTAMPTZ NOT NULL,
    late        BOOLEAN NOT NULL DEFAULT FALSE,
    -- IANA zone the reminder was set in, so a report written while travelling
    -- still renders in the zone the user meant.
    tz          TEXT NOT NULL DEFAULT '',
    read_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The catch-up query on app boot: unread reports for one agent, oldest first.
CREATE INDEX IF NOT EXISTS idx_reminder_reports_unread
    ON reminder_reports (agent_id, created_at)
    WHERE read_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_reminder_reports_agent
    ON reminder_reports (agent_id, created_at DESC);
