package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type RetentionCandidate struct {
	VersionID uuid.UUID
	TenantID  uuid.UUID
	BlobPath  string
	SizeBytes int64
}

// FindRetentionVictims returns versions to soft-delete because they exceed
// the per-document keep_last_n window. Latest N (per document) are preserved.
func (s *Store) FindRetentionVictims(ctx context.Context, tenantID uuid.UUID, keepLastN int) ([]RetentionCandidate, error) {
	rows, err := s.Pool.Query(ctx, `
		WITH ranked AS (
			SELECT v.id, v.tenant_id, v.blob_path, v.size_bytes,
				   ROW_NUMBER() OVER (PARTITION BY v.document_id ORDER BY v.created_at DESC) AS rn
			FROM document_versions v
			WHERE v.tenant_id = $1 AND v.deleted_at IS NULL
		)
		SELECT id, tenant_id, blob_path, size_bytes FROM ranked WHERE rn > $2
	`, tenantID, keepLastN)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RetentionCandidate
	for rows.Next() {
		var c RetentionCandidate
		if err := rows.Scan(&c.VersionID, &c.TenantID, &c.BlobPath, &c.SizeBytes); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// FindHardDeleteCandidates returns versions soft-deleted longer than grace ago.
func (s *Store) FindHardDeleteCandidates(ctx context.Context, grace time.Duration) ([]RetentionCandidate, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, tenant_id, blob_path, size_bytes
		FROM document_versions
		WHERE deleted_at IS NOT NULL AND deleted_at < now() - $1::interval
		LIMIT 500
	`, grace.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RetentionCandidate
	for rows.Next() {
		var c RetentionCandidate
		if err := rows.Scan(&c.VersionID, &c.TenantID, &c.BlobPath, &c.SizeBytes); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ExpiredDocument is returned by FindExpiredDocuments for the forget worker.
// It collects all version blobs and their sizes so the worker can unlink files
// and decrement quota without a second query per version.
type ExpiredDocument struct {
	DocumentID uuid.UUID
	TenantID   uuid.UUID
	Path       string
	Versions   []RetentionCandidate
}

// FindExpiredDocuments returns documents past expires_at, with every non-hard-
// deleted version they own (both live and soft-deleted versions count because
// they still hold blobs and quota until the document row goes away). The
// returned slice is bounded by limit; callers should loop until empty.
func (s *Store) FindExpiredDocuments(ctx context.Context, limit int) ([]ExpiredDocument, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT d.id, d.tenant_id, d.path
		FROM documents d
		WHERE d.expires_at IS NOT NULL AND d.expires_at < now()
		ORDER BY d.expires_at
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExpiredDocument
	for rows.Next() {
		var ed ExpiredDocument
		if err := rows.Scan(&ed.DocumentID, &ed.TenantID, &ed.Path); err != nil {
			return nil, err
		}
		out = append(out, ed)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Fetch versions for each document in a second pass.
	for i := range out {
		vrows, err := s.Pool.Query(ctx, `
			SELECT id, tenant_id, blob_path, size_bytes
			FROM document_versions
			WHERE document_id = $1
		`, out[i].DocumentID)
		if err != nil {
			return nil, err
		}
		for vrows.Next() {
			var c RetentionCandidate
			if err := vrows.Scan(&c.VersionID, &c.TenantID, &c.BlobPath, &c.SizeBytes); err != nil {
				vrows.Close()
				return nil, err
			}
			out[i].Versions = append(out[i].Versions, c)
		}
		vrows.Close()
	}
	return out, nil
}

// HardDeleteDocument deletes the document row (FK cascade removes versions,
// chunks, embeddings, index_jobs) and decrements quota_usage by the sum of
// live version sizes provided by the caller. Use in conjunction with
// FindExpiredDocuments + blob.Remove for each version.
func (s *Store) HardDeleteDocument(ctx context.Context, documentID, tenantID uuid.UUID, totalLiveBytes int64) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM documents WHERE id = $1 AND tenant_id = $2`, documentID, tenantID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if totalLiveBytes > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE quota_usage SET bytes_used = GREATEST(bytes_used - $1, 0), updated_at = now() WHERE tenant_id = $2
		`, totalLiveBytes, tenantID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) HardDeleteVersion(ctx context.Context, versionID, tenantID uuid.UUID, sizeBytes int64) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM document_versions WHERE id = $1`, versionID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE quota_usage SET bytes_used = GREATEST(bytes_used - $1, 0), updated_at = now() WHERE tenant_id = $2
	`, sizeBytes, tenantID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) ListActiveTenantIDs(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id FROM tenants WHERE deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
