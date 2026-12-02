package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type CreateVersionInput struct {
	TenantID      uuid.UUID
	CollectionID  uuid.UUID
	Path          string
	ContentSHA256 string
	SizeBytes     int64
	MimeType      string
	ContentFormat string
	BlobPath      string
	Metadata      map[string]any
	CreatedBy     uuid.UUID
	QuotaBytes    int64
	// ExpiresAt, when non-nil, is written to documents.expires_at on insert and
	// updated on upsert. When nil, the upsert preserves any existing expiry
	// unless the caller passes ExpiresAtFromPolicy.
	ExpiresAt *time.Time
	// ExpiresAtFromPolicy, when true, signals the caller computed ExpiresAt
	// from the collection's forget_policy. The upsert will set documents.expires_at
	// to ExpiresAt (which may be nil to clear). When false and ExpiresAt is nil,
	// existing expires_at is preserved.
	ExpiresAtFromPolicy bool
	IsEncrypted         bool
}

type CreateVersionResult struct {
	Document *Document
	Version  *DocumentVersion
	Created  bool
}

func (s *Store) UpsertDocumentVersion(ctx context.Context, in CreateVersionInput) (*CreateVersionResult, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockCollectionPathMutations(ctx, tx, in.CollectionID); err != nil {
		return nil, err
	}

	doc := &Document{}
	// expires_at policy:
	//   - If caller provides ExpiresAt explicitly (non-nil) → set/overwrite.
	//   - Else if ExpiresAtFromPolicy is true (caller resolved policy to nil)
	//     → clear expires_at.
	//   - Else → COALESCE: preserve existing expires_at on conflict, set NULL on insert.
	if in.ExpiresAt != nil || in.ExpiresAtFromPolicy {
		err = tx.QueryRow(ctx, `
			INSERT INTO documents (tenant_id, collection_id, path, expires_at)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (collection_id, path) DO UPDATE
			  SET deleted_at = NULL,
			      expires_at = EXCLUDED.expires_at
			RETURNING id, tenant_id, collection_id, path, current_version_id, created_at, deleted_at, expires_at, incarnation_id, revision_seq
		`, in.TenantID, in.CollectionID, in.Path, in.ExpiresAt).Scan(
			&doc.ID, &doc.TenantID, &doc.CollectionID, &doc.Path, &doc.CurrentVersionID, &doc.CreatedAt, &doc.DeletedAt, &doc.ExpiresAt, &doc.IncarnationID, &doc.RevisionSeq,
		)
	} else {
		err = tx.QueryRow(ctx, `
			INSERT INTO documents (tenant_id, collection_id, path)
			VALUES ($1, $2, $3)
			ON CONFLICT (collection_id, path) DO UPDATE SET deleted_at = NULL
			RETURNING id, tenant_id, collection_id, path, current_version_id, created_at, deleted_at, expires_at, incarnation_id, revision_seq
		`, in.TenantID, in.CollectionID, in.Path).Scan(
			&doc.ID, &doc.TenantID, &doc.CollectionID, &doc.Path, &doc.CurrentVersionID, &doc.CreatedAt, &doc.DeletedAt, &doc.ExpiresAt, &doc.IncarnationID, &doc.RevisionSeq,
		)
	}
	if err != nil {
		return nil, err
	}

	v := &DocumentVersion{}
	mdJSON, _ := json.Marshal(in.Metadata)
	err = tx.QueryRow(ctx, `
		SELECT id, document_id, tenant_id, content_sha256, size_bytes, mime_type, content_format, blob_path, metadata, is_encrypted, status, error, indexed_at, created_by, created_at, deleted_at
		FROM document_versions WHERE document_id = $1 AND content_sha256 = $2
	`, doc.ID, in.ContentSHA256).Scan(
		&v.ID, &v.DocumentID, &v.TenantID, &v.ContentSHA256, &v.SizeBytes, &v.MimeType, &v.ContentFormat, &v.BlobPath,
		&mdJSON, &v.IsEncrypted, &v.Status, &v.Error, &v.IndexedAt, &v.CreatedBy, &v.CreatedAt, &v.DeletedAt,
	)
	if err == nil {
		_ = json.Unmarshal(mdJSON, &v.Metadata)
		if err := setCurrentVersion(ctx, tx, doc, v.ID); err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		doc.CurrentVersionID = &v.ID
		return &CreateVersionResult{Document: doc, Version: v, Created: false}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	var bytesUsed int64
	if err := tx.QueryRow(ctx, `
		SELECT bytes_used FROM quota_usage WHERE tenant_id = $1 FOR UPDATE
	`, in.TenantID).Scan(&bytesUsed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			if _, err := tx.Exec(ctx, `INSERT INTO quota_usage (tenant_id, bytes_used) VALUES ($1, 0)`, in.TenantID); err != nil {
				return nil, err
			}
			bytesUsed = 0
		} else {
			return nil, err
		}
	}
	if bytesUsed+in.SizeBytes > in.QuotaBytes {
		return nil, ErrQuotaExceeded
	}

	if in.IsEncrypted {
		err = tx.QueryRow(ctx, `
			INSERT INTO document_versions
				(document_id, tenant_id, content_sha256, size_bytes, mime_type, content_format, blob_path, metadata, is_encrypted, created_by, status, indexed_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, true, $9, 'ready', now())
			RETURNING id, document_id, tenant_id, content_sha256, size_bytes, mime_type, content_format, blob_path, metadata, is_encrypted, status, error, indexed_at, created_by, created_at, deleted_at
		`, doc.ID, in.TenantID, in.ContentSHA256, in.SizeBytes, in.MimeType, in.ContentFormat, in.BlobPath, mdJSON, in.CreatedBy).Scan(
			&v.ID, &v.DocumentID, &v.TenantID, &v.ContentSHA256, &v.SizeBytes, &v.MimeType, &v.ContentFormat, &v.BlobPath,
			&mdJSON, &v.IsEncrypted, &v.Status, &v.Error, &v.IndexedAt, &v.CreatedBy, &v.CreatedAt, &v.DeletedAt,
		)
	} else {
		err = tx.QueryRow(ctx, `
			INSERT INTO document_versions
				(document_id, tenant_id, content_sha256, size_bytes, mime_type, content_format, blob_path, metadata, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			RETURNING id, document_id, tenant_id, content_sha256, size_bytes, mime_type, content_format, blob_path, metadata, is_encrypted, status, error, indexed_at, created_by, created_at, deleted_at
		`, doc.ID, in.TenantID, in.ContentSHA256, in.SizeBytes, in.MimeType, in.ContentFormat, in.BlobPath, mdJSON, in.CreatedBy).Scan(
			&v.ID, &v.DocumentID, &v.TenantID, &v.ContentSHA256, &v.SizeBytes, &v.MimeType, &v.ContentFormat, &v.BlobPath,
			&mdJSON, &v.IsEncrypted, &v.Status, &v.Error, &v.IndexedAt, &v.CreatedBy, &v.CreatedAt, &v.DeletedAt,
		)
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(mdJSON, &v.Metadata)

	if _, err := tx.Exec(ctx, `
		UPDATE quota_usage SET bytes_used = bytes_used + $1, updated_at = now() WHERE tenant_id = $2
	`, in.SizeBytes, in.TenantID); err != nil {
		return nil, err
	}

	if err := setCurrentVersion(ctx, tx, doc, v.ID); err != nil {
		return nil, err
	}

	if !in.IsEncrypted {
		if _, err := tx.Exec(ctx, `
			INSERT INTO index_jobs (version_id, tenant_id) VALUES ($1, $2)
		`, v.ID, in.TenantID); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &CreateVersionResult{Document: doc, Version: v, Created: true}, nil
}

// Read back the trigger-produced lifecycle tokens, not the pre-version upsert row.
func setCurrentVersion(ctx context.Context, tx pgx.Tx, doc *Document, versionID uuid.UUID) error {
	return tx.QueryRow(ctx, `
		UPDATE documents SET current_version_id = $1 WHERE id = $2
		RETURNING current_version_id, incarnation_id, revision_seq
	`, versionID, doc.ID).Scan(&doc.CurrentVersionID, &doc.IncarnationID, &doc.RevisionSeq)
}

func (s *Store) GetDocumentByPath(ctx context.Context, tenantID, collectionID uuid.UUID, path string) (*Document, error) {
	d := &Document{}
	err := s.Pool.QueryRow(ctx, `
		SELECT id, tenant_id, collection_id, path, current_version_id, created_at, deleted_at, expires_at, incarnation_id, revision_seq
		FROM documents
		WHERE tenant_id = $1 AND collection_id = $2 AND path = $3
		  AND deleted_at IS NULL
		  AND (expires_at IS NULL OR expires_at > now())
	`, tenantID, collectionID, path).Scan(&d.ID, &d.TenantID, &d.CollectionID, &d.Path, &d.CurrentVersionID, &d.CreatedAt, &d.DeletedAt, &d.ExpiresAt, &d.IncarnationID, &d.RevisionSeq)
	return d, mapPGError(err)
}

// ListActiveDocumentPaths returns every live path in a collection (no row cap).
// Unlike ListDocuments, this is used for organize validation so targets hidden
// by the list limit or expiry filters are still treated as occupied.
func (s *Store) ListActiveDocumentPaths(ctx context.Context, tenantID, collectionID uuid.UUID) (map[string]struct{}, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT path
		FROM documents
		WHERE tenant_id = $1 AND collection_id = $2
		  AND deleted_at IS NULL
		  AND (expires_at IS NULL OR expires_at > now())
	`, tenantID, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		out[path] = struct{}{}
	}
	return out, rows.Err()
}

func (s *Store) ListDocuments(ctx context.Context, tenantID, collectionID uuid.UUID, prefix string, limit int) ([]*DocumentListRow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT d.id, d.tenant_id, d.collection_id, d.path, d.current_version_id,
			COALESCE(v.is_encrypted, false), d.created_at, d.deleted_at, d.expires_at, d.incarnation_id, d.revision_seq
		FROM documents d
		LEFT JOIN document_versions v ON v.id = d.current_version_id
		WHERE d.tenant_id = $1 AND d.collection_id = $2
		  AND d.deleted_at IS NULL
		  AND (d.expires_at IS NULL OR d.expires_at > now())
		  AND d.path LIKE $3
		ORDER BY d.path LIMIT $4
	`, tenantID, collectionID, prefix+"%", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*DocumentListRow
	for rows.Next() {
		d := &DocumentListRow{}
		if err := rows.Scan(&d.ID, &d.TenantID, &d.CollectionID, &d.Path, &d.CurrentVersionID, &d.IsEncrypted, &d.CreatedAt, &d.DeletedAt, &d.ExpiresAt, &d.IncarnationID, &d.RevisionSeq); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) IsDocumentEncrypted(ctx context.Context, tenantID, collectionID uuid.UUID, path string) (bool, error) {
	var encrypted bool
	err := s.Pool.QueryRow(ctx, `
		SELECT COALESCE(v.is_encrypted, false)
		FROM documents d
		LEFT JOIN document_versions v ON v.id = d.current_version_id
		WHERE d.tenant_id = $1 AND d.collection_id = $2 AND d.path = $3
		  AND d.deleted_at IS NULL
		  AND (d.expires_at IS NULL OR d.expires_at > now())
	`, tenantID, collectionID, path).Scan(&encrypted)
	if err != nil {
		return false, mapPGError(err)
	}
	return encrypted, nil
}

func (s *Store) GetVersion(ctx context.Context, tenantID, versionID uuid.UUID) (*DocumentVersion, error) {
	v := &DocumentVersion{}
	var mdJSON []byte
	err := s.Pool.QueryRow(ctx, `
		SELECT id, document_id, tenant_id, content_sha256, size_bytes, mime_type, content_format, blob_path, metadata, is_encrypted, status, error, indexed_at, created_by, created_at, deleted_at
		FROM document_versions WHERE tenant_id = $1 AND id = $2
	`, tenantID, versionID).Scan(
		&v.ID, &v.DocumentID, &v.TenantID, &v.ContentSHA256, &v.SizeBytes, &v.MimeType, &v.ContentFormat, &v.BlobPath,
		&mdJSON, &v.IsEncrypted, &v.Status, &v.Error, &v.IndexedAt, &v.CreatedBy, &v.CreatedAt, &v.DeletedAt,
	)
	if err != nil {
		return nil, mapPGError(err)
	}
	_ = json.Unmarshal(mdJSON, &v.Metadata)
	return v, nil
}

func (s *Store) ListVersions(ctx context.Context, tenantID, documentID uuid.UUID) ([]*DocumentVersion, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, document_id, tenant_id, content_sha256, size_bytes, mime_type, content_format, blob_path, metadata, is_encrypted, status, error, indexed_at, created_by, created_at, deleted_at
		FROM document_versions
		WHERE tenant_id = $1 AND document_id = $2 AND deleted_at IS NULL
		ORDER BY created_at DESC
	`, tenantID, documentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*DocumentVersion
	for rows.Next() {
		v := &DocumentVersion{}
		var mdJSON []byte
		if err := rows.Scan(&v.ID, &v.DocumentID, &v.TenantID, &v.ContentSHA256, &v.SizeBytes, &v.MimeType, &v.ContentFormat, &v.BlobPath, &mdJSON, &v.IsEncrypted, &v.Status, &v.Error, &v.IndexedAt, &v.CreatedBy, &v.CreatedAt, &v.DeletedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(mdJSON, &v.Metadata)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) MergeVersionMetadata(ctx context.Context, versionID uuid.UUID, patch map[string]any) error {
	if len(patch) == 0 {
		return nil
	}
	b, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `
		UPDATE document_versions
		SET metadata = COALESCE(metadata, '{}'::jsonb) || $1::jsonb
		WHERE id = $2
	`, b, versionID)
	return err
}

func (s *Store) UpdateVersionStatus(ctx context.Context, versionID uuid.UUID, status VersionStatus, errMsg *string) error {
	var indexedAt *time.Time
	if status == VersionReady {
		now := time.Now()
		indexedAt = &now
	}
	_, err := s.Pool.Exec(ctx, `
		UPDATE document_versions SET status = $1, error = $2, indexed_at = COALESCE($3, indexed_at) WHERE id = $4
	`, string(status), errMsg, indexedAt, versionID)
	return err
}

func (s *Store) SoftDeleteDocument(ctx context.Context, tenantID, documentID uuid.UUID) error {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var collectionID uuid.UUID
	if err := tx.QueryRow(ctx, `
		SELECT collection_id FROM documents WHERE tenant_id = $1 AND id = $2 AND deleted_at IS NULL
	`, tenantID, documentID).Scan(&collectionID); err != nil {
		return mapPGError(err)
	}
	if err := lockCollectionPathMutations(ctx, tx, collectionID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE documents SET deleted_at = now() WHERE tenant_id = $1 AND id = $2 AND deleted_at IS NULL
	`, tenantID, documentID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

func (s *Store) SoftDeleteVersion(ctx context.Context, tenantID, versionID uuid.UUID) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE document_versions SET deleted_at = now() WHERE tenant_id = $1 AND id = $2 AND deleted_at IS NULL
	`, tenantID, versionID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// EscapeLikePrefix escapes LIKE metacharacters so prefix matching is literal.
// Callers should append "%" after escaping to match all paths under the prefix.
func EscapeLikePrefix(prefix string) string {
	var b strings.Builder
	b.Grow(len(prefix))
	for _, r := range prefix {
		switch r {
		case '\\', '%', '_':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// UpdateDocumentExpiryByPrefix sets expires_at on all non-deleted documents
// whose path starts with prefix (literal prefix match). Returns rows updated.
func (s *Store) UpdateDocumentExpiryByPrefix(ctx context.Context, tenantID, collectionID uuid.UUID, prefix string, expiresAt time.Time) (int64, error) {
	if prefix == "" {
		return 0, errors.New("prefix is required")
	}
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockCollectionPathMutations(ctx, tx, collectionID); err != nil {
		return 0, err
	}

	pattern := EscapeLikePrefix(prefix) + "%"
	tag, err := tx.Exec(ctx, `
		UPDATE documents
		SET expires_at = $1
		WHERE tenant_id = $2
		  AND collection_id = $3
		  AND deleted_at IS NULL
		  AND path LIKE $4 ESCAPE '\'
	`, expiresAt, tenantID, collectionID, pattern)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
