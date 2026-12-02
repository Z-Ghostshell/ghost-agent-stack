package tools

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const (
	webReadDefaultMaxChars = 20000
	webReadMinMaxChars     = 500
	webReadMaxMaxChars     = 60000
	webReadTimeout         = 30 * time.Second
	webReadMaxBodyBytes    = 8 << 20 // 8 MiB before extraction
	webReadErrBodyPreview  = 500
)

// WebReadTool fetches one public URL and returns its readable text.
//
// Direct-Go net/http, not sandboxed curl: the worlds that need web research grant no
// sandbox surface (see WebSearchTool). That makes this an SSRF surface — Ghost runs
// inside the cluster with no NetworkPolicy — so every request goes through the
// guarded client in urlguard.go, which refuses non-public addresses at dial time and
// across redirects.
type WebReadTool struct {
	client *http.Client
	// allowPrivateHosts is a test-only relaxation: httptest servers bind 127.0.0.1,
	// which the production policy correctly refuses.
	allowPrivateHosts bool
}

func NewWebReadTool() *WebReadTool {
	return &WebReadTool{client: newGuardedHTTPClient(webReadTimeout, false)}
}

// SetAllowPrivateHosts relaxes the outbound address policy so tests can point the
// tool at an httptest server on 127.0.0.1. Never call this from production code.
func (t *WebReadTool) SetAllowPrivateHosts(allow bool) {
	t.allowPrivateHosts = allow
	t.client = newGuardedHTTPClient(webReadTimeout, allow)
}

func (t *WebReadTool) Name() string { return "tool.web_read" }

// ActionCost is 2, the same as tool.fetch: egress plus CPU. Deliberately cheaper than
// tool.web_search (3) — the whole design pushes the model from snippets toward reading
// sources, and pricing reads above searches would push it back.
func (t *WebReadTool) ActionCost() int { return 2 }

func (t *WebReadTool) Description() string {
	return "Fetch one public http(s) URL and return its readable text with navigation, scripts, " +
		"and boilerplate stripped. Use this after tool.web_search to actually read a source " +
		"before quoting a fact, price, or quantity from it. Only public internet hosts are " +
		"allowed — private, loopback, and cloud-metadata addresses are refused. Output is " +
		"capped, so pass max_chars when you only need the top of a long page."
}

func (t *WebReadTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type": "string",
					"description": "Absolute http:// or https:// URL to fetch, copied verbatim from a " +
						"tool.web_search result or from the user. Do not guess or construct URLs.",
				},
				"max_chars": map[string]any{
					"type": "integer",
					"description": "Maximum characters of extracted text to return, 500-60000. Default " +
						"20000. Longer pages are cut with a '(truncated)' marker; re-read with a larger " +
						"value only if the part you needed was cut off.",
					"minimum": webReadMinMaxChars,
					"maximum": webReadMaxMaxChars,
				},
			},
			"required": []string{"url"},
		},
	}
}

func (t *WebReadTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	raw, _ := params["url"].(string)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("web_read: 'url' parameter required")
	}

	maxChars := intParam(params, "max_chars", webReadDefaultMaxChars)
	if maxChars < webReadMinMaxChars {
		maxChars = webReadMinMaxChars
	}
	if maxChars > webReadMaxMaxChars {
		maxChars = webReadMaxMaxChars
	}

	// Parse-time policy first: it yields a message the model can act on, rather than
	// the raw dial error the transport-level guard would produce.
	if !t.allowPrivateHosts {
		if _, err := validateOutboundURL(raw); err != nil {
			return &types.ToolResult{
				Output:   fmt.Sprintf("Refused to fetch %s: %s", raw, err),
				ExitCode: 1,
			}, nil
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return &types.ToolResult{Output: fmt.Sprintf("Refused to fetch %s: %s", raw, err), ExitCode: 1}, nil
	}
	// Identify honestly; some sites block requests with no User-Agent outright.
	req.Header.Set("User-Agent", "GhostAgent/1.0 (+https://ghost.bizs.app; web_read)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.5")
	req.Header.Set("Accept-Language", "en;q=0.9,*;q=0.5")

	start := time.Now()
	resp, err := t.client.Do(req)
	elapsed := time.Since(start)
	if err != nil {
		slog.Warn("web_read: request failed", "url", raw, "elapsed", elapsed, "error", err)
		return &types.ToolResult{
			Output:   fmt.Sprintf("Failed to fetch %s: %s", raw, err),
			ExitCode: 1,
		}, nil
	}
	defer func() { _ = resp.Body.Close() }()

	// The post-redirect URL is what the model should cite.
	finalURL := raw
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		preview, _ := io.ReadAll(io.LimitReader(resp.Body, webReadErrBodyPreview))
		out := fmt.Sprintf("HTTP %d from %s", resp.StatusCode, finalURL)
		if body := strings.TrimSpace(collapseWS(string(preview))); body != "" {
			out += "\n\n" + body
		}
		// A 404 or paywall is information the model should route around, so it reads
		// as a failed call with a legible reason rather than an opaque error.
		return &types.ToolResult{Output: out, ExitCode: 1}, nil
	}

	mediaType := "text/html"
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err == nil {
			mediaType = strings.ToLower(mt)
		}
	}

	body := io.LimitReader(resp.Body, webReadMaxBodyBytes)

	switch {
	case mediaType == "text/html" || mediaType == "application/xhtml+xml":
		title, text, truncated := htmlToText(body, maxChars)
		out := formatWebPage(title, finalURL, text, truncated, maxChars)
		slog.Debug("web_read: completed", "url", finalURL, "elapsed", elapsed, "chars", len(text))
		return &types.ToolResult{Output: out, ExitCode: 0}, nil

	case strings.HasPrefix(mediaType, "text/"), mediaType == "application/json", mediaType == "application/xml":
		// Already readable; pass through so the model sees exact JSON/CSV/plain text.
		content, err := io.ReadAll(body)
		if err != nil {
			return &types.ToolResult{Output: fmt.Sprintf("Failed to read %s: %s", finalURL, err), ExitCode: 1}, nil
		}
		text := string(content)
		truncated := false
		if len(text) > maxChars {
			text = clipUTF8(text, maxChars)
			truncated = true
		}
		return &types.ToolResult{
			Output:   formatWebPage("", finalURL, text, truncated, maxChars),
			ExitCode: 0,
		}, nil

	default:
		return &types.ToolResult{
			Output: fmt.Sprintf("Cannot read content type %s at %s — tool.web_read handles HTML and plain text only.",
				mediaType, finalURL),
			ExitCode: 1,
		}, nil
	}
}

// formatWebPage renders the tool result: a markdown title, the URL actually landed on,
// then the extracted text.
func formatWebPage(title, finalURL, text string, truncated bool, maxChars int) string {
	var b strings.Builder
	if title != "" {
		fmt.Fprintf(&b, "# %s\n", title)
	}
	fmt.Fprintf(&b, "%s\n\n", finalURL)
	if strings.TrimSpace(text) == "" {
		b.WriteString("(no readable text extracted from this page)")
		return b.String()
	}
	b.WriteString(text)
	if truncated {
		fmt.Fprintf(&b, "\n\n... (truncated at %d chars — re-read with a larger max_chars if you need more)", maxChars)
	}
	return clipOutput(b.String(), webOutputMaxBytes)
}
