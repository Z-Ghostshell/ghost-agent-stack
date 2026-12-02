package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ErrUndoConflict is returned when a committed op cannot be undone because the
// document was changed after the commit (a newer version was committed or the
// document content no longer matches what this op produced).
var ErrUndoConflict = errors.New("document changed since commit; cannot undo")

// GetCommittedDraftOp fetches a committed op by proposal + path. Used by undo to
// recover the op kind, content SHA (the commit result) and base version.
func (s *Store) GetCommittedDraftOp(ctx context.Context, tenantID, proposalID uuid.UUID, path string) (*VaultDraftOp, error) {
	op := &VaultDraftOp{}
	err := s.Pool.QueryRow(ctx, `
		SELECT id, proposal_id, tenant_id, collection_id, dialog_id, path, to_path, op,
		       content_sha256, blob_path, size_bytes, mime_type, content_format,
		       base_version_id, status, superseded_by, created_at
		FROM vault_draft_ops
		WHERE tenant_id = $1 AND proposal_id = $2 AND path = $3 AND status = 'committed'
		ORDER BY created_at DESC
		LIMIT 1
	`, tenantID, proposalID, path).Scan(
		&op.ID, &op.ProposalID, &op.TenantID, &op.CollectionID, &op.DialogID, &op.Path, &op.ToPath, &op.Op,
		&op.ContentSHA256, &op.BlobPath, &op.SizeBytes, &op.MimeType, &op.ContentFormat,
		&op.BaseVersionID, &op.Status, &op.SupersededBy, &op.CreatedAt,
	)
	return op, mapPGError(err)
}

// currentVersionState loads a live document by path with its current version's
// SHA and creation time, taking a row lock so undo is serialized against
// concurrent commits.
func currentVersionState(ctx context.Context, tx pgx.Tx, tenantID, collectionID uuid.UUID, path string) (docID uuid.UUID, currentVersionID *uuid.UUID, sha string, versionCreatedAt time.Time, err error) {
	err = tx.QueryRow(ctx, `
		SELECT d.id, d.current_version_id, dv.content_sha256, dv.created_at
		FROM documents d
		LEFT JOIN document_versions dv ON dv.id = d.current_version_id
		WHERE d.tenant_id = $1 AND d.collection_id = $2 AND d.path = $3
		  AND d.deleted_at IS NULL
		FOR UPDATE OF d
	`, tenantID, collectionID, path).Scan(&docID, &currentVersionID, &sha, &versionCreatedAt)
	return docID, currentVersionID, sha, versionCreatedAt, err
}

// UndoCommittedUpdate reverts a committed update op: it repoints the document's
// current version back to baseVersionID and removes the committed version from
// search + history. It only proceeds when the document's current content still
// matches expectedSHA (the SHA this op committed) — if anything was committed on
// top, it returns ErrUndoConflict and makes no changes.
func (s *Store) UndoCommittedUpdate(ctx context.Context, tenantID, collectionID uuid.UUID, path, expectedSHA string, baseVersionID uuid.UUID, committedAfter time.Time) error {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	docID, currentVersionID, sha, versionCreatedAt, err := currentVersionState(ctx, tx, tenantID, collectionID, path)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUndoConflict
		}
		return err
	}
	if currentVersionID == nil || sha != expectedSHA {
		return ErrUndoConflict
	}
	committedVersionID := *currentVersionID

	// Repoint the document back to the pre-commit version.
	if _, err := tx.Exec(ctx, `UPDATE documents SET current_version_id = $1 WHERE id = $2`, baseVersionID, docID); err != nil {
		return err
	}

	// Remove the committed version from search + history — but only if this
	// commit actually created a new version. Content-addressed dedup can point
	// current_version_id at a pre-existing version (the base, or any older
	// version with identical content); those are real history we must not purge.
	// The version was created by this commit iff it isn't the base and its
	// created_at is at/after the op was proposed.
	if committedVersionID != baseVersionID && !versionCreatedAt.Before(committedAfter) {
		if err := purgeVersionTx(ctx, tx, committedVersionID); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// UndoCommittedCreate reverts a committed create op: it soft-deletes the document
// (returning the path to its pre-commit non-existent state) and removes the
// created version from search + history. Guarded by expectedSHA like update undo.
func (s *Store) UndoCommittedCreate(ctx context.Context, tenantID, collectionID uuid.UUID, path, expectedSHA string, committedAfter time.Time) error {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockCollectionPathMutations(ctx, tx, collectionID); err != nil {
		return err
	}

	docID, currentVersionID, sha, versionCreatedAt, err := currentVersionState(ctx, tx, tenantID, collectionID, path)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUndoConflict
		}
		return err
	}
	if currentVersionID == nil || sha != expectedSHA {
		return ErrUndoConflict
	}
	versionID := *currentVersionID

	if _, err := tx.Exec(ctx, `
		UPDATE documents SET deleted_at = now(), current_version_id = NULL WHERE id = $1
	`, docID); err != nil {
		return err
	}
	// Only purge the version if this commit created it. Re-creating a
	// previously soft-deleted path with content identical to an old version
	// dedups onto that older version, which is history we must keep.
	if !versionCreatedAt.Before(committedAfter) {
		if err := purgeVersionTx(ctx, tx, versionID); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// purgeVersionTx drops a version's pending index work and chunks and soft-deletes
// it, so it no longer appears in search or version history. Quota is intentionally
// left in place — the retention worker reclaims it on hard-delete, matching how
// versions retired by keep_last_n are handled.
func purgeVersionTx(ctx context.Context, tx pgx.Tx, versionID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `DELETE FROM index_jobs WHERE version_id = $1`, versionID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM chunks WHERE version_id = $1`, versionID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE document_versions SET deleted_at = now() WHERE id = $1`, versionID); err != nil {
		return err
	}
	return nil
}
