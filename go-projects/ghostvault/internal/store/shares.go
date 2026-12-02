package store

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func scanShare(row pgx.Row) (*Share, error) {
	share := &Share{}
	err := row.Scan(
		&share.ID, &share.TenantID, &share.CollectionID, &share.CreatedByUserID, &share.OwnerHandle,
		&share.ShareToken, &share.AccessCodeHash, &share.ShareType, &share.DisplayName, &share.EntryPath,
		&share.SourcePath, &share.ExpiresAt, &share.RevokedAt, &share.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return share, nil
}

const shareSelectCols = `
	id, tenant_id, collection_id, created_by_user_id, owner_handle, share_token, access_code_hash,
	share_type, display_name, entry_path, source_path, expires_at, revoked_at, created_at`

func (s *Store) CreateShare(ctx context.Context, in CreateShareInput) (*Share, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	shareID := in.ID
	if shareID == uuid.Nil {
		shareID = uuid.New()
	}
	share, err := scanShare(tx.QueryRow(ctx, `
		INSERT INTO shares (
			id, tenant_id, collection_id, created_by_user_id, owner_handle, share_token, access_code_hash,
			share_type, display_name, entry_path, source_path, expires_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING `+shareSelectCols, shareID, in.TenantID, in.CollectionID, in.CreatedByUserID, in.OwnerHandle,
		in.ShareToken, in.AccessCodeHash, string(in.ShareType), in.DisplayName, in.EntryPath,
		nullableString(in.SourcePath), in.ExpiresAt,
	))
	if err != nil {
		var pgErr *pgconn.PgError
		if asPg(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrAlreadyExists
		}
		return nil, mapPGError(err)
	}

	for _, f := range in.Files {
		if _, err := tx.Exec(ctx, `
			INSERT INTO share_files (share_id, path, source_version_id, blob_path, mime_type, size_bytes, ordinal)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, share.ID, f.Path, f.SourceVersionID, f.BlobPath, f.MimeType, f.SizeBytes, f.Ordinal); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return share, nil
}

func (s *Store) ListShares(ctx context.Context, tenantID uuid.UUID) ([]*Share, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT `+shareSelectCols+`
		FROM shares
		WHERE tenant_id = $1
		ORDER BY created_at DESC
	`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Share
	for rows.Next() {
		sh := &Share{}
		if err := rows.Scan(
			&sh.ID, &sh.TenantID, &sh.CollectionID, &sh.CreatedByUserID, &sh.OwnerHandle,
			&sh.ShareToken, &sh.AccessCodeHash, &sh.ShareType, &sh.DisplayName, &sh.EntryPath,
			&sh.SourcePath, &sh.ExpiresAt, &sh.RevokedAt, &sh.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

func (s *Store) ShareTokenTaken(ctx context.Context, ownerHandle, token string) (bool, error) {
	var taken bool
	err := s.Pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM shares WHERE owner_handle = $1 AND share_token = $2)
	`, ownerHandle, token).Scan(&taken)
	return taken, err
}

func (s *Store) ReplaceShare(ctx context.Context, tenantID, shareID, userID uuid.UUID, in ReplaceShareInput) (*Share, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var share *Share
	if in.ClearAccessCode {
		share, err = scanShare(tx.QueryRow(ctx, `
			UPDATE shares
			SET collection_id = $4,
			    share_type = $5,
			    display_name = $6,
			    entry_path = $7,
			    source_path = $8,
			    expires_at = $9,
			    revoked_at = NULL,
			    access_code_hash = NULL
			WHERE tenant_id = $1 AND id = $2 AND created_by_user_id = $3
			RETURNING `+shareSelectCols,
			tenantID, shareID, userID, in.CollectionID, string(in.ShareType), in.DisplayName, in.EntryPath,
			nullableString(in.SourcePath), in.ExpiresAt,
		))
	} else {
		share, err = scanShare(tx.QueryRow(ctx, `
			UPDATE shares
			SET collection_id = $4,
			    share_type = $5,
			    display_name = $6,
			    entry_path = $7,
			    source_path = $8,
			    expires_at = $9,
			    revoked_at = NULL,
			    access_code_hash = COALESCE($10, access_code_hash)
			WHERE tenant_id = $1 AND id = $2 AND created_by_user_id = $3
			RETURNING `+shareSelectCols,
			tenantID, shareID, userID, in.CollectionID, string(in.ShareType), in.DisplayName, in.EntryPath,
			nullableString(in.SourcePath), in.ExpiresAt, in.AccessCodeHash,
		))
	}
	if err != nil {
		return nil, mapPGError(err)
	}

	if _, err := tx.Exec(ctx, `DELETE FROM share_files WHERE share_id = $1`, shareID); err != nil {
		return nil, err
	}
	for _, f := range in.Files {
		if _, err := tx.Exec(ctx, `
			INSERT INTO share_files (share_id, path, source_version_id, blob_path, mime_type, size_bytes, ordinal)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, shareID, f.Path, f.SourceVersionID, f.BlobPath, f.MimeType, f.SizeBytes, f.Ordinal); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return share, nil
}

func (s *Store) GetShareByHandleToken(ctx context.Context, ownerHandle, token string) (*Share, error) {
	sh, err := scanShare(s.Pool.QueryRow(ctx, `
		SELECT `+shareSelectCols+`
		FROM shares
		WHERE owner_handle = $1 AND share_token = $2
	`, ownerHandle, token))
	return sh, mapPGError(err)
}

// GetShareByToken looks up by token alone (legacy admin helper). Prefer GetShareByHandleToken.
func (s *Store) GetShareByToken(ctx context.Context, token string) (*Share, error) {
	sh, err := scanShare(s.Pool.QueryRow(ctx, `
		SELECT `+shareSelectCols+`
		FROM shares
		WHERE share_token = $1
		ORDER BY created_at DESC
		LIMIT 1
	`, token))
	return sh, mapPGError(err)
}

func (s *Store) GetShareByID(ctx context.Context, tenantID, shareID uuid.UUID) (*Share, error) {
	sh, err := scanShare(s.Pool.QueryRow(ctx, `
		SELECT `+shareSelectCols+`
		FROM shares
		WHERE tenant_id = $1 AND id = $2
	`, tenantID, shareID))
	return sh, mapPGError(err)
}

func (s *Store) UpdateOwnerHandle(ctx context.Context, tenantID uuid.UUID, oldHandle, newHandle string) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE shares SET owner_handle = $3
		WHERE tenant_id = $1 AND owner_handle = $2
	`, tenantID, oldHandle, newHandle)
	return err
}

func (s *Store) RevokeShare(ctx context.Context, tenantID, shareID uuid.UUID) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE shares SET revoked_at = now()
		WHERE tenant_id = $1 AND id = $2 AND revoked_at IS NULL
	`, tenantID, shareID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetShareFile(ctx context.Context, shareID uuid.UUID, path string) (*ShareFile, error) {
	f := &ShareFile{}
	err := s.Pool.QueryRow(ctx, `
		SELECT id, share_id, path, source_version_id, blob_path, mime_type, size_bytes, ordinal
		FROM share_files
		WHERE share_id = $1 AND path = $2
	`, shareID, path).Scan(
		&f.ID, &f.ShareID, &f.Path, &f.SourceVersionID, &f.BlobPath, &f.MimeType, &f.SizeBytes, &f.Ordinal,
	)
	return f, mapPGError(err)
}

func (s *Store) ListShareFiles(ctx context.Context, shareID uuid.UUID) ([]*ShareFile, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, share_id, path, source_version_id, blob_path, mime_type, size_bytes, ordinal
		FROM share_files
		WHERE share_id = $1
		ORDER BY ordinal, path
	`, shareID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*ShareFile
	for rows.Next() {
		f := &ShareFile{}
		if err := rows.Scan(
			&f.ID, &f.ShareID, &f.Path, &f.SourceVersionID, &f.BlobPath, &f.MimeType, &f.SizeBytes, &f.Ordinal,
		); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ShareStatus returns active, expired, or revoked for a share row.
func ShareStatus(sh *Share) string {
	if sh.RevokedAt != nil {
		return "revoked"
	}
	if sh.ExpiresAt != nil && sh.ExpiresAt.Before(time.Now()) {
		return "expired"
	}
	return "active"
}

func (s *Store) IsShareAccessible(sh *Share) bool {
	return ShareStatus(sh) == "active"
}

func ShareRequiresAccessCode(sh *Share) bool {
	return sh.AccessCodeHash != nil && strings.TrimSpace(*sh.AccessCodeHash) != ""
}

func nullableString(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	out := s
	return &out
}
