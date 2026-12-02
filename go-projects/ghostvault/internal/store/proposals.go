package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrDraftLimitExceeded = errors.New("active draft limit exceeded")

func (s *Store) CountActiveDraftOps(ctx context.Context, tenantID uuid.UUID, dialogID string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM vault_draft_ops
		WHERE tenant_id = $1 AND dialog_id = $2 AND status = 'active'
	`, tenantID, dialogID).Scan(&n)
	return n, err
}

func (s *Store) CreateProposal(ctx context.Context, in CreateProposalInput) (*VaultProposal, []*VaultDraftOp, error) {
	active, err := s.CountActiveDraftOps(ctx, in.TenantID, in.DialogID)
	if err != nil {
		return nil, nil, err
	}
	if active+len(in.Ops) > MaxActiveDraftsPerDialog {
		return nil, nil, ErrDraftLimitExceeded
	}

	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	expiresAt := time.Now().Add(ProposalTTL)
	prop := &VaultProposal{}
	err = tx.QueryRow(ctx, `
		INSERT INTO vault_proposals (tenant_id, dialog_id, agent_id, collection_id, expires_at)
		VALUES ($1, $2, NULLIF($3, ''), $4, $5)
		RETURNING id, tenant_id, dialog_id, agent_id, collection_id, status, expires_at, created_at
	`, in.TenantID, in.DialogID, in.AgentID, in.CollectionID, expiresAt).Scan(
		&prop.ID, &prop.TenantID, &prop.DialogID, &prop.AgentID, &prop.CollectionID, &prop.Status, &prop.ExpiresAt, &prop.CreatedAt,
	)
	if err != nil {
		return nil, nil, err
	}

	var ops []*VaultDraftOp
	for _, inOp := range in.Ops {
		// Supersede any existing active draft for this path in the dialog.
		var superseded []uuid.UUID
		rows, err := tx.Query(ctx, `
			SELECT id FROM vault_draft_ops
			WHERE tenant_id = $1 AND dialog_id = $2 AND collection_id = $3 AND path = $4 AND status = 'active'
		`, in.TenantID, in.DialogID, in.CollectionID, inOp.Path)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, nil, err
			}
			superseded = append(superseded, id)
		}
		rows.Close()

		op := &VaultDraftOp{}
		var sha, blob, mime, cf, toPath *string
		var size *int64
		if inOp.ToPath != "" {
			toPath = &inOp.ToPath
		}
		if inOp.Op != DraftOpDelete && (inOp.Op != DraftOpRename || len(inOp.Content) != 0) {
			if inOp.ContentSHA256 != "" {
				sha = &inOp.ContentSHA256
				blob = &inOp.BlobPath
				size = &inOp.SizeBytes
				mime = &inOp.MimeType
				cf = &inOp.ContentFormat
			}
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO vault_draft_ops
				(proposal_id, tenant_id, collection_id, dialog_id, path, to_path, op,
				 content_sha256, blob_path, size_bytes, mime_type, content_format, base_version_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
			RETURNING id, proposal_id, tenant_id, collection_id, dialog_id, path, to_path, op,
			          content_sha256, blob_path, size_bytes, mime_type, content_format,
			          base_version_id, status, superseded_by, created_at
		`, prop.ID, in.TenantID, in.CollectionID, in.DialogID, inOp.Path, toPath, string(inOp.Op),
			sha, blob, size, mime, cf, inOp.BaseVersionID,
		).Scan(
			&op.ID, &op.ProposalID, &op.TenantID, &op.CollectionID, &op.DialogID, &op.Path, &op.ToPath, &op.Op,
			&op.ContentSHA256, &op.BlobPath, &op.SizeBytes, &op.MimeType, &op.ContentFormat,
			&op.BaseVersionID, &op.Status, &op.SupersededBy, &op.CreatedAt,
		)
		if err != nil {
			return nil, nil, err
		}
		for _, oldID := range superseded {
			if _, err := tx.Exec(ctx, `
				UPDATE vault_draft_ops SET status = 'superseded', superseded_by = $1
				WHERE id = $2 AND status = 'active'
			`, op.ID, oldID); err != nil {
				return nil, nil, err
			}
		}
		ops = append(ops, op)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, nil, err
	}
	return prop, ops, nil
}

