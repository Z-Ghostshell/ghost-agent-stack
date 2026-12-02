-- +goose Up
-- +goose StatementBegin

ALTER TABLE document_versions
    ADD COLUMN content_format TEXT;

UPDATE document_versions SET content_format = CASE
    WHEN mime_type IN ('text/markdown', 'text/x-markdown') THEN 'markdown'
    WHEN mime_type IN ('text/html', 'application/xhtml+xml') THEN 'html'
    WHEN mime_type IN (
        'application/json', 'application/x-yaml', 'application/yaml',
        'application/x-toml', 'application/toml'
    ) THEN 'data'
    WHEN mime_type IN (
        'application/javascript', 'application/typescript',
        'application/x-go', 'application/x-python', 'application/x-rust',
        'application/x-shellscript'
    ) OR mime_type LIKE 'text/x-%' THEN 'code'
    ELSE 'plain'
END
WHERE content_format IS NULL;

ALTER TABLE document_versions
    ALTER COLUMN content_format SET NOT NULL;

ALTER TABLE document_versions
    ADD CONSTRAINT document_versions_content_format_check
    CHECK (content_format IN ('plain', 'markdown', 'html', 'code', 'data'));

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE document_versions DROP CONSTRAINT IF EXISTS document_versions_content_format_check;
ALTER TABLE document_versions DROP COLUMN IF EXISTS content_format;

-- +goose StatementEnd
