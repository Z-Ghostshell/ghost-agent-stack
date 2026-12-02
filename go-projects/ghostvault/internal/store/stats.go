package store

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
)

func (s *Store) Stats(ctx context.Context, tenantID uuid.UUID) (*Stats, error) {
	st := &Stats{}
	if err := s.Pool.QueryRow(ctx, `SELECT COALESCE(bytes_used, 0) FROM quota_usage WHERE tenant_id = $1`, tenantID).Scan(&st.BytesUsed); err != nil {
		st.BytesUsed = 0
	}
	_ = s.Pool.QueryRow(ctx, `SELECT count(*) FROM documents WHERE tenant_id=$1 AND deleted_at IS NULL`, tenantID).Scan(&st.DocumentCount)
	_ = s.Pool.QueryRow(ctx, `SELECT count(*) FROM document_versions WHERE tenant_id=$1 AND deleted_at IS NULL`, tenantID).Scan(&st.VersionCount)
	_ = s.Pool.QueryRow(ctx, `SELECT count(*) FROM chunks WHERE tenant_id=$1`, tenantID).Scan(&st.ChunkCount)
	_ = s.Pool.QueryRow(ctx, `SELECT count(*) FROM chunk_embeddings WHERE tenant_id=$1`, tenantID).Scan(&st.EmbeddingCount)
	_ = s.Pool.QueryRow(ctx, `SELECT count(*) FROM index_jobs WHERE tenant_id=$1 AND status IN ('pending','running')`, tenantID).Scan(&st.PendingJobs)
	_ = s.Pool.QueryRow(ctx, `SELECT count(*) FROM index_jobs WHERE tenant_id=$1 AND status='failed'`, tenantID).Scan(&st.FailedJobs)
	return st, nil
}

func (s *Store) AdjustQuotaUsed(ctx context.Context, tenantID uuid.UUID, delta int64) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE quota_usage SET bytes_used = GREATEST(bytes_used + $1, 0), updated_at = now()
		WHERE tenant_id = $2
	`, delta, tenantID)
	return err
}

func (s *Store) AuditEvent(ctx context.Context, tenantID *uuid.UUID, userID *uuid.UUID, action, target string, payload map[string]any) {
	pj := []byte("{}")
	if payload != nil {
		if b, err := json.Marshal(payload); err == nil {
			pj = b
		}
	}
	_, _ = s.Pool.Exec(ctx, `INSERT INTO audit_events (tenant_id, user_id, action, target, payload) VALUES ($1, $2, $3, $4, $5)`, tenantID, userID, action, target, pj)
}
