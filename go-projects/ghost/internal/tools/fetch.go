package tools

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialogctx"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// dialogIDHeader is injected automatically on dialog-bound activations so a
// singleton agent (e.g. marketing-teaser) can target the caller's session
// without the LLM handling the opaque id. Always sourced from the activation
// context; any LLM-supplied value is dropped.
const dialogIDHeader = "X-Dialog-Id"

const (
	fetchTimeout       = 30
	fetchMaxOutputSize = 65536
	fetchStatusSep     = "__FETCH_STATUS__"
)

// FetchTool makes HTTP requests by building a curl command from structured
// parameters and executing it via sandbox.Runner. This keeps the tool inside
// the agent's sandbox (same network, workspace mount) while providing a
// clean, structured interface that can be permissioned independently from cli.
//
// When conns is non-nil and a call names a "connection", the request instead
// goes through the ConnectionContext: base URL and auth headers are injected
// server-side (direct net/http, no sandbox), so the secret never enters the
// curl command or the model's context.
type FetchTool struct {
	executor sandbox.Runner
	conns    *ConnectionContext // may be nil
}

func NewFetchTool(executor sandbox.Runner) *FetchTool {
	return &FetchTool{executor: executor}
}

// NewFetchToolWithConnections wires a per-agent ConnectionContext so the
// optional "connection" parameter resolves server-injected credentials.
func NewFetchToolWithConnections(executor sandbox.Runner, conns *ConnectionContext) *FetchTool {
	return &FetchTool{executor: executor, conns: conns}
}

func (t *FetchTool) Name() string    { return "tool.fetch" }
func (t *FetchTool) ActionCost() int { return 2 }
func (t *FetchTool) Description() string {
	return "Make an HTTP request to a URL and return the response. Pass HTTP auth and other headers via the headers object parameter (sibling of url/method), never nested inside body."
}

func (t *FetchTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"connection": map[string]any{
					"type":        "string",
					"description": "Optional name of a server-side credential profile. When set, the base URL and auth headers (e.g. X-API-Key) are injected server-side — pass only the path in `url` and do NOT include auth headers. List available profiles with syscall.http.discover.",
				},
				"url": map[string]any{
					"type":        "string",
					"description": "The URL to request. With a `connection`, this is the path (e.g. /inbox/?status=unread) appended to the connection's base URL.",
				},
				"method": map[string]any{
					"type":        "string",
					"description": "HTTP method (GET, POST, PUT, PATCH, DELETE). Defaults to GET.",
					"enum":        []string{"GET", "POST", "PUT", "PATCH", "DELETE"},
				},
				"headers": map[string]any{
					"type":        "object",
					"description": "HTTP headers as key-value string pairs (e.g. {\"X-API-Key\": \"bk_...\"}). Required for authenticated APIs UNLESS a `connection` is set (which injects auth for you). Do not put headers inside body.",
				},
				"body": map[string]any{
					"type":        "string",
					"description": "Request body (inline JSON string for POST/PATCH). Mutually exclusive with body_file. Do not put auth headers here.",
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

	// Connection path: base URL + auth injected server-side (direct net/http),
	// so the secret never touches the sandbox or the model's context.
	if connName, _ := params["connection"].(string); strings.TrimSpace(connName) != "" {
		return t.executeConnection(ctx, strings.TrimSpace(connName), url, method, body, bodyFile, params)
	}

	cmd := buildCurlCommand(url, method, params, body, bodyFile, dialogctx.From(ctx))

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

// executeConnection runs a fetch through a named ConnectionContext binding.
// Base URL and auth headers are injected server-side; body_file is rejected
// because the direct-Go path has no sandbox workspace mount.
func (t *FetchTool) executeConnection(ctx context.Context, connName, url, method, body, bodyFile string, params map[string]any) (*types.ToolResult, error) {
	if bodyFile != "" {
		return &types.ToolResult{Output: "fetch: 'body_file' is not supported with a connection; pass the body inline via 'body'", ExitCode: 1}, nil
	}
	if t.conns == nil {
		return connErr(&ConnectionError{Conn: connName}), nil
	}
	conn, ok := t.conns.Get(connName)
	if !ok {
		return connErr(&ConnectionError{Conn: connName, Available: t.conns.Names()}), nil
	}

	// Forward model-supplied non-auth headers (e.g. Accept), but never headers
	// the connection owns. X-Dialog-Id: when InjectDialogID is set, drop any
	// model value and inject from activation context; when false, allow the
	// model to set it (mail batch agents use mail-{email_id} per request).
	owned := ownedHeaderSet(conn)
	extra := map[string]string{}
	if headers, ok := params["headers"].(map[string]any); ok {
		for k, v := range headers {
			canonical := http.CanonicalHeaderKey(normalizeHeaderKey(k))
			if strings.EqualFold(canonical, dialogIDHeader) && conn.InjectDialogID {
				continue
			}
			if _, isOwned := owned[canonical]; isOwned {
				continue
			}
			if vs, ok := v.(string); ok {
				extra[canonical] = vs
			}
		}
	}
	if conn.InjectDialogID {
		if dlg := dialogctx.From(ctx); dlg != "" {
			extra[http.CanonicalHeaderKey(dialogIDHeader)] = dlg
		}
	}

	contentType := ""
	if body != "" && looksLikeJSON(body) {
		contentType = "application/json"
	}

	status, respBody, err := t.conns.Do(ctx, conn, method, url, []byte(body), contentType, extra)
	if err != nil {
		return connErr(err), nil
	}
	return connResult(status, respBody), nil
}

func buildCurlCommand(url, method string, params map[string]any, body, bodyFile, dialogID string) string {
	var parts []string
	parts = append(parts, "curl", "-s", "-w", `'\n`+fetchStatusSep+`%{http_code}'`)
	parts = append(parts, "--max-time", fmt.Sprintf("%d", fetchTimeout))
	parts = append(parts, "-X", method)

	hasContentType := false
	if headers, ok := params["headers"].(map[string]any); ok {
		for k, v := range headers {
			normalized := normalizeHeaderKey(k)
			// Never let the model set the dialog id; it's injected from context.
			if strings.EqualFold(normalized, dialogIDHeader) {
				continue
			}
			vs, _ := v.(string)
			parts = append(parts, "-H", shellQuote(normalized+": "+vs))
			if strings.EqualFold(normalized, "content-type") {
				hasContentType = true
			}
		}
	}

	if dialogID != "" {
		parts = append(parts, "-H", shellQuote(dialogIDHeader+": "+dialogID))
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
