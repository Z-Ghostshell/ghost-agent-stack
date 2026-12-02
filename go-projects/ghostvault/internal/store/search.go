package store

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/format"
)

type SearchHit struct {
	ChunkID      uuid.UUID
	VersionID    uuid.UUID
	DocumentID   uuid.UUID
	CollectionID uuid.UUID
	Path         string
	Ord          int
	Text         string
	Score        float64
	MimeType     string
}

type SearchFilter struct {
	TenantID      uuid.UUID
	CollectionIDs []uuid.UUID
	PathPrefix    string
	K             int
}

// activeDocFilter is the standard predicate excluding soft-deleted and
// calendar-expired documents from search hits.
const activeDocFilter = ` AND dv.deleted_at IS NULL AND d.deleted_at IS NULL AND (d.expires_at IS NULL OR d.expires_at > now())`

const nonEncryptedFilter = ` AND COALESCE(dv.is_encrypted, false) = false`

func embeddableOnlyFilter() string {
	formats := format.NonEmbeddableFormatStrings()
	if len(formats) == 0 {
		return ""
	}
	quoted := make([]string, len(formats))
	for i, f := range formats {
		quoted[i] = "'" + f + "'"
	}
	return " AND dv.content_format NOT IN (" + strings.Join(quoted, ",") + ")"
}

func (s *Store) SearchDense(ctx context.Context, f SearchFilter, embedding []float32) ([]SearchHit, error) {
	args := []any{f.TenantID, vectorLiteral(embedding), f.K}
	q := `
		SELECT c.id, c.version_id, dv.document_id, c.collection_id, d.path, c.ord, c.text, dv.mime_type,
			1 - (ce.embedding <=> $2) AS score
		FROM chunk_embeddings ce
		JOIN chunks c ON c.id = ce.chunk_id
		JOIN document_versions dv ON dv.id = c.version_id
		JOIN documents d ON d.id = dv.document_id
		WHERE c.tenant_id = $1` + activeDocFilter + embeddableOnlyFilter() + nonEncryptedFilter + `
	`
	if len(f.CollectionIDs) > 0 {
		q += " AND c.collection_id = ANY($4)"
		args = append(args, f.CollectionIDs)
	}
	if f.PathPrefix != "" {
		q += " AND d.path LIKE $" + itoa(len(args)+1)
		args = append(args, f.PathPrefix+"%")
	}
	q += " ORDER BY ce.embedding <=> $2 LIMIT $3"
	return s.runHits(ctx, q, args)
}

func (s *Store) SearchLexical(ctx context.Context, f SearchFilter, query string) ([]SearchHit, error) {
	args := []any{f.TenantID, query, f.K}
	q := `
		SELECT c.id, c.version_id, dv.document_id, c.collection_id, d.path, c.ord, c.text, dv.mime_type,
			ts_rank_cd(c.search_tsv, plainto_tsquery('english', $2)) AS score
		FROM chunks c
		JOIN document_versions dv ON dv.id = c.version_id
		JOIN documents d ON d.id = dv.document_id
		WHERE c.tenant_id = $1` + activeDocFilter + embeddableOnlyFilter() + nonEncryptedFilter + `
		  AND c.search_tsv @@ plainto_tsquery('english', $2)
	`
	if len(f.CollectionIDs) > 0 {
		q += " AND c.collection_id = ANY($4)"
		args = append(args, f.CollectionIDs)
	}
	if f.PathPrefix != "" {
		q += " AND d.path LIKE $" + itoa(len(args)+1)
		args = append(args, f.PathPrefix+"%")
	}
	q += " ORDER BY score DESC LIMIT $3"
	return s.runHits(ctx, q, args)
}

func (s *Store) SearchTrigram(ctx context.Context, f SearchFilter, query string) ([]SearchHit, error) {
	args := []any{f.TenantID, query, f.K}
	q := `
		SELECT c.id, c.version_id, dv.document_id, c.collection_id, d.path, c.ord, c.text, dv.mime_type,
			similarity(c.text, $2) AS score
		FROM chunks c
		JOIN document_versions dv ON dv.id = c.version_id
		JOIN documents d ON d.id = dv.document_id
		WHERE c.tenant_id = $1` + activeDocFilter + nonEncryptedFilter + `
		  AND c.text % $2
	`
	if len(f.CollectionIDs) > 0 {
		q += " AND c.collection_id = ANY($4)"
		args = append(args, f.CollectionIDs)
	}
	if f.PathPrefix != "" {
		q += " AND d.path LIKE $" + itoa(len(args)+1)
		args = append(args, f.PathPrefix+"%")
	}
	q += " ORDER BY similarity(c.text, $2) DESC LIMIT $3"
	return s.runHits(ctx, q, args)
}

func (s *Store) SearchExact(ctx context.Context, f SearchFilter, needle string) ([]SearchHit, error) {
	args := []any{f.TenantID, needle, f.K}
	q := `
		SELECT c.id, c.version_id, dv.document_id, c.collection_id, d.path, c.ord, c.text, dv.mime_type,
			1.0 AS score
		FROM chunks c
		JOIN document_versions dv ON dv.id = c.version_id
		JOIN documents d ON d.id = dv.document_id
		WHERE c.tenant_id = $1` + activeDocFilter + nonEncryptedFilter + `
		  AND c.text ILIKE '%' || $2 || '%'
	`
	if len(f.CollectionIDs) > 0 {
		q += " AND c.collection_id = ANY($4)"
		args = append(args, f.CollectionIDs)
	}
	if f.PathPrefix != "" {
		q += " AND d.path LIKE $" + itoa(len(args)+1)
		args = append(args, f.PathPrefix+"%")
	}
	q += " ORDER BY d.path, c.ord LIMIT $3"
	return s.runHits(ctx, q, args)
}

func (s *Store) runHits(ctx context.Context, q string, args []any) ([]SearchHit, error) {
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SearchHit
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.ChunkID, &h.VersionID, &h.DocumentID, &h.CollectionID, &h.Path, &h.Ord, &h.Text, &h.MimeType, &h.Score); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func TrimQuery(q string) string {
	return strings.TrimSpace(q)
}
