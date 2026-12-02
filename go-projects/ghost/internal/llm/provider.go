package llm

import (
	"context"
	"fmt"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// Provider is the pluggable interface all LLM backends must implement.
type Provider interface {
	Name() string
	Chat(ctx context.Context, req *types.ChatRequest) (*types.ChatResponse, error)
	StreamChat(ctx context.Context, req *types.ChatRequest) (<-chan types.ChatChunk, error)
}

// Registry manages available LLM providers.
type Registry struct {
	providers map[string]Provider
}

func NewRegistry() *Registry {
	return &Registry{providers: make(map[string]Provider)}
}

func (r *Registry) Register(p Provider) {
	r.providers[p.Name()] = p
}

func (r *Registry) Get(name string) (Provider, error) {
	p, ok := r.providers[name]
	if !ok {
		return nil, fmt.Errorf("llm: unknown provider %q", name)
	}
	return p, nil
}
