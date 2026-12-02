-- +goose Up
-- +goose StatementBegin

ALTER TABLE collections
    ADD COLUMN IF NOT EXISTS embedding_dim INTEGER,
    ADD COLUMN IF NOT EXISTS chunk_size INTEGER,
    ADD COLUMN IF NOT EXISTS chunk_overlap INTEGER,
    ADD COLUMN IF NOT EXISTS markdown_aware BOOLEAN,
    ADD COLUMN IF NOT EXISTS max_chunk_bytes INTEGER;

UPDATE collections c SET
    embedding_model = COALESCE(NULLIF(TRIM(c.embedding_model), ''), cc.embedding_model, 'text-embedding-3-small'),
    embedding_dim = COALESCE(cc.embedding_dim, 1536),
    chunk_size = 1200,
    chunk_overlap = 200,
    markdown_aware = true,
    max_chunk_bytes = 32768
FROM cluster_config cc
WHERE cc.id = 1;

UPDATE collections SET
    embedding_model = COALESCE(NULLIF(TRIM(embedding_model), ''), 'text-embedding-3-small'),
    embedding_dim = COALESCE(embedding_dim, 1536),
    chunk_size = COALESCE(chunk_size, 1200),
    chunk_overlap = COALESCE(chunk_overlap, 200),
    markdown_aware = COALESCE(markdown_aware, true),
    max_chunk_bytes = COALESCE(max_chunk_bytes, 32768)
WHERE embedding_dim IS NULL;

ALTER TABLE collections
    ALTER COLUMN embedding_model SET NOT NULL,
    ALTER COLUMN embedding_dim SET NOT NULL,
    ALTER COLUMN chunk_size SET NOT NULL,
    ALTER COLUMN chunk_overlap SET NOT NULL,
    ALTER COLUMN markdown_aware SET NOT NULL,
    ALTER COLUMN max_chunk_bytes SET NOT NULL;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE collections
    DROP COLUMN IF EXISTS embedding_dim,
    DROP COLUMN IF EXISTS chunk_size,
    DROP COLUMN IF EXISTS chunk_overlap,
    DROP COLUMN IF EXISTS markdown_aware,
    DROP COLUMN IF EXISTS max_chunk_bytes;

ALTER TABLE collections
    ALTER COLUMN embedding_model DROP NOT NULL;

-- +goose StatementEnd
