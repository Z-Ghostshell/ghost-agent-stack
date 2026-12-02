package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// OrphanCollection is a collection whose owning tenant has been soft-deleted,
// so it no longer appears through any tenant-scoped listing. TenantName and
// TenantDeletedAt describe the dead tenant so the UI can label it and offer a
// tenant restore.
type OrphanCollection struct {
	Collection
	TenantName      string    `json:"TenantName"`
	TenantDeletedAt time.Time `json:"TenantDeletedAt"`
}

const collectionCols = `id, tenant_id, name, embedding_model, embedding_dim, chunk_size, chunk_overlap, markdown_aware, max_chunk_bytes, forget_policy, created_at`

func scanCollection(c *Collection, scan func(dest ...any) error) error {
	return scan(
		&c.ID, &c.TenantID, &c.Name, &c.EmbeddingModel, &c.EmbeddingDim,
		&c.ChunkSize, &c.ChunkOverlap, &c.MarkdownAware, &c.MaxChunkBytes, &c.ForgetPolicy, &c.CreatedAt,
	)
}

// ValidateForgetPolicy returns nil for empty (no policy). When set, only
// kind="ttl" with ttl_seconds > 0 is currently accepted.
func ValidateForgetPolicy(raw json.RawMessage) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var fp ForgetPolicy
	if err := json.Unmarshal(raw, &fp); err != nil {
		return fmt.Errorf("forget_policy: %w", err)
	}
	switch fp.Kind {
	case "":
		return nil
	case "ttl":
		if fp.TTLSeconds <= 0 {
			return errors.New("forget_policy.ttl_seconds must be positive when kind=ttl")
		}
	default:
		return fmt.Errorf("forget_policy.kind %q not supported (use \"ttl\")", fp.Kind)
	}
	return nil
}

func ValidateCreateCollectionInput(in *CreateCollectionInput) error {
	if in.Name == "" {
		return errors.New("name is required")
	}
	if in.EmbeddingModel == "" {
		return errors.New("embedding_model is required")
	}
	if in.EmbeddingDim <= 0 {
		return errors.New("embedding_dim must be positive")
	}
	if in.ChunkSize <= 0 {
		return errors.New("chunk_size must be positive")
	}
	if in.ChunkOverlap < 0 {
		return errors.New("chunk_overlap must be non-negative")
	}
	if in.ChunkOverlap >= in.ChunkSize {
		return fmt.Errorf("chunk_overlap must be less than chunk_size (%d)", in.ChunkSize)
	}
	if in.MaxChunkBytes <= 0 {
		return errors.New("max_chunk_bytes must be positive")
	}
	if err := ValidateForgetPolicy(in.ForgetPolicy); err != nil {
		return err
	}
	return nil
}

