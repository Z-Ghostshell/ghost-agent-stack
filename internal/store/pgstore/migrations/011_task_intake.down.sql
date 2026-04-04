UPDATE tasks SET status = 'todo' WHERE status = 'intake';

ALTER TABLE tasks DROP CONSTRAINT tasks_status_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_status_check
    CHECK (status IN ('todo', 'wip', 'cancelled', 'finished'));

ALTER TABLE tasks DROP COLUMN intake_data;
