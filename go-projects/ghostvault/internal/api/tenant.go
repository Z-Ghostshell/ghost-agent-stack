package api

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/auth"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type createUserReq struct {
	Handle string `json:"handle"`
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req createUserReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if req.Handle == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "handle is required")
		return
	}
	tid := tenantIDFrom(r)
	u, err := s.Store.CreateUser(r.Context(), tid, req.Handle)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	users, err := s.Store.ListUsers(r.Context(), tid)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]map[string]any, 0, len(users))
	for _, u := range users {
		caps, _ := s.Store.GetGrants(r.Context(), tid, u.ID)
		out = append(out, map[string]any{"user": u, "grants": caps})
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	uid, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.Store.DeleteUser(r.Context(), tid, uid); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type grantsReq struct {
	Capabilities []string `json:"capabilities"`
}

func (s *Server) handlePutGrants(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	uid, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	var req grantsReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	caps := make([]string, 0, len(req.Capabilities))
	for _, c := range req.Capabilities {
		switch auth.Capability(c) {
		case auth.CapRead, auth.CapWrite, auth.CapAdmin:
			caps = append(caps, c)
		default:
			writeProblem(w, http.StatusBadRequest, "bad_capability", c)
			return
		}
	}
	if err := s.Store.SetGrants(r.Context(), tid, uid, caps); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"capabilities": req.Capabilities})
}

type mintKeyResp struct {
	APIKey string    `json:"api_key"`
	KeyID  uuid.UUID `json:"key_id"`
	Prefix string    `json:"prefix"`
}

func (s *Server) handleMintKey(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	uid, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if _, err := s.Store.GetUser(r.Context(), tid, uid); err != nil {
		writeErr(w, err)
		return
	}
	token, prefix, hash, err := auth.MintKey()
	if err != nil {
		writeErr(w, err)
		return
	}
	key, err := s.Store.CreateAPIKey(r.Context(), tid, uid, prefix, hash)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, mintKeyResp{APIKey: token, KeyID: key.ID, Prefix: prefix})
}

func (s *Server) handleListKeys(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	uid, err := uuid.Parse(chi.URLParam(r, "userID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	keys, err := s.Store.ListAPIKeys(r.Context(), tid, uid)
	if err != nil {
		writeErr(w, err)
		return
	}
	type keyOut struct {
		ID         uuid.UUID `json:"id"`
		Prefix     string    `json:"prefix"`
		LastUsedAt any       `json:"last_used_at,omitempty"`
		RevokedAt  any       `json:"revoked_at,omitempty"`
		CreatedAt  any       `json:"created_at"`
	}
	out := make([]keyOut, 0, len(keys))
	for _, k := range keys {
		out = append(out, keyOut{ID: k.ID, Prefix: k.Prefix, LastUsedAt: k.LastUsedAt, RevokedAt: k.RevokedAt, CreatedAt: k.CreatedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": out})
}

func (s *Server) handleRevokeKey(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	kid, err := uuid.Parse(chi.URLParam(r, "keyID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.Store.RevokeAPIKey(r.Context(), tid, kid); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type createCollectionReq struct {
	Name           string          `json:"name"`
	EmbeddingModel string          `json:"embedding_model,omitempty"`
	ChunkSize      int             `json:"chunk_size,omitempty"`
	ChunkOverlap   int             `json:"chunk_overlap,omitempty"`
	MarkdownAware  *bool           `json:"markdown_aware,omitempty"`
	ForgetPolicy   json.RawMessage `json:"forget_policy,omitempty"`
}

func (s *Server) handleCreateCollection(w http.ResponseWriter, r *http.Request) {
	var req createCollectionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if req.Name == "" {
		writeProblem(w, http.StatusBadRequest, "bad_request", "name is required")
		return
	}
	tid := tenantIDFrom(r)

	cc, err := s.Store.GetClusterConfig(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	in := store.CreateCollectionInput{
		Name:           req.Name,
		EmbeddingModel: req.EmbeddingModel,
		EmbeddingDim:   cc.EmbeddingDim,
		ChunkSize:      req.ChunkSize,
		ChunkOverlap:   req.ChunkOverlap,
		MarkdownAware:  s.Cfg.Chunker.MarkdownAware,
		MaxChunkBytes:  s.Cfg.Chunker.MaxChunkBytes,
		ForgetPolicy:   req.ForgetPolicy,
	}
	if in.EmbeddingModel == "" {
		in.EmbeddingModel = cc.EmbeddingModel
	}
	if in.EmbeddingModel == "" {
		in.EmbeddingModel = s.Cfg.Embedding.Model
	}
	if in.EmbeddingDim <= 0 {
		in.EmbeddingDim = s.Cfg.Embedding.Dim
	}
	if in.ChunkSize <= 0 {
		in.ChunkSize = s.Cfg.Chunker.Size
	}
	if in.ChunkOverlap <= 0 && in.ChunkSize > 0 {
		in.ChunkOverlap = s.Cfg.Chunker.Overlap
	}
	if req.MarkdownAware != nil {
		in.MarkdownAware = *req.MarkdownAware
	}
	if in.MaxChunkBytes <= 0 {
		in.MaxChunkBytes = s.Cfg.Chunker.MaxChunkBytes
	}

	c, err := s.Store.CreateCollection(r.Context(), tid, in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) handleListCollections(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	cs, err := s.Store.ListCollections(r.Context(), tid)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"collections": cs})
}

func (s *Server) handleCollectionStats(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	cid, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	c, err := s.Store.GetCollection(r.Context(), tid, cid)
	if err != nil {
		writeErr(w, err)
		return
	}
	st, err := s.Store.CollectionStats(r.Context(), tid, cid)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"collection": c, "usage": st})
}

func (s *Server) handleListFailedVersions(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	cid, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if _, err := s.Store.GetCollection(r.Context(), tid, cid); err != nil {
		writeErr(w, err)
		return
	}
	rows, err := s.Store.ListFailedCurrentVersions(r.Context(), tid, cid, 500)
	if err != nil {
		writeErr(w, err)
		return
	}
	if rows == nil {
		rows = []*store.FailedVersionRow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"failed": rows})
}

func (s *Server) handleDeleteCollection(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	cid, err := uuid.Parse(chi.URLParam(r, "collectionID"))
	if err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.Store.DeleteCollection(r.Context(), tid, cid); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	st, err := s.Store.Stats(r.Context(), tid)
	if err != nil {
		writeErr(w, err)
		return
	}
	t, _ := s.Store.GetTenant(r.Context(), tid)
	writeJSON(w, http.StatusOK, map[string]any{"tenant": t, "usage": st})
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	tid := tenantIDFrom(r)
	status := r.URL.Query().Get("status")
	jobs, err := s.Store.ListJobs(r.Context(), tid, status, 100)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}
