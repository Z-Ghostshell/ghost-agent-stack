-- +goose Up
-- +goose StatementBegin

ALTER TABLE collections
    ADD COLUMN IF NOT EXISTS forget_policy JSONB;

ALTER TABLE documents
    ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_documents_expires_at
    ON documents (expires_at)
    WHERE expires_at IS NOT NULL;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS idx_documents_expires_at;

ALTER TABLE documents
    DROP COLUMN IF EXISTS expires_at;

ALTER TABLE collections
    DROP COLUMN IF EXISTS forget_policy;

-- +goose StatementEnd
