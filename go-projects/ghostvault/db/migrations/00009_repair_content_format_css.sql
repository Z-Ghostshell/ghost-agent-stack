-- +goose Up
-- +goose StatementBegin
--
-- Repair DBs where goose version 8 is recorded but the check constraint still
-- omits 'css' (e.g. 00006_content_format_css.sql shared version 6 with
-- 00006_collection_forget_policy.sql before it was renumbered to 00008).

ALTER TABLE document_versions DROP CONSTRAINT IF EXISTS document_versions_content_format_check;

ALTER TABLE document_versions
    ADD CONSTRAINT document_versions_content_format_check
    CHECK (content_format IN ('plain', 'markdown', 'html', 'code', 'data', 'css', 'pdf', 'epub'));

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE document_versions DROP CONSTRAINT IF EXISTS document_versions_content_format_check;

ALTER TABLE document_versions
    ADD CONSTRAINT document_versions_content_format_check
    CHECK (content_format IN ('plain', 'markdown', 'html', 'code', 'data', 'pdf', 'epub'));

-- +goose StatementEnd
