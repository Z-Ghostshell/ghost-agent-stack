package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ReindexScope selects which current document versions to enqueue.
type ReindexScope string

const (
	ReindexScopeFailed ReindexScope = "failed"
	ReindexScopeAll    ReindexScope = "all"
)

// ReindexResult is returned by EnqueueReindex.
type ReindexResult struct {
	Enqueued     int
	Scope        ReindexScope
	CollectionID *uuid.UUID
}

// EnqueueReindex marks matching current versions pending and inserts index_jobs
// rows. Versions that already have a pending/running job are skipped.
// collectionID nil means every collection in the tenant.
// scope must be ReindexScopeFailed or ReindexScopeAll (caller validates).
func (s *Store) EnqueueReindex(ctx context.Context, tenantID uuid.UUID, collectionID *uuid.UUID, scope ReindexScope) (*ReindexResult, error) {
	if scope == "" {
		scope = ReindexScopeFailed
	}

	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := `
		SELECT v.id
		FROM documents d
		JOIN document_versions v ON v.id = d.current_version_id
		WHERE d.tenant_id = $1
		  AND d.deleted_at IS NULL
		  AND v.deleted_at IS NULL
		  AND ($2::uuid IS NULL OR d.collection_id = $2)
		  AND ($3::boolean OR v.status = 'failed')
		  AND NOT EXISTS (
			SELECT 1 FROM index_jobs j
			WHERE j.version_id = v.id AND j.status IN ('pending', 'running')
		  )
		FOR UPDATE OF v
	`
	// $3 true means scope=all (do not filter on failed)
	failedOnly := scope == ReindexScopeFailed
	rows, err := tx.Query(ctx, q, tenantID, collectionID, !failedOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var versionIDs []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		versionIDs = append(versionIDs, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	for _, vid := range versionIDs {
		if _, err := tx.Exec(ctx, `
			UPDATE document_versions
			SET status = 'pending', error = NULL
			WHERE id = $1 AND tenant_id = $2
		`, vid, tenantID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO index_jobs (version_id, tenant_id) VALUES ($1, $2)
		`, vid, tenantID); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &ReindexResult{
		Enqueued:     len(versionIDs),
		Scope:        scope,
		CollectionID: collectionID,
	}, nil
}
