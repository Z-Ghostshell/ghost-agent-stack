package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// FailedVersionRow is a current document version that failed indexing.
type FailedVersionRow struct {
	DocumentID string     `json:"document_id"`
	VersionID  string     `json:"version_id"`
	Path       string     `json:"path"`
	Status     string     `json:"status"`
	Error      *string    `json:"error,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	IndexedAt  *time.Time `json:"indexed_at,omitempty"`
}

// ListFailedCurrentVersions returns current versions in a collection with status=failed.
func (s *Store) ListFailedCurrentVersions(ctx context.Context, tenantID, collectionID uuid.UUID, limit int) ([]*FailedVersionRow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT d.id, v.id, d.path, v.status, v.error, v.created_at, v.indexed_at
		FROM documents d
		JOIN document_versions v ON v.id = d.current_version_id
		WHERE d.tenant_id = $1
		  AND d.collection_id = $2
		  AND d.deleted_at IS NULL
		  AND v.deleted_at IS NULL
		  AND v.status = 'failed'
		ORDER BY d.path
		LIMIT $3
	`, tenantID, collectionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*FailedVersionRow
	for rows.Next() {
		var docID, verID uuid.UUID
		r := &FailedVersionRow{}
		if err := rows.Scan(&docID, &verID, &r.Path, &r.Status, &r.Error, &r.CreatedAt, &r.IndexedAt); err != nil {
			return nil, err
		}
		r.DocumentID = docID.String()
		r.VersionID = verID.String()
		out = append(out, r)
	}
	return out, rows.Err()
}
