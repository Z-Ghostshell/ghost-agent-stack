ALTER TABLE tasks ADD COLUMN intake_data JSONB NOT NULL DEFAULT '{}';

ALTER TABLE tasks DROP CONSTRAINT tasks_status_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_status_check
    CHECK (status IN ('intake', 'todo', 'wip', 'cancelled', 'finished'));
