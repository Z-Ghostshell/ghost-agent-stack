package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const googleSearchDefaultModel = "gemini-2.5-flash"

// GoogleSearchTool performs grounded Google Search via the Gemini API.
// The agent provides a query; the tool sends it to Gemini with the
// google_search grounding tool enabled and returns the answer with citations.
type GoogleSearchTool struct {
	apiKey  string
	model   string
	client  *http.Client
	apiBase string // overridable for tests
	// useBearer is set when the credential came from the llm-router fallback
	// rather than GOOGLE_API_KEY. The router's inbound auth rejects Google's native
	// ?key= query parameter, so the key must travel as Authorization: Bearer.
	useBearer bool
}

func NewGoogleSearchTool() *GoogleSearchTool {
	return &GoogleSearchTool{
		// Share the chat provider's credential resolution: GOOGLE_API_KEY when set,
		// else the shared router key. Reading GOOGLE_API_KEY alone silently sent an
		// empty ?key= in every deployment that only configures the router.
		apiKey:    llm.GeminiAPIKey(),
		model:     googleSearchDefaultModel,
		client:    &http.Client{Timeout: 60 * time.Second},
		apiBase:   llm.GeminiModelsBaseURL(),
		useBearer: llm.GeminiUsesRouterAuth(),
	}
}

// SetAPIBase overrides the Gemini API base URL (for testing).
func (t *GoogleSearchTool) SetAPIBase(base string) { t.apiBase = base }

// SetAPIKey overrides the API key (for testing). It also clears useBearer, so a test
// that supplies an explicit key gets the ?key= path regardless of the ambient env.
func (t *GoogleSearchTool) SetAPIKey(key string) {
	t.apiKey = key
	t.useBearer = false
}

// SetRouterAuth forces the Authorization: Bearer path (for testing).
func (t *GoogleSearchTool) SetRouterAuth(useBearer bool) { t.useBearer = useBearer }

func (t *GoogleSearchTool) Name() string    { return "tool.google_search" }
func (t *GoogleSearchTool) ActionCost() int { return 5 }
func (t *GoogleSearchTool) Description() string {
	return "Search Google for real-time information and return a grounded answer with citations"
}

func (t *GoogleSearchTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "The search query to look up on Google",
				},
			},
			"required": []string{"query"},
		},
	}
}

// Gemini REST request/response types (grounding-specific subset).

type gsRequest struct {
	Contents []gsContent `json:"contents"`
	Tools    []gsTool    `json:"tools"`
}

type gsContent struct {
	Role  string   `json:"role"`
	Parts []gsPart `json:"parts"`
}

type gsPart struct {
	Text string `json:"text"`
}

type gsTool struct {
	GoogleSearch *gsGoogleSearch `json:"google_search"`
}

type gsGoogleSearch struct{}

type gsResponse struct {
	Candidates []gsCandidate `json:"candidates"`
	Error      *gsError      `json:"error,omitempty"`
}

type gsError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type gsCandidate struct {
	Content           gsResponseContent `json:"content"`
	GroundingMetadata *gsGroundingMeta  `json:"groundingMetadata,omitempty"`
}

type gsResponseContent struct {
	Parts []gsPart `json:"parts"`
	Role  string   `json:"role"`
}

type gsGroundingMeta struct {
	WebSearchQueries []string        `json:"webSearchQueries,omitempty"`
	GroundingChunks  []gsGroundChunk `json:"groundingChunks,omitempty"`
}

type gsGroundChunk struct {
	Web *gsWebChunk `json:"web,omitempty"`
}

type gsWebChunk struct {
	URI   string `json:"uri"`
	Title string `json:"title"`
}

func (t *GoogleSearchTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	query, ok := params["query"].(string)
	if !ok || query == "" {
		return nil, fmt.Errorf("google_search: 'query' parameter required")
	}

	reqBody := gsRequest{
		Contents: []gsContent{{
			Role:  "user",
			Parts: []gsPart{{Text: query}},
		}},
		Tools: []gsTool{{GoogleSearch: &gsGoogleSearch{}}},
	}

	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("google_search: marshal request: %w", err)
	}

	url := geminiGenerateContentURL(t.apiBase, t.model, t.apiKey, t.useBearer)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(jsonBody))
	if err != nil {
		return nil, fmt.Errorf("google_search: create request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if t.useBearer {
		httpReq.Header.Set("Authorization", "Bearer "+t.apiKey)
	}

	slog.Debug("google_search: sending request", "query", query, "model", t.model)

	start := time.Now()
	resp, err := t.client.Do(httpReq)
	elapsed := time.Since(start)
	if err != nil {
		slog.Error("google_search: request failed", "elapsed", elapsed, "error", err)
		return &types.ToolResult{
			Output:   fmt.Sprintf("Google Search request failed: %s", err),
			ExitCode: 1,
		}, nil
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("Google Search: failed to read response: %s", err),
			ExitCode: 1,
		}, nil
	}

	if resp.StatusCode != http.StatusOK {
		slog.Error("google_search: API error", "status", resp.StatusCode, "body", string(respBody))
		return &types.ToolResult{
			Output:   fmt.Sprintf("Google Search API error (status %d): %s", resp.StatusCode, string(respBody)),
			ExitCode: 1,
		}, nil
	}

	var gsResp gsResponse
	if err := json.Unmarshal(respBody, &gsResp); err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("Google Search: failed to parse response: %s", err),
			ExitCode: 1,
		}, nil
	}

	if gsResp.Error != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("Google Search error: %s", gsResp.Error.Message),
			ExitCode: 1,
		}, nil
	}

	output := formatGroundedResponse(&gsResp)

	slog.Debug("google_search: completed", "elapsed", elapsed, "output_len", len(output))

	return &types.ToolResult{Output: output, ExitCode: 0}, nil
}

func formatGroundedResponse(resp *gsResponse) string {
	if len(resp.Candidates) == 0 {
		return "No results returned from Google Search."
	}

	candidate := resp.Candidates[0]

	var answer string
	for _, part := range candidate.Content.Parts {
		answer += part.Text
	}

	if candidate.GroundingMetadata == nil || len(candidate.GroundingMetadata.GroundingChunks) == 0 {
		return clipOutput(answer, webOutputMaxBytes)
	}

	var b strings.Builder
	b.WriteString(answer)
	b.WriteString("\n\nSources:\n")

	for i, chunk := range candidate.GroundingMetadata.GroundingChunks {
		if chunk.Web != nil {
			title := chunk.Web.Title
			if title == "" {
				title = chunk.Web.URI
			}
			fmt.Fprintf(&b, "[%d] %s — %s\n", i+1, title, chunk.Web.URI)
		}
	}

	// Nothing downstream truncates a tool result before it enters the model's
	// context, so the cap has to live here.
	return clipOutput(b.String(), webOutputMaxBytes)
}
