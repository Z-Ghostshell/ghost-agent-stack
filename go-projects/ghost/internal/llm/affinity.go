package llm

import (
	"context"
	"net/http"
)

// HeaderRouteAffinity is sent to llm-router for consistent hashing across provider accounts.
// The value is an opaque session key chosen by the caller (e.g. agent_id:task_id).
const HeaderRouteAffinity = "X-Route-Affinity"

type affinityCtxKey struct{}

// WithRouteAffinity attaches an opaque session key to ctx for outbound HTTP to the LLM router.
func WithRouteAffinity(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, affinityCtxKey{}, key)
}

// RouteAffinityFrom returns the session key from ctx, or "".
func RouteAffinityFrom(ctx context.Context) string {
	if v, ok := ctx.Value(affinityCtxKey{}).(string); ok {
		return v
	}
	return ""
}

func applyRouteAffinityHeader(ctx context.Context, h http.Header) {
	if ak := RouteAffinityFrom(ctx); ak != "" {
		h.Set(HeaderRouteAffinity, ak)
	}
}
