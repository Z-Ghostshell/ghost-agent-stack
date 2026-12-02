-- +goose Up
-- +goose StatementBegin

ALTER TABLE tenants ADD COLUMN incarnation_id UUID NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE documents
    ADD COLUMN incarnation_id UUID NOT NULL DEFAULT gen_random_uuid(),
    ADD COLUMN revision_seq BIGINT NOT NULL DEFAULT 1 CHECK (revision_seq > 0);

-- Document/version UUIDs can be reused by ciphertext deduplication and restore.
-- These tokens track authoritative lifecycle changes, including direct writers.
CREATE FUNCTION document_lifecycle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.incarnation_id := OLD.incarnation_id;
    NEW.revision_seq := GREATEST(OLD.revision_seq, NEW.revision_seq);
    IF (OLD.deleted_at IS NOT NULL AND NEW.deleted_at IS NULL)
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.collection_id IS DISTINCT FROM NEW.collection_id THEN
        NEW.incarnation_id := gen_random_uuid();
    END IF;
    IF ROW(OLD.current_version_id, OLD.deleted_at, OLD.path, OLD.expires_at,
           OLD.tenant_id, OLD.collection_id)
       IS DISTINCT FROM
       ROW(NEW.current_version_id, NEW.deleted_at, NEW.path, NEW.expires_at,
           NEW.tenant_id, NEW.collection_id) THEN
        NEW.revision_seq := GREATEST(OLD.revision_seq + 1, NEW.revision_seq);
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER document_lifecycle_before_update
    BEFORE UPDATE ON documents FOR EACH ROW EXECUTE FUNCTION document_lifecycle();

CREATE FUNCTION current_version_lifecycle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF ROW(OLD.document_id, OLD.tenant_id, OLD.content_sha256, OLD.size_bytes,
           OLD.mime_type, OLD.content_format, OLD.blob_path, OLD.metadata,
           OLD.is_encrypted, OLD.deleted_at)
       IS DISTINCT FROM
       ROW(NEW.document_id, NEW.tenant_id, NEW.content_sha256, NEW.size_bytes,
           NEW.mime_type, NEW.content_format, NEW.blob_path, NEW.metadata,
           NEW.is_encrypted, NEW.deleted_at) THEN
        UPDATE documents SET revision_seq = revision_seq + 1
            WHERE current_version_id = OLD.id OR current_version_id = NEW.id;
    END IF;
    -- Indexing-only status/error/indexed_at changes are not content revisions.
    RETURN NEW;
END;
$$;
CREATE TRIGGER current_version_lifecycle_after_update
    AFTER UPDATE ON document_versions FOR EACH ROW EXECUTE FUNCTION current_version_lifecycle();

CREATE FUNCTION tenant_lifecycle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.incarnation_id := OLD.incarnation_id;
    IF OLD.deleted_at IS NOT NULL AND NEW.deleted_at IS NULL THEN
        NEW.incarnation_id := gen_random_uuid();
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER tenant_lifecycle_before_update
    BEFORE UPDATE ON tenants FOR EACH ROW EXECUTE FUNCTION tenant_lifecycle();

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TRIGGER tenant_lifecycle_before_update ON tenants;
DROP FUNCTION tenant_lifecycle();
DROP TRIGGER current_version_lifecycle_after_update ON document_versions;
DROP FUNCTION current_version_lifecycle();
DROP TRIGGER document_lifecycle_before_update ON documents;
DROP FUNCTION document_lifecycle();
ALTER TABLE documents DROP COLUMN revision_seq, DROP COLUMN incarnation_id;
ALTER TABLE tenants DROP COLUMN incarnation_id;
-- +goose StatementEnd
