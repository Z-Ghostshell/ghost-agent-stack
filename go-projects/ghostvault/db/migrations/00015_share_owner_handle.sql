-- +goose Up
-- +goose StatementBegin

-- Hard cut: revoke legacy globally-tokenized shares before namespaced URLs.
UPDATE shares SET revoked_at = COALESCE(revoked_at, now()) WHERE revoked_at IS NULL;

ALTER TABLE shares ADD COLUMN IF NOT EXISTS owner_handle TEXT NOT NULL DEFAULT '';

ALTER TABLE shares ALTER COLUMN access_code_hash DROP NOT NULL;

ALTER TABLE shares DROP CONSTRAINT IF EXISTS shares_share_token_key;

DROP INDEX IF EXISTS shares_token_idx;

CREATE UNIQUE INDEX shares_owner_handle_token_uidx
    ON shares (owner_handle, share_token);

CREATE INDEX shares_token_idx ON shares (share_token);
CREATE INDEX shares_owner_handle_idx ON shares (owner_handle);

ALTER TABLE shares ALTER COLUMN owner_handle DROP DEFAULT;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

DROP INDEX IF EXISTS shares_owner_handle_idx;
DROP INDEX IF EXISTS shares_owner_handle_token_uidx;

ALTER TABLE shares ALTER COLUMN access_code_hash SET NOT NULL;

ALTER TABLE shares DROP COLUMN IF EXISTS owner_handle;

CREATE UNIQUE INDEX shares_share_token_key ON shares (share_token);
CREATE INDEX shares_token_idx ON shares (share_token);

-- +goose StatementEnd
