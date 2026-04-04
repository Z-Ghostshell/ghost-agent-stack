package tools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost/pkg/types"
)

const (
	fetchTimeout       = 30
	fetchMaxOutputSize = 65536
	fetchStatusSep     = "__FETCH_STATUS__"
)

// FetchTool makes HTTP requests by building a curl command from structured
// parameters and executing it via sandbox.Runner. This keeps the tool inside
// the agent's sandbox (same network, workspace mount) while providing a
// clean, structured interface that can be permissioned independently from cli.
type FetchTool struct {
	executor sandbox.Runner
}

func NewFetchTool(executor sandbox.Runner) *FetchTool {
	return &FetchTool{executor: executor}
}

func (t *FetchTool) Name() string    { return "tool.fetch" }
func (t *FetchTool) ActionCost() int { return 2 }
func (t *FetchTool) Description() string {
	return "Make an HTTP request to a URL and return the response"
}

func (t *FetchTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "The URL to request",
				},
				"method": map[string]any{
					"type":        "string",
					"description": "HTTP method (GET, POST, PUT, PATCH, DELETE). Defaults to GET.",
					"enum":        []string{"GET", "POST", "PUT", "PATCH", "DELETE"},
				},
				"headers": map[string]any{
					"type":        "object",
					"description": "HTTP headers as key-value string pairs",
				},
				"body": map[string]any{
					"type":        "string",
					"description": "Request body (inline). Mutually exclusive with body_file.",
				},
				"body_file": map[string]any{
					"type":        "string",
					"description": "Workspace-relative path to a file containing the request body. Mutually exclusive with body.",
				},
			},
			"required": []string{"url"},
		},
	}
}

func (t *FetchTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	url, ok := params["url"].(string)
	if !ok || url == "" {
		return nil, fmt.Errorf("fetch: 'url' parameter required")
	}

	method, _ := params["method"].(string)
	if method == "" {
		method = "GET"
	}
	method = strings.ToUpper(method)

	body, _ := params["body"].(string)
	bodyFile, _ := params["body_file"].(string)
	if body != "" && bodyFile != "" {
		return nil, fmt.Errorf("fetch: 'body' and 'body_file' are mutually exclusive")
	}

	if bodyFile != "" {
		cleaned := filepath.Clean(bodyFile)
		if filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, "..") {
			return nil, fmt.Errorf("fetch: body_file must be a relative path within the workspace")
		}
	}

	cmd := buildCurlCommand(url, method, params, body, bodyFile)

	result, err := t.executor.Run(ctx, cmd)
	if err != nil {
		return nil, fmt.Errorf("fetch: execute: %w", err)
	}

	output := result.FormatOutput()

	if idx := strings.LastIndex(output, "\n"+fetchStatusSep); idx >= 0 {
		body := output[:idx]
		code := strings.TrimSpace(output[idx+1+len(fetchStatusSep):])
		output = fmt.Sprintf("HTTP %s\n\n%s", code, body)
	}

	if len(output) > fetchMaxOutputSize {
		output = output[:fetchMaxOutputSize] + "\n... (truncated)"
	}
	return &types.ToolResult{
		Output:   output,
		ExitCode: result.ExitCode,
	}, nil
}

func buildCurlCommand(url, method string, params map[string]any, body, bodyFile string) string {
	var parts []string
	parts = append(parts, "curl", "-s", "-w", `'\n`+fetchStatusSep+`%{http_code}'`)
	parts = append(parts, "--max-time", fmt.Sprintf("%d", fetchTimeout))
	parts = append(parts, "-X", method)

	hasContentType := false
	if headers, ok := params["headers"].(map[string]any); ok {
		for k, v := range headers {
			normalized := normalizeHeaderKey(k)
			vs, _ := v.(string)
			parts = append(parts, "-H", shellQuote(normalized+": "+vs))
			if strings.EqualFold(normalized, "content-type") {
				hasContentType = true
			}
		}
	}

	hasBody := body != "" || bodyFile != ""
	if !hasContentType && hasBody && looksLikeJSON(body) {
		parts = append(parts, "-H", shellQuote("Content-Type: application/json"))
	}

	if body != "" {
		parts = append(parts, "-d", shellQuote(body))
	} else if bodyFile != "" {
		parts = append(parts, "-d", "@"+shellQuote(bodyFile))
	}

	parts = append(parts, shellQuote(url))
	return strings.Join(parts, " ")
}

// normalizeHeaderKey converts underscore-separated header keys to
// hyphen-separated (e.g. "X_API_Key" → "X-API-Key") so that common LLM
// typos don't cause silent auth failures.
func normalizeHeaderKey(key string) string {
	if !strings.Contains(key, "_") {
		return key
	}
	return strings.ReplaceAll(key, "_", "-")
}

// looksLikeJSON returns true when the trimmed body starts with '{' or '['.
// Used to auto-inject Content-Type: application/json when the caller omits it.
func looksLikeJSON(body string) bool {
	s := strings.TrimSpace(body)
	return len(s) > 0 && (s[0] == '{' || s[0] == '[')
}

// shellQuote wraps a string in single quotes with proper escaping, preventing
// shell injection. Inner single quotes become '\” (end-quote, escaped-quote,
// start-quote).
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
