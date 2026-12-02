-- +goose Up
-- +goose StatementBegin

CREATE TABLE shares (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id            UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    collection_id        UUID NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    created_by_user_id   UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    share_token          TEXT NOT NULL UNIQUE,
    access_code_hash     TEXT NOT NULL,
    share_type           TEXT NOT NULL CHECK (share_type IN ('single_file', 'html_package')),
    display_name         TEXT NOT NULL,
    entry_path           TEXT NOT NULL,
    expires_at           TIMESTAMPTZ,
    revoked_at           TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX shares_tenant_idx ON shares(tenant_id);
CREATE INDEX shares_token_idx ON shares(share_token);

CREATE TABLE share_files (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    share_id            UUID NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
    path                TEXT NOT NULL,
    source_version_id   UUID NOT NULL REFERENCES document_versions(id) ON DELETE RESTRICT,
    blob_path           TEXT NOT NULL,
    mime_type           TEXT NOT NULL,
    size_bytes          BIGINT NOT NULL,
    UNIQUE (share_id, path)
);

CREATE INDEX share_files_share_idx ON share_files(share_id);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS share_files;
DROP TABLE IF EXISTS shares;

-- +goose StatementEnd
