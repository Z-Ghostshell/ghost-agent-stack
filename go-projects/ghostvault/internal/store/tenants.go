package store

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func (s *Store) CreateTenant(ctx context.Context, name string, quotaBytes int64, retention int) (*Tenant, error) {
	t := &Tenant{}
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO tenants (name, quota_bytes, retention_keep_last_n)
		VALUES ($1, $2, $3)
		RETURNING id, name, quota_bytes, retention_keep_last_n, created_at, incarnation_id
	`, name, quotaBytes, retention).Scan(&t.ID, &t.Name, &t.QuotaBytes, &t.RetentionKeepLastN, &t.CreatedAt, &t.IncarnationID)
	if err != nil {
		var pgErr *pgconn.PgError
		if asPg(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrAlreadyExists
		}
		return nil, err
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO quota_usage (tenant_id, bytes_used) VALUES ($1, 0)`, t.ID); err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Store) GetTenant(ctx context.Context, id uuid.UUID) (*Tenant, error) {
	t := &Tenant{}
	err := s.Pool.QueryRow(ctx, `
		SELECT id, name, quota_bytes, retention_keep_last_n, created_at, incarnation_id, deleted_at
		FROM tenants WHERE id = $1
	`, id).Scan(&t.ID, &t.Name, &t.QuotaBytes, &t.RetentionKeepLastN, &t.CreatedAt, &t.IncarnationID, &t.DeletedAt)
	return t, mapPGError(err)
}

func (s *Store) GetTenantByName(ctx context.Context, name string) (*Tenant, error) {
	t := &Tenant{}
	err := s.Pool.QueryRow(ctx, `
		SELECT id, name, quota_bytes, retention_keep_last_n, created_at, incarnation_id, deleted_at
		FROM tenants WHERE name = $1
	`, strings.TrimSpace(name)).Scan(&t.ID, &t.Name, &t.QuotaBytes, &t.RetentionKeepLastN, &t.CreatedAt, &t.IncarnationID, &t.DeletedAt)
	return t, mapPGError(err)
}

func (s *Store) ListTenants(ctx context.Context) ([]*Tenant, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, name, quota_bytes, retention_keep_last_n, created_at, incarnation_id, deleted_at
		FROM tenants WHERE deleted_at IS NULL ORDER BY created_at
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Tenant
	for rows.Next() {
		t := &Tenant{}
		if err := rows.Scan(&t.ID, &t.Name, &t.QuotaBytes, &t.RetentionKeepLastN, &t.CreatedAt, &t.IncarnationID, &t.DeletedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) UpdateTenantQuota(ctx context.Context, id uuid.UUID, quotaBytes *int64, retention *int) (*Tenant, error) {
	if quotaBytes != nil {
		if _, err := s.Pool.Exec(ctx, `UPDATE tenants SET quota_bytes = $1 WHERE id = $2`, *quotaBytes, id); err != nil {
			return nil, err
		}
	}
	if retention != nil {
		if _, err := s.Pool.Exec(ctx, `UPDATE tenants SET retention_keep_last_n = $1 WHERE id = $2`, *retention, id); err != nil {
			return nil, err
		}
	}
	return s.GetTenant(ctx, id)
}

func (s *Store) SoftDeleteTenant(ctx context.Context, id uuid.UUID) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE tenants SET deleted_at = now() WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RestoreTenant clears deleted_at on a soft-deleted tenant, making the tenant
// and its collections reachable again. Returns ErrNotFound if the tenant does
// not exist or is not currently soft-deleted.
func (s *Store) RestoreTenant(ctx context.Context, id uuid.UUID) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE tenants SET deleted_at = NULL WHERE id = $1 AND deleted_at IS NOT NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func asPg(err error, target **pgconn.PgError) bool {
	if err == nil {
		return false
	}
	for cur := err; cur != nil; cur = unwrap(cur) {
		if pe, ok := cur.(*pgconn.PgError); ok {
			*target = pe
			return true
		}
	}
	return false
}

func unwrap(err error) error {
	type unwrapper interface{ Unwrap() error }
	if u, ok := err.(unwrapper); ok {
		return u.Unwrap()
	}
	return nil
}
