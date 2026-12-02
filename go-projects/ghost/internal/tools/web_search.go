package tools

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// WebSearchTool searches the public web and returns a ranked list of results the
// agent can then read with tool.web_read.
//
// This is a direct-Go HTTP tool, not a sandboxed one: the worlds that need web
// research (world5-Ghostline) deliberately grant no shell or sandbox surface, so
// anything routed through sandbox.Runner would register as an unavailable stub.
//
// Contrast with tool.google_search, which returns a model-written summary with
// expiring redirect URLs. This tool returns citable source URLs instead, which is
// what research needs.
type WebSearchTool struct {
	provider webSearchProvider
}

func NewWebSearchTool() *WebSearchTool {
	return &WebSearchTool{provider: newWebSearchProvider()}
}

// NewWebSearchToolSerpAPI builds a SerpAPI-backed tool against an explicit base URL
// and key. Exported as a test seam (the provider interface is unexported, so an
// external test package cannot supply its own).
func NewWebSearchToolSerpAPI(apiBase, apiKey string) *WebSearchTool {
	return &WebSearchTool{provider: newSerpAPIProvider(apiBase, apiKey)}
}

// NewWebSearchToolGemini builds a grounding-backed tool against an explicit base URL
// and key. Test seam; see NewWebSearchToolSerpAPI.
func NewWebSearchToolGemini(apiBase, apiKey string) *WebSearchTool {
	return &WebSearchTool{provider: newGeminiGroundingProvider(apiBase, apiKey, false)}
}

func (t *WebSearchTool) Name() string { return "tool.web_search" }

// ActionCost is 3: one paid upstream call per invocation. Above tool.fetch (2)
// because money leaves the building, below tool.google_search (5) because the
// SerpAPI path runs no LLM generation.
func (t *WebSearchTool) ActionCost() int { return 3 }

func (t *WebSearchTool) Description() string {
	return "Search the public web and return a ranked list of results (title, URL, snippet). " +
		"Use this to FIND sources: current prices, product specs, quantities, dates, company " +
		"facts, documentation. Snippets are for ranking only — they are truncated and often " +
		"stale, so follow up with tool.web_read on the 1-3 most promising URLs before you " +
		"state a fact or a number as true."
}

func (t *WebSearchTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type": "string",
					"description": "The search query, in natural language or keywords, exactly as you " +
						"would type it into Google. Include a year or 'latest' when recency matters, " +
						"and a currency or region when asking about price.",
				},
				"num_results": map[string]any{
					"type": "integer",
					"description": "How many results to return, 1-10. Default 6. Raise it only when the " +
						"topic is broad or a first pass looked thin.",
					"minimum": 1,
					"maximum": webSearchMaxN,
				},
			},
			"required": []string{"query"},
		},
	}
}

func (t *WebSearchTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	query, _ := params["query"].(string)
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("web_search: 'query' parameter required")
	}

	n := intParam(params, "num_results", webSearchDefaultN)
	if n < 1 {
		n = webSearchDefaultN
	}
	if n > webSearchMaxN {
		n = webSearchMaxN
	}

	provider := t.provider
	if provider == nil {
		return &types.ToolResult{
			Output:   "Web search is not configured on this deployment (no SERPAPI_API_KEY and no Gemini credential).",
			ExitCode: 1,
		}, nil
	}

	start := time.Now()
	results, err := provider.Search(ctx, query, n)
	elapsed := time.Since(start)
	if err != nil {
		slog.Error("web_search: failed", "provider", provider.Name(), "elapsed", elapsed, "error", err)
		return &types.ToolResult{
			Output:   fmt.Sprintf("Web search failed (%s): %s", provider.Name(), err),
			ExitCode: 1,
		}, nil
	}

	slog.Debug("web_search: completed", "provider", provider.Name(), "elapsed", elapsed, "results", len(results))

	// Zero results is an answer, not a failure — the model should say "nothing found"
	// rather than retry against an apparent error.
	return &types.ToolResult{
		Output:   formatWebResults(query, provider.Name(), results),
		ExitCode: 0,
	}, nil
}
