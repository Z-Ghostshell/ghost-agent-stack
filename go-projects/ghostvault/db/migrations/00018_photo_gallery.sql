-- +goose Up
-- +goose StatementBegin

ALTER TABLE shares
    DROP CONSTRAINT IF EXISTS shares_share_type_check,
    ADD CONSTRAINT shares_share_type_check
    CHECK (share_type IN ('single_file', 'html_package', 'photo_gallery'));

ALTER TABLE share_files
    ADD COLUMN ordinal INTEGER NOT NULL DEFAULT 0;

ALTER TABLE share_files
    ADD CONSTRAINT share_files_ordinal_check CHECK (ordinal >= 0);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

-- Removing a gallery share also removes its snapshotted files via ON DELETE CASCADE,
-- allowing the restored share type constraint to be applied safely.
DELETE FROM shares WHERE share_type = 'photo_gallery';

ALTER TABLE share_files DROP CONSTRAINT IF EXISTS share_files_ordinal_check;
ALTER TABLE share_files DROP COLUMN IF EXISTS ordinal;

ALTER TABLE shares
    DROP CONSTRAINT IF EXISTS shares_share_type_check,
    ADD CONSTRAINT shares_share_type_check
    CHECK (share_type IN ('single_file', 'html_package'));

-- +goose StatementEnd
