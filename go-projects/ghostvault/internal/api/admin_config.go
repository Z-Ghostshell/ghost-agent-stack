package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type adminConfigOut struct {
	Embedding struct {
		BaseURL    string `json:"base_url"`
		APIKeySet  bool   `json:"api_key_set"`
		Model      string `json:"model"`
		Dim        int    `json:"dim"`
		Configured bool   `json:"configured"`
	} `json:"embedding"`
	Chunker struct {
		Size          int  `json:"size"`
		Overlap       int  `json:"overlap"`
		MarkdownAware bool `json:"markdown_aware"`
		MaxChunkBytes int  `json:"max_chunk_bytes"`
	} `json:"chunker"`
}

func (s *Server) handleAdminGetConfig(w http.ResponseWriter, r *http.Request) {
	cc, err := s.Store.GetClusterConfig(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	var out adminConfigOut
	out.Embedding.BaseURL = cc.EmbeddingBaseURL
	out.Embedding.APIKeySet = cc.EmbeddingAPIKey != ""
	out.Embedding.Model = cc.EmbeddingModel
	out.Embedding.Dim = cc.EmbeddingDim
	out.Embedding.Configured = cc.EmbeddingAPIKey != "" && cc.EmbeddingBaseURL != ""
	out.Chunker.Size = s.Cfg.Chunker.Size
	out.Chunker.Overlap = s.Cfg.Chunker.Overlap
	out.Chunker.MarkdownAware = s.Cfg.Chunker.MarkdownAware
	out.Chunker.MaxChunkBytes = s.Cfg.Chunker.MaxChunkBytes
	writeJSON(w, http.StatusOK, out)
}

type patchAdminConfigReq struct {
	EmbeddingBaseURL *string `json:"embedding_base_url,omitempty"`
	EmbeddingAPIKey  *string `json:"embedding_api_key,omitempty"`
	EmbeddingModel   *string `json:"embedding_model,omitempty"`
	EmbeddingDim     *int    `json:"embedding_dim,omitempty"`
}

func (s *Server) handleAdminPatchConfig(w http.ResponseWriter, r *http.Request) {
	var req patchAdminConfigReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeProblem(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	cc, err := s.Store.GetClusterConfig(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	if req.EmbeddingBaseURL != nil {
		cc.EmbeddingBaseURL = strings.TrimRight(strings.TrimSpace(*req.EmbeddingBaseURL), "/")
	}
	if req.EmbeddingAPIKey != nil {
		cc.EmbeddingAPIKey = strings.TrimSpace(*req.EmbeddingAPIKey)
	}
	if req.EmbeddingModel != nil {
		cc.EmbeddingModel = strings.TrimSpace(*req.EmbeddingModel)
	}
	if req.EmbeddingDim != nil && *req.EmbeddingDim > 0 {
		cc.EmbeddingDim = *req.EmbeddingDim
	}
	if cc.EmbeddingModel == "" {
		cc.EmbeddingModel = s.Cfg.Embedding.Model
	}
	if cc.EmbeddingDim <= 0 {
		cc.EmbeddingDim = s.Cfg.Embedding.Dim
	}
	if err := s.Store.UpsertClusterConfig(r.Context(), *cc); err != nil {
		writeErr(w, err)
		return
	}
	s.applyClusterEmbedding(cc)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) applyClusterEmbedding(cc *store.ClusterConfig) {
	if s.EmbedRuntime == nil {
		return
	}
	s.EmbedRuntime.Update(cc.EmbeddingBaseURL, cc.EmbeddingAPIKey, cc.EmbeddingModel, cc.EmbeddingDim)
	s.Cfg.OpenAIBaseURL = cc.EmbeddingBaseURL
	s.Cfg.OpenAIAPIKey = cc.EmbeddingAPIKey
	s.Cfg.Embedding.Model = cc.EmbeddingModel
	s.Cfg.Embedding.Dim = cc.EmbeddingDim
	if s.Index != nil {
		s.Index.EmbedCfg = s.Cfg.Embedding
	}
	if s.Search != nil {
		s.Search.EmbedCfg = s.Cfg.Embedding
	}
}
