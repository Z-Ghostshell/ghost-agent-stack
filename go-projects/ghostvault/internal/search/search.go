package search

import (
	"context"
	"errors"
	"sort"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/embed"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

type Mode string

const (
	ModeHybrid  Mode = "hybrid"
	ModeDense   Mode = "dense"
	ModeLexical Mode = "lexical"
	ModeGrep    Mode = "grep"
	ModeExact   Mode = "exact"
)

type Request struct {
	TenantID    uuid.UUID
	Collections []uuid.UUID
	Query       string
	Mode        Mode
	K           int
	PathPrefix  string
	// EmbedModel overrides cluster default for dense/hybrid query embedding (e.g. single-collection search).
	EmbedModel string
}

type Service struct {
	Store    *store.Store
	Embed    embed.Provider
	Cfg      config.SearchConfig
	EmbedCfg config.EmbeddingConfig
}

func New(st *store.Store, e embed.Provider, sc config.SearchConfig, ec config.EmbeddingConfig) *Service {
	return &Service{Store: st, Embed: e, Cfg: sc, EmbedCfg: ec}
}

func (s *Service) Search(ctx context.Context, req Request) ([]store.SearchHit, error) {
	if req.Query == "" {
		return nil, errors.New("query is required")
	}
	if req.K <= 0 {
		req.K = s.Cfg.DefaultK
	}
	if req.K > s.Cfg.MaxK {
		req.K = s.Cfg.MaxK
	}
	mode := req.Mode
	if mode == "" {
		mode = ModeHybrid
	}
	filter := store.SearchFilter{
		TenantID:      req.TenantID,
		CollectionIDs: req.Collections,
		PathPrefix:    req.PathPrefix,
		K:             req.K,
	}

	switch mode {
	case ModeLexical:
		return s.Store.SearchLexical(ctx, filter, req.Query)
	case ModeGrep:
		return s.Store.SearchTrigram(ctx, filter, req.Query)
	case ModeExact:
		return s.Store.SearchExact(ctx, filter, req.Query)
	case ModeDense:
		emb, err := s.embedQuery(ctx, req.Query, req.EmbedModel)
		if err != nil {
			return nil, err
		}
		return s.Store.SearchDense(ctx, filter, emb)
	case ModeHybrid:
		fallthrough
	default:
		return s.hybrid(ctx, filter, req.Query, req.EmbedModel)
	}
}

func (s *Service) embedQuery(ctx context.Context, q, model string) ([]float32, error) {
	if s.Embed == nil {
		return nil, errors.New("embedding provider not configured")
	}
	if model == "" {
		model = s.EmbedCfg.Model
	}
	out, err := s.Embed.Embed(ctx, model, []string{q})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("empty embedding")
	}
	return out[0], nil
}

func (s *Service) hybrid(ctx context.Context, filter store.SearchFilter, query, embedModel string) ([]store.SearchHit, error) {
	wantK := filter.K
	filter.K = wantK * 2
	if filter.K < 20 {
		filter.K = 20
	}

	dense, lex := []store.SearchHit{}, []store.SearchHit{}
	emb, err := s.embedQuery(ctx, query, embedModel)
	if err == nil {
		if d, derr := s.Store.SearchDense(ctx, filter, emb); derr == nil {
			dense = d
		}
	}
	if l, lerr := s.Store.SearchLexical(ctx, filter, query); lerr == nil {
		lex = l
	}

	fused := reciprocalRankFusion(dense, lex, s.Cfg.HybridWeights.Dense, s.Cfg.HybridWeights.Lexical, 60)
	if len(fused) > wantK {
		fused = fused[:wantK]
	}
	return fused, nil
}

func reciprocalRankFusion(dense, lex []store.SearchHit, wDense, wLex float64, kRRF float64) []store.SearchHit {
	type entry struct {
		hit   store.SearchHit
		score float64
	}
	merged := map[uuid.UUID]*entry{}

	for i, h := range dense {
		key := h.ChunkID
		s := wDense / (kRRF + float64(i+1))
		if cur, ok := merged[key]; ok {
			cur.score += s
		} else {
			h.Score = s
			merged[key] = &entry{hit: h, score: s}
		}
	}
	for i, h := range lex {
		key := h.ChunkID
		s := wLex / (kRRF + float64(i+1))
		if cur, ok := merged[key]; ok {
			cur.score += s
		} else {
			h.Score = s
			merged[key] = &entry{hit: h, score: s}
		}
	}
	out := make([]store.SearchHit, 0, len(merged))
	for _, e := range merged {
		e.hit.Score = e.score
		out = append(out, e.hit)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}
