package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/search"
)

type searchReq struct {
	Collections []string `json:"collections,omitempty"`
	Query       string   `json:"query"`
	Mode        string   `json:"mode,omitempty"`
	K           int      `json:"k,omitempty"`
	PathPrefix  string   `json:"path_prefix,omitempty"`
	Return      string   `json:"return,omitempty"`
}

type searchHitOut struct {
	ChunkID      uuid.UUID `json:"chunk_id"`
	VersionID    uuid.UUID `json:"version_id"`
	DocumentID   uuid.UUID `json:"document_id"`
	CollectionID uuid.UUID `json:"collection_id"`
	Collection   string    `json:"collection"`
	Path         string    `json:"path"`
	Ord          int       `json:"ord"`
	Score        float64   `json:"score"`
	Snippet      string    `json:"snippet,omitempty"`
	Text         string    `json:"text,omitempty"`
	MimeType     string    `json:"mime_type,omitempty"`
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	var req searchReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	tid := tenantIDFrom(r)
	colIDs, nameByID, err := s.resolveCollections(r, tid, req.Collections)
	if err != nil {
		writeErr(w, err)
		return
	}
	sreq := search.Request{
		TenantID:    tid,
		Collections: colIDs,
		Query:       req.Query,
		Mode:        search.Mode(req.Mode),
		K:           req.K,
		PathPrefix:  req.PathPrefix,
	}
	if len(colIDs) == 1 {
		if col, err := s.Store.GetCollection(r.Context(), tid, colIDs[0]); err == nil {
			sreq.EmbedModel = col.EmbeddingModel
		}
	}
	hits, err := s.Search.Search(r.Context(), sreq)
	if err != nil {
		writeErr(w, err)
		return
	}

	out := make([]searchHitOut, 0, len(hits))
	for _, h := range hits {
		o := searchHitOut{
			ChunkID:      h.ChunkID,
			VersionID:    h.VersionID,
			DocumentID:   h.DocumentID,
			CollectionID: h.CollectionID,
			Collection:   s.collectionName(r.Context(), tid, h.CollectionID, nameByID),
			Path:         h.Path,
			Ord:          h.Ord,
			Score:        h.Score,
			Snippet:      snippet(h.Text, 240),
			MimeType:     h.MimeType,
		}
		if req.Return == "full" {
			o.Text = h.Text
		}
		out = append(out, o)
	}
	writeJSON(w, http.StatusOK, map[string]any{"hits": out})
}

// resolveCollections maps request collection names to IDs and returns a
// name-by-id cache so search hits can stamp the human-readable collection
// without an extra round-trip per hit when the request already named them.
func (s *Server) resolveCollections(r *http.Request, tenantID uuid.UUID, names []string) ([]uuid.UUID, map[uuid.UUID]string, error) {
	if len(names) == 0 {
		return nil, map[uuid.UUID]string{}, nil
	}
	ids := make([]uuid.UUID, 0, len(names))
	nameByID := make(map[uuid.UUID]string, len(names))
	for _, n := range names {
		c, err := s.Store.GetCollectionByName(r.Context(), tenantID, n)
		if err != nil {
			return nil, nil, err
		}
		ids = append(ids, c.ID)
		nameByID[c.ID] = c.Name
	}
	return ids, nameByID, nil
}

// collectionName returns the collection name for a hit. Prefers the cache
// built from the request's collections list; falls back to a store lookup
// (needed when the request omitted collections and searched the whole tenant).
func (s *Server) collectionName(ctx context.Context, tenantID, collectionID uuid.UUID, cache map[uuid.UUID]string) string {
	if name, ok := cache[collectionID]; ok && name != "" {
		return name
	}
	if collectionID == uuid.Nil {
		return ""
	}
	col, err := s.Store.GetCollection(ctx, tenantID, collectionID)
	if err != nil {
		return ""
	}
	cache[collectionID] = col.Name
	return col.Name
}

func snippet(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return text[:n] + "…"
}
