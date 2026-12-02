package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

type ChunkInsert struct {
	Ord       int
	Text      string
	Embedding []float32
}

type ChunkTextInsert struct {
	Ord  int
	Text string
}

func (s *Store) DeleteChunksForVersion(ctx context.Context, versionID uuid.UUID) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM chunks WHERE version_id = $1`, versionID)
	return err
}

func (s *Store) DeleteAllChunksForDocument(ctx context.Context, documentID uuid.UUID) error {
	_, err := s.Pool.Exec(ctx, `
		DELETE FROM chunks c
		USING document_versions dv
		WHERE c.version_id = dv.id AND dv.document_id = $1
	`, documentID)
	return err
}

func (s *Store) InsertChunks(ctx context.Context, tenantID, collectionID, versionID uuid.UUID, model string, chunks []ChunkInsert) error {
	if len(chunks) == 0 {
		return nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, c := range chunks {
		var chunkID uuid.UUID
		err := tx.QueryRow(ctx, `
			INSERT INTO chunks (version_id, tenant_id, collection_id, ord, text, search_tsv)
			VALUES ($1, $2, $3, $4, $5, to_tsvector('english', $5))
			RETURNING id
		`, versionID, tenantID, collectionID, c.Ord, c.Text).Scan(&chunkID)
		if err != nil {
			return fmt.Errorf("insert chunk %d: %w", c.Ord, err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO chunk_embeddings (chunk_id, tenant_id, model, embedding)
			VALUES ($1, $2, $3, $4)
		`, chunkID, tenantID, model, vectorLiteral(c.Embedding)); err != nil {
			return fmt.Errorf("insert embedding %d: %w", c.Ord, err)
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) InsertChunksTextOnly(ctx context.Context, tenantID, collectionID, versionID uuid.UUID, chunks []ChunkTextInsert) error {
	if len(chunks) == 0 {
		return nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, c := range chunks {
		if _, err := tx.Exec(ctx, `
			INSERT INTO chunks (version_id, tenant_id, collection_id, ord, text, search_tsv)
			VALUES ($1, $2, $3, $4, $5, to_tsvector('english', $5))
		`, versionID, tenantID, collectionID, c.Ord, c.Text); err != nil {
			return fmt.Errorf("insert chunk %d: %w", c.Ord, err)
		}
	}
	return tx.Commit(ctx)
}

func vectorLiteral(v []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, f := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%f", f)
	}
	b.WriteByte(']')
	return b.String()
}

func (s *Store) GetChunksForVersion(ctx context.Context, versionID uuid.UUID) ([]Chunk, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, version_id, tenant_id, collection_id, ord, text
		FROM chunks WHERE version_id = $1 ORDER BY ord
	`, versionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chunk
	for rows.Next() {
		var c Chunk
		if err := rows.Scan(&c.ID, &c.VersionID, &c.TenantID, &c.CollectionID, &c.Ord, &c.Text); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
