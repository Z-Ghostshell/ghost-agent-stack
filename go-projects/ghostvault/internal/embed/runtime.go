package embed

import (
	"context"
	"errors"
	"sync"
)

// Runtime is a mutex-protected embedding client updated at runtime (admin config API).
type Runtime struct {
	mu sync.RWMutex
	p  Provider
}

func NewRuntime(p Provider) *Runtime {
	return &Runtime{p: p}
}

func (r *Runtime) Embed(ctx context.Context, model string, inputs []string) ([][]float32, error) {
	r.mu.RLock()
	p := r.p
	r.mu.RUnlock()
	if p == nil {
		return nil, errors.New("embedding provider not configured")
	}
	return p.Embed(ctx, model, inputs)
}

func (r *Runtime) Dim() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.p == nil {
		return 0
	}
	return r.p.Dim()
}

func (r *Runtime) Update(baseURL, apiKey, defaultModel string, dim int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.p = NewOpenAI(baseURL, apiKey, defaultModel, dim)
}

func (r *Runtime) Snapshot() (baseURL, defaultModel string, dim int, apiKeySet bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.p.(*OpenAIClient)
	if !ok || c == nil {
		return "", "", 0, false
	}
	return c.BaseURL, c.Model, c.Dimens, c.APIKey != ""
}
