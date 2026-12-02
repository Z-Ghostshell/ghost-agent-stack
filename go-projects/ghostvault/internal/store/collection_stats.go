package store

import (
	"context"

	"github.com/google/uuid"
)

type CollectionStats struct {
	DocumentCount   int64
	VersionCount    int64
	ChunkCount      int64
	EmbeddingCount  int64
	BytesUsed       int64
	PendingJobs     int64
	FailedJobs      int64
	VersionsReady   int64
	VersionsPending int64
	VersionsFailed  int64
}

func (s *Store) CollectionStats(ctx context.Context, tenantID, collectionID uuid.UUID) (*CollectionStats, error) {
	st := &CollectionStats{}
	base := `FROM documents d
		WHERE d.tenant_id = $1 AND d.collection_id = $2 AND d.deleted_at IS NULL`
	args := []any{tenantID, collectionID}

	_ = s.Pool.QueryRow(ctx, `SELECT count(*) `+base, args...).Scan(&st.DocumentCount)

	_ = s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM document_versions v
		INNER JOIN documents d ON d.id = v.document_id
		WHERE d.tenant_id = $1 AND d.collection_id = $2
		  AND d.deleted_at IS NULL AND v.deleted_at IS NULL
	`, tenantID, collectionID).Scan(&st.VersionCount)

	_ = s.Pool.QueryRow(ctx, `
		SELECT COALESCE(sum(v.size_bytes), 0)
		FROM documents d
		INNER JOIN document_versions v ON v.id = d.current_version_id
		WHERE d.tenant_id = $1 AND d.collection_id = $2 AND d.deleted_at IS NULL
	`, tenantID, collectionID).Scan(&st.BytesUsed)

	_ = s.Pool.QueryRow(ctx, `SELECT count(*) FROM chunks WHERE tenant_id = $1 AND collection_id = $2`, tenantID, collectionID).Scan(&st.ChunkCount)

	_ = s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM chunk_embeddings ce
		INNER JOIN chunks c ON c.id = ce.chunk_id
		WHERE c.tenant_id = $1 AND c.collection_id = $2
	`, tenantID, collectionID).Scan(&st.EmbeddingCount)

	_ = s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM index_jobs j
		INNER JOIN document_versions v ON v.id = j.version_id
		INNER JOIN documents d ON d.id = v.document_id
		WHERE d.tenant_id = $1 AND d.collection_id = $2 AND j.status IN ('pending', 'running')
	`, tenantID, collectionID).Scan(&st.PendingJobs)

	_ = s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM index_jobs j
		INNER JOIN document_versions v ON v.id = j.version_id
		INNER JOIN documents d ON d.id = v.document_id
		WHERE d.tenant_id = $1 AND d.collection_id = $2 AND j.status = 'failed'
	`, tenantID, collectionID).Scan(&st.FailedJobs)

	_ = s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM document_versions v
		INNER JOIN documents d ON d.id = v.document_id
		WHERE d.tenant_id = $1 AND d.collection_id = $2
		  AND d.deleted_at IS NULL AND v.deleted_at IS NULL AND v.status = 'ready'
	`, tenantID, collectionID).Scan(&st.VersionsReady)

	_ = s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM document_versions v
		INNER JOIN documents d ON d.id = v.document_id
		WHERE d.tenant_id = $1 AND d.collection_id = $2
		  AND d.deleted_at IS NULL AND v.deleted_at IS NULL AND v.status = 'pending'
	`, tenantID, collectionID).Scan(&st.VersionsPending)

	_ = s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM document_versions v
		INNER JOIN documents d ON d.id = v.document_id
		WHERE d.tenant_id = $1 AND d.collection_id = $2
		  AND d.deleted_at IS NULL AND v.deleted_at IS NULL AND v.status = 'failed'
	`, tenantID, collectionID).Scan(&st.VersionsFailed)

	return st, nil
}
