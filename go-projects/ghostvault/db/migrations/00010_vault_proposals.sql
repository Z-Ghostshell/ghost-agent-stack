-- +goose Up
-- +goose StatementBegin

CREATE TABLE vault_proposals (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    dialog_id       TEXT NOT NULL,
    agent_id        TEXT,
    collection_id   UUID NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    status          TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closed')),
    expires_at      TIMESTAMPTZ NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX vault_proposals_tenant_dialog_idx ON vault_proposals(tenant_id, dialog_id);
CREATE INDEX vault_proposals_expires_idx ON vault_proposals(expires_at) WHERE status = 'open';

CREATE TABLE vault_draft_ops (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    proposal_id       UUID NOT NULL REFERENCES vault_proposals(id) ON DELETE CASCADE,
    tenant_id         UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    collection_id     UUID NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
    dialog_id         TEXT NOT NULL,
    path              TEXT NOT NULL,
    op                TEXT NOT NULL CHECK (op IN ('create', 'update', 'delete')),
    content_sha256    TEXT,
    blob_path         TEXT,
    size_bytes        BIGINT,
    mime_type         TEXT,
    content_format    TEXT,
    base_version_id   UUID REFERENCES document_versions(id) ON DELETE SET NULL,
    status            TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'superseded', 'committed', 'discarded', 'stale', 'expired')),
    superseded_by     UUID REFERENCES vault_draft_ops(id) ON DELETE SET NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX vault_draft_ops_proposal_idx ON vault_draft_ops(proposal_id);
CREATE INDEX vault_draft_ops_dialog_active_idx ON vault_draft_ops(tenant_id, dialog_id, status) WHERE status = 'active';
CREATE INDEX vault_draft_ops_path_active_idx ON vault_draft_ops(tenant_id, collection_id, path, status) WHERE status = 'active';

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP TABLE IF EXISTS vault_draft_ops;
DROP TABLE IF EXISTS vault_proposals;

-- +goose StatementEnd