func (s *Store) CreateCollection(ctx context.Context, tenantID uuid.UUID, in CreateCollectionInput) (*Collection, error) {
	if err := ValidateCreateCollectionInput(&in); err != nil {
		return nil, err
	}
	fp := in.ForgetPolicy
	if len(fp) == 0 {
		fp = nil
	}
	c := &Collection{}
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO collections (
			tenant_id, name, embedding_model, embedding_dim,
			chunk_size, chunk_overlap, markdown_aware, max_chunk_bytes, forget_policy
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING `+collectionCols+`
	`, tenantID, in.Name, in.EmbeddingModel, in.EmbeddingDim,
		in.ChunkSize, in.ChunkOverlap, in.MarkdownAware, in.MaxChunkBytes, fp,
	).Scan(
		&c.ID, &c.TenantID, &c.Name, &c.EmbeddingModel, &c.EmbeddingDim,
		&c.ChunkSize, &c.ChunkOverlap, &c.MarkdownAware, &c.MaxChunkBytes, &c.ForgetPolicy, &c.CreatedAt,
	)
	if err != nil {
		var pe *pgconn.PgError
		if asPg(err, &pe) && pe.Code == "23505" {
			return nil, ErrAlreadyExists
		}
		return nil, err
	}
	return c, nil
}

func (s *Store) GetCollectionByName(ctx context.Context, tenantID uuid.UUID, name string) (*Collection, error) {
	c := &Collection{}
	err := s.Pool.QueryRow(ctx, `
		SELECT `+collectionCols+`
		FROM collections WHERE tenant_id = $1 AND name = $2
	`, tenantID, name).Scan(
		&c.ID, &c.TenantID, &c.Name, &c.EmbeddingModel, &c.EmbeddingDim,
		&c.ChunkSize, &c.ChunkOverlap, &c.MarkdownAware, &c.MaxChunkBytes, &c.ForgetPolicy, &c.CreatedAt,
	)
	return c, mapPGError(err)
}

func (s *Store) GetCollection(ctx context.Context, tenantID, id uuid.UUID) (*Collection, error) {
	c := &Collection{}
	err := s.Pool.QueryRow(ctx, `
		SELECT `+collectionCols+`
		FROM collections WHERE tenant_id = $1 AND id = $2
	`, tenantID, id).Scan(
		&c.ID, &c.TenantID, &c.Name, &c.EmbeddingModel, &c.EmbeddingDim,
		&c.ChunkSize, &c.ChunkOverlap, &c.MarkdownAware, &c.MaxChunkBytes, &c.ForgetPolicy, &c.CreatedAt,
	)
	return c, mapPGError(err)
}

// UpdateCollectionForgetPolicy replaces the forget_policy on a collection.
// Pass nil/empty to clear the policy (no calendar expiry).
func (s *Store) UpdateCollectionForgetPolicy(ctx context.Context, tenantID uuid.UUID, name string, fp json.RawMessage) (*Collection, error) {
	if err := ValidateForgetPolicy(fp); err != nil {
		return nil, err
	}
	if len(fp) == 0 {
		fp = nil
	}
	c := &Collection{}
	err := s.Pool.QueryRow(ctx, `
		UPDATE collections SET forget_policy = $3
		WHERE tenant_id = $1 AND name = $2
		RETURNING `+collectionCols+`
	`, tenantID, name, fp).Scan(
		&c.ID, &c.TenantID, &c.Name, &c.EmbeddingModel, &c.EmbeddingDim,
		&c.ChunkSize, &c.ChunkOverlap, &c.MarkdownAware, &c.MaxChunkBytes, &c.ForgetPolicy, &c.CreatedAt,
	)
	return c, mapPGError(err)
}

func (s *Store) ListCollections(ctx context.Context, tenantID uuid.UUID) ([]*Collection, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT `+collectionCols+` FROM collections WHERE tenant_id = $1 ORDER BY name
	`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Collection
	for rows.Next() {
		c := &Collection{}
		if err := scanCollection(c, rows.Scan); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) DeleteCollection(ctx context.Context, tenantID, id uuid.UUID) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM collections WHERE tenant_id = $1 AND id = $2`, tenantID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteCollectionByID hard-deletes a collection regardless of its tenant. Used
// to purge orphan collections whose tenant is soft-deleted; the FK cascade
// removes documents, versions, chunks and embeddings.
func (s *Store) DeleteCollectionByID(ctx context.Context, id uuid.UUID) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM collections WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListOrphanCollections returns collections whose owning tenant has been
// soft-deleted. These are invisible to every tenant-scoped listing, so they are
// surfaced separately for cleanup (purge the collection or restore the tenant).
func (s *Store) ListOrphanCollections(ctx context.Context) ([]*OrphanCollection, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT c.id, c.tenant_id, c.name, c.embedding_model, c.embedding_dim,
		       c.chunk_size, c.chunk_overlap, c.markdown_aware, c.max_chunk_bytes,
		       c.forget_policy, c.created_at,
		       t.name, t.deleted_at
		FROM collections c
		JOIN tenants t ON t.id = c.tenant_id
		WHERE t.deleted_at IS NOT NULL
		ORDER BY t.deleted_at DESC, c.name
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*OrphanCollection
	for rows.Next() {
		oc := &OrphanCollection{}
		c := &oc.Collection
		if err := rows.Scan(
			&c.ID, &c.TenantID, &c.Name, &c.EmbeddingModel, &c.EmbeddingDim,
			&c.ChunkSize, &c.ChunkOverlap, &c.MarkdownAware, &c.MaxChunkBytes, &c.ForgetPolicy, &c.CreatedAt,
			&oc.TenantName, &oc.TenantDeletedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, oc)
	}
	return out, rows.Err()
}
