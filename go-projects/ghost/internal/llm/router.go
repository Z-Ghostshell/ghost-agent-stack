package llm

import (
	"os"
	"strings"
)

// RouterBaseURL returns the llm-router origin (LLM_ROUTER_BASE_URL) with any
// trailing slash removed. Empty when unset. When a provider has no individual base URL,
// callers derive the provider's endpoint by appending its native subpath to this origin.
func RouterBaseURL() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("LLM_ROUTER_BASE_URL")), "/")
}

// RouterAPIKey returns the shared llm-router inbound key (LLM_ROUTER_API_KEY).
// Empty when unset. Used as the fallback credential for any provider whose individual
// API key is empty.
func RouterAPIKey() string {
	return strings.TrimSpace(os.Getenv("LLM_ROUTER_API_KEY"))
}
