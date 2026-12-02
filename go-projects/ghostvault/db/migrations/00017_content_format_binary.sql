-- +goose Up
-- +goose StatementBegin

ALTER TABLE document_versions DROP CONSTRAINT IF EXISTS document_versions_content_format_check;

ALTER TABLE document_versions
    ADD CONSTRAINT document_versions_content_format_check
    CHECK (content_format IN ('plain', 'markdown', 'html', 'code', 'data', 'css', 'pdf', 'epub', 'binary'));

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE document_versions DROP CONSTRAINT IF EXISTS document_versions_content_format_check;

ALTER TABLE document_versions
    ADD CONSTRAINT document_versions_content_format_check
    CHECK (content_format IN ('plain', 'markdown', 'html', 'code', 'data', 'css', 'pdf', 'epub'));

-- +goose StatementEnd
