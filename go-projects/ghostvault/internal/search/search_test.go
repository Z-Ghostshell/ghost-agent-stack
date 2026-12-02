package search

import (
	"testing"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"
)

func TestRRFFusion(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()

	dense := []store.SearchHit{
		{ChunkID: a, Score: 0.9}, // rank 1
		{ChunkID: b, Score: 0.8}, // rank 2
	}
	lex := []store.SearchHit{
		{ChunkID: c, Score: 0.7}, // rank 1
		{ChunkID: a, Score: 0.6}, // rank 2 — appears in both
	}

	fused := reciprocalRankFusion(dense, lex, 0.6, 0.4, 60)
	if len(fused) != 3 {
		t.Fatalf("expected 3 unique hits, got %d", len(fused))
	}
	if fused[0].ChunkID != a {
		t.Fatalf("expected a (in both lists) to top, got %v", fused[0].ChunkID)
	}
}
