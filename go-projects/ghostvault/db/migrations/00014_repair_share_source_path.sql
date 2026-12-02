-- +goose Up
-- +goose StatementBegin
--
-- Repair DBs where goose version 13 is recorded but shares.source_path
-- is missing (e.g. code deployed before migration ran, or partial rollout).

ALTER TABLE shares ADD COLUMN IF NOT EXISTS source_path TEXT;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE shares DROP COLUMN IF EXISTS source_path;

-- +goose StatementEnd
