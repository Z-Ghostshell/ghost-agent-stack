-- +goose Up
ALTER TABLE document_versions
  ADD COLUMN is_encrypted BOOLEAN NOT NULL DEFAULT false;

CREATE INDEX document_versions_encrypted_idx ON document_versions (tenant_id)
  WHERE is_encrypted;

-- +goose Down
DROP INDEX IF EXISTS document_versions_encrypted_idx;
ALTER TABLE document_versions DROP COLUMN IF EXISTS is_encrypted;