func (s *Store) ListProposals(ctx context.Context, tenantID uuid.UUID, dialogID string, status ProposalStatus) ([]*VaultProposal, error) {
	q := `
		SELECT id, tenant_id, dialog_id, agent_id, collection_id, status, expires_at, created_at
		FROM vault_proposals
		WHERE tenant_id = $1 AND dialog_id = $2
	`
	args := []any{tenantID, dialogID}
	if status != "" {
		q += ` AND status = $3`
		args = append(args, string(status))
	}
	q += ` ORDER BY created_at DESC`

	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*VaultProposal
	for rows.Next() {
		p := &VaultProposal{}
		if err := rows.Scan(&p.ID, &p.TenantID, &p.DialogID, &p.AgentID, &p.CollectionID, &p.Status, &p.ExpiresAt, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetProposal(ctx context.Context, tenantID, proposalID uuid.UUID) (*VaultProposal, error) {
	p := &VaultProposal{}
	err := s.Pool.QueryRow(ctx, `
		SELECT id, tenant_id, dialog_id, agent_id, collection_id, status, expires_at, created_at
		FROM vault_proposals WHERE tenant_id = $1 AND id = $2
	`, tenantID, proposalID).Scan(
		&p.ID, &p.TenantID, &p.DialogID, &p.AgentID, &p.CollectionID, &p.Status, &p.ExpiresAt, &p.CreatedAt,
	)
	return p, mapPGError(err)
}

func (s *Store) ListDraftOps(ctx context.Context, proposalID uuid.UUID, statuses ...DraftOpStatus) ([]*VaultDraftOp, error) {
	q := `
		SELECT id, proposal_id, tenant_id, collection_id, dialog_id, path, to_path, op,
		       content_sha256, blob_path, size_bytes, mime_type, content_format,
		       base_version_id, status, superseded_by, created_at
		FROM vault_draft_ops WHERE proposal_id = $1
	`
	args := []any{proposalID}
	if len(statuses) > 0 {
		q += ` AND status = ANY($2)`
		ss := make([]string, len(statuses))
		for i, st := range statuses {
			ss[i] = string(st)
		}
		args = append(args, ss)
	}
	q += ` ORDER BY created_at ASC`

	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDraftOps(rows)
}

func scanDraftOps(rows pgx.Rows) ([]*VaultDraftOp, error) {
	var out []*VaultDraftOp
	for rows.Next() {
		op := &VaultDraftOp{}
		if err := rows.Scan(
			&op.ID, &op.ProposalID, &op.TenantID, &op.CollectionID, &op.DialogID, &op.Path, &op.ToPath, &op.Op,
			&op.ContentSHA256, &op.BlobPath, &op.SizeBytes, &op.MimeType, &op.ContentFormat,
			&op.BaseVersionID, &op.Status, &op.SupersededBy, &op.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, op)
	}
	return out, rows.Err()
}

func (s *Store) GetActiveDraftOp(ctx context.Context, tenantID uuid.UUID, dialogID, path string, collectionID uuid.UUID) (*VaultDraftOp, error) {
	op := &VaultDraftOp{}
	err := s.Pool.QueryRow(ctx, `
		SELECT id, proposal_id, tenant_id, collection_id, dialog_id, path, to_path, op,
		       content_sha256, blob_path, size_bytes, mime_type, content_format,
		       base_version_id, status, superseded_by, created_at
		FROM vault_draft_ops
		WHERE tenant_id = $1 AND dialog_id = $2 AND collection_id = $3 AND path = $4 AND status = 'active'
		ORDER BY created_at DESC LIMIT 1
	`, tenantID, dialogID, collectionID, path).Scan(
		&op.ID, &op.ProposalID, &op.TenantID, &op.CollectionID, &op.DialogID, &op.Path, &op.ToPath, &op.Op,
		&op.ContentSHA256, &op.BlobPath, &op.SizeBytes, &op.MimeType, &op.ContentFormat,
		&op.BaseVersionID, &op.Status, &op.SupersededBy, &op.CreatedAt,
	)
	return op, mapPGError(err)
}

func (s *Store) GetDraftOpForCommit(ctx context.Context, tenantID, proposalID uuid.UUID, path string) (*VaultDraftOp, error) {
	op := &VaultDraftOp{}
	err := s.Pool.QueryRow(ctx, `
		SELECT id, proposal_id, tenant_id, collection_id, dialog_id, path, to_path, op,
		       content_sha256, blob_path, size_bytes, mime_type, content_format,
		       base_version_id, status, superseded_by, created_at
		FROM vault_draft_ops
		WHERE tenant_id = $1 AND proposal_id = $2 AND path = $3 AND status = 'active'
	`, tenantID, proposalID, path).Scan(
		&op.ID, &op.ProposalID, &op.TenantID, &op.CollectionID, &op.DialogID, &op.Path, &op.ToPath, &op.Op,
		&op.ContentSHA256, &op.BlobPath, &op.SizeBytes, &op.MimeType, &op.ContentFormat,
		&op.BaseVersionID, &op.Status, &op.SupersededBy, &op.CreatedAt,
	)
	return op, mapPGError(err)
}

func (s *Store) MarkDraftOpStatus(ctx context.Context, opID uuid.UUID, status DraftOpStatus) error {
	_, err := s.Pool.Exec(ctx, `UPDATE vault_draft_ops SET status = $1 WHERE id = $2`, string(status), opID)
	return err
}

func (s *Store) MarkDraftOpsStaleForPath(ctx context.Context, tenantID, collectionID uuid.UUID, path string) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE vault_draft_ops SET status = 'stale'
		WHERE tenant_id = $1 AND collection_id = $2 AND path = $3 AND status = 'active'
	`, tenantID, collectionID, path)
	return err
}

func (s *Store) CloseProposalIfDone(ctx context.Context, proposalID uuid.UUID) error {
	var remaining int
	err := s.Pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM vault_draft_ops
		WHERE proposal_id = $1 AND status = 'active'
	`, proposalID).Scan(&remaining)
	if err != nil {
		return err
	}
	if remaining == 0 {
		_, err = s.Pool.Exec(ctx, `UPDATE vault_proposals SET status = 'closed' WHERE id = $1`, proposalID)
	}
	return err
}

func (s *Store) DiscardDraftOp(ctx context.Context, tenantID, proposalID uuid.UUID, path string) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE vault_draft_ops SET status = 'discarded'
		WHERE tenant_id = $1 AND proposal_id = $2 AND path = $3 AND status IN ('active', 'stale')
	`, tenantID, proposalID, path)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return s.CloseProposalIfDone(ctx, proposalID)
}

func (s *Store) DiscardProposal(ctx context.Context, tenantID, proposalID uuid.UUID) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE vault_draft_ops SET status = 'discarded'
		WHERE tenant_id = $1 AND proposal_id = $2 AND status IN ('active', 'stale')
	`, tenantID, proposalID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.GetProposal(ctx, tenantID, proposalID); err != nil {
			return err
		}
	}
	_, err = s.Pool.Exec(ctx, `
		UPDATE vault_proposals SET status = 'closed' WHERE tenant_id = $1 AND id = $2
	`, tenantID, proposalID)
	return err
}

func (s *Store) ListActiveDraftPaths(ctx context.Context, tenantID uuid.UUID, dialogID string) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT DISTINCT path FROM vault_draft_ops
		WHERE tenant_id = $1 AND dialog_id = $2 AND status = 'active'
		ORDER BY path
	`, tenantID, dialogID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, rows.Err()
}

func (s *Store) ExpireProposals(ctx context.Context) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE vault_draft_ops SET status = 'expired'
		WHERE status IN ('active', 'stale')
		  AND proposal_id IN (
		    SELECT id FROM vault_proposals WHERE status = 'open' AND expires_at < now()
		  )
	`)
	if err != nil {
		return 0, err
	}
	n := tag.RowsAffected()
	_, err = s.Pool.Exec(ctx, `
		UPDATE vault_proposals SET status = 'closed'
		WHERE status = 'open' AND expires_at < now()
	`)
	return n, err
}
