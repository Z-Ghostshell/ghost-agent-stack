-- +goose Up
-- +goose StatementBegin
--
-- Repair DBs where goose version 11 is recorded but document_versions.is_encrypted
-- is missing (e.g. pod restarted mid-migration or manual goose version drift).

ALTER TABLE document_versions
  ADD COLUMN IF NOT EXISTS is_encrypted BOOLEAN NOT NULL DEFAULT false;

CREATE INDEX IF NOT EXISTS document_versions_encrypted_idx ON document_versions (tenant_id)
  WHERE is_encrypted;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS document_versions_encrypted_idx;
ALTER TABLE document_versions DROP COLUMN IF EXISTS is_encrypted;

-- +goose StatementEnd
