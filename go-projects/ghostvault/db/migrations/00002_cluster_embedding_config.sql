-- +goose Up
-- +goose StatementBegin

CREATE TABLE cluster_config (
    id                  SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    embedding_base_url  TEXT NOT NULL DEFAULT '',
    embedding_api_key   TEXT NOT NULL DEFAULT '',
    embedding_model     TEXT NOT NULL DEFAULT 'text-embedding-3-small',
    embedding_dim       INTEGER NOT NULL DEFAULT 1536,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO cluster_config (id) VALUES (1);

ALTER TABLE collections
    ADD COLUMN embedding_model TEXT;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE collections DROP COLUMN IF EXISTS embedding_model;
DROP TABLE IF EXISTS cluster_config;

-- +goose StatementEnd
