-- +goose Up
-- +goose StatementBegin

ALTER TABLE shares ADD COLUMN source_path TEXT;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE shares DROP COLUMN IF EXISTS source_path;

-- +goose StatementEnd
