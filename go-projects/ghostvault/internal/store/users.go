package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func (s *Store) CreateUser(ctx context.Context, tenantID uuid.UUID, handle string) (*User, error) {
	u := &User{}
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO users (tenant_id, handle) VALUES ($1, $2)
		RETURNING id, tenant_id, handle, created_at
	`, tenantID, handle).Scan(&u.ID, &u.TenantID, &u.Handle, &u.CreatedAt)
	if err != nil {
		var pe *pgconn.PgError
		if asPg(err, &pe) && pe.Code == "23505" {
			return nil, ErrAlreadyExists
		}
		return nil, err
	}
	return u, nil
}

func (s *Store) GetUser(ctx context.Context, tenantID, userID uuid.UUID) (*User, error) {
	u := &User{}
	err := s.Pool.QueryRow(ctx, `
		SELECT id, tenant_id, handle, created_at
		FROM users WHERE tenant_id = $1 AND id = $2
	`, tenantID, userID).Scan(&u.ID, &u.TenantID, &u.Handle, &u.CreatedAt)
	return u, mapPGError(err)
}

func (s *Store) GetUserByHandle(ctx context.Context, tenantID uuid.UUID, handle string) (*User, error) {
	u := &User{}
	err := s.Pool.QueryRow(ctx, `
		SELECT id, tenant_id, handle, created_at
		FROM users WHERE tenant_id = $1 AND handle = $2
	`, tenantID, handle).Scan(&u.ID, &u.TenantID, &u.Handle, &u.CreatedAt)
	return u, mapPGError(err)
}

func (s *Store) ListUsers(ctx context.Context, tenantID uuid.UUID) ([]*User, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, tenant_id, handle, created_at FROM users WHERE tenant_id = $1 ORDER BY created_at
	`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u := &User{}
		if err := rows.Scan(&u.ID, &u.TenantID, &u.Handle, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) DeleteUser(ctx context.Context, tenantID, userID uuid.UUID) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM users WHERE tenant_id = $1 AND id = $2`, tenantID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetGrants(ctx context.Context, tenantID, userID uuid.UUID, caps []string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM grants WHERE tenant_id = $1 AND user_id = $2`, tenantID, userID); err != nil {
		return err
	}
	for _, c := range caps {
		if _, err := tx.Exec(ctx, `INSERT INTO grants (tenant_id, user_id, capability) VALUES ($1, $2, $3)`, tenantID, userID, c); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) GetGrants(ctx context.Context, tenantID, userID uuid.UUID) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `SELECT capability FROM grants WHERE tenant_id = $1 AND user_id = $2`, tenantID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CreateAPIKey(ctx context.Context, tenantID, userID uuid.UUID, prefix string, hash []byte) (*APIKey, error) {
	k := &APIKey{}
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO api_keys (tenant_id, user_id, prefix, key_hash)
		VALUES ($1, $2, $3, $4)
		RETURNING id, tenant_id, user_id, prefix, key_hash, last_used_at, revoked_at, created_at
	`, tenantID, userID, prefix, hash).Scan(&k.ID, &k.TenantID, &k.UserID, &k.Prefix, &k.KeyHash, &k.LastUsedAt, &k.RevokedAt, &k.CreatedAt)
	return k, err
}

func (s *Store) GetAPIKeyByPrefix(ctx context.Context, prefix string) (*APIKey, error) {
	k := &APIKey{}
	err := s.Pool.QueryRow(ctx, `
		SELECT id, tenant_id, user_id, prefix, key_hash, last_used_at, revoked_at, created_at
		FROM api_keys WHERE prefix = $1 AND revoked_at IS NULL
	`, prefix).Scan(&k.ID, &k.TenantID, &k.UserID, &k.Prefix, &k.KeyHash, &k.LastUsedAt, &k.RevokedAt, &k.CreatedAt)
	return k, mapPGError(err)
}

func (s *Store) TouchAPIKey(ctx context.Context, id uuid.UUID) {
	_, _ = s.Pool.Exec(ctx, `UPDATE api_keys SET last_used_at = $1 WHERE id = $2`, time.Now(), id)
}

func (s *Store) RevokeAPIKey(ctx context.Context, tenantID, keyID uuid.UUID) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE api_keys SET revoked_at = now() WHERE tenant_id = $1 AND id = $2 AND revoked_at IS NULL`, tenantID, keyID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListAPIKeys(ctx context.Context, tenantID, userID uuid.UUID) ([]*APIKey, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, tenant_id, user_id, prefix, key_hash, last_used_at, revoked_at, created_at
		FROM api_keys WHERE tenant_id = $1 AND user_id = $2 ORDER BY created_at
	`, tenantID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*APIKey
	for rows.Next() {
		k := &APIKey{}
		if err := rows.Scan(&k.ID, &k.TenantID, &k.UserID, &k.Prefix, &k.KeyHash, &k.LastUsedAt, &k.RevokedAt, &k.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}
