package memory

import (
	"context"
	"strings"
	"sync/atomic"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

// PGProvider wraps a store.MemoryStore to satisfy the Provider interface.
// It maintains a monotonic turn counter per agent.
type PGProvider struct {
	agentID     string
	ms          store.MemoryStore
	tokenBudget int
	turnCounter atomic.Int64
}

// NewPGProvider creates a PG-backed memory provider.
// tokenBudget controls how many tokens of memory are retrieved (0 = unlimited).
func NewPGProvider(agentID string, ms store.MemoryStore, tokenBudget int) *PGProvider {
	p := &PGProvider{
		agentID:     agentID,
		ms:          ms,
		tokenBudget: tokenBudget,
	}
	// Seed the turn counter from current max — best-effort.
	ctx := context.Background()
	if mems, err := ms.Retrieve(ctx, agentID, 0); err == nil && len(mems) > 0 {
		p.turnCounter.Store(int64(mems[len(mems)-1].TurnNumber))
	}
	return p
}

func (p *PGProvider) Save(summary string, source Source) error {
	turn := int(p.turnCounter.Add(1))
	est := estimateTokens(summary)
	return p.ms.Save(context.Background(), p.agentID, summary, turn, est, source)
}

func (p *PGProvider) Retrieve() (string, error) {
	mems, err := p.ms.Retrieve(context.Background(), p.agentID, p.tokenBudget)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, m := range mems {
		parts = append(parts, m.Content)
	}
	return strings.Join(parts, "\n---\n\n"), nil
}

// TotalBytes returns an approximation: 4 bytes per estimated token.
func (p *PGProvider) TotalBytes() (int64, error) {
	total, err := p.ms.TotalTokens(context.Background(), p.agentID)
	if err != nil {
		return 0, err
	}
	return int64(total) * 4, nil
}

func (p *PGProvider) Consolidate(consolidated string, keepRecent int) error {
	return p.ms.Consolidate(context.Background(), p.agentID, consolidated, keepRecent)
}

// estimateTokens gives a rough token count (1 token per ~4 chars).
func estimateTokens(s string) int {
	n := len(s) / 4
	if n == 0 && len(s) > 0 {
		n = 1
	}
	return n
}
