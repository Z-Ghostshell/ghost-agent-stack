package tools

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// Connection is a per-agent, server-injected HTTP credential profile. The LLM
// references a connection by name (via tool.fetch) or by role (via typed tools
// such as syscall.mail.*) and never sees the secret: auth headers are injected
// by the engine at call time.
//
// AuthHeaders and StaticHeaders hold RESOLVED values (secret references like
// "$MAIL_KEY" and the engine token "$AGENT_ID" are resolved when the
// ConnectionContext is built, in control.buildConnectionContext). A descriptor
// whose secret cannot be resolved is dropped at build time, so every
// Connection reaching a tool is fully usable.
type Connection struct {
	Name           string            // e.g. "agent-mail"
	Role           string            // "mail" | "" (name-only); empty = tool.fetch-only
	BaseURL        string            // trimmed, no trailing slash
	AuthHeaders    map[string]string // HeaderName -> resolved value (secret)
	StaticHeaders  map[string]string // HeaderName -> literal value
	InjectDialogID bool              // add X-Dialog-Id from dialog context
	// OAuth1, when set, signs each request (Authorization: OAuth …) instead of
	// relying on a static Authorization auth_header. Used for X/Twitter user
	// context and other OAuth 1.0a APIs.
	OAuth1 *OAuth1Credentials
}

// ConnectionContext holds an agent's resolved connections and performs the
// server-side HTTP calls. Built once per agent in control.buildConnectionContext,
// mirroring VaultContext.
type ConnectionContext struct {
	AgentID     string
	Connections map[string]*Connection // keyed by lower(name)
	byRole      map[string]*Connection // keyed by role; first descriptor wins
	HTTP        *http.Client
}

// NewConnectionContext builds a context from already-resolved connections.
// Connections with an empty Role are name-addressable only. Duplicate roles
// keep the first (provisioning order).
func NewConnectionContext(agentID string, conns []*Connection) *ConnectionContext {
	cc := &ConnectionContext{
		AgentID:     agentID,
		Connections: make(map[string]*Connection, len(conns)),
		byRole:      make(map[string]*Connection),
		HTTP:        &http.Client{Timeout: 60 * time.Second},
	}
	for _, c := range conns {
		if c == nil || c.Name == "" {
			continue
		}
		key := strings.ToLower(c.Name)
		if _, exists := cc.Connections[key]; exists {
			continue
		}
		cc.Connections[key] = c
		if c.Role != "" {
			if _, ok := cc.byRole[c.Role]; !ok {
				cc.byRole[c.Role] = c
			}
		}
	}
	return cc
}

// Get resolves a connection by name (case-insensitive).
func (cc *ConnectionContext) Get(name string) (*Connection, bool) {
	if cc == nil {
		return nil, false
	}
	c, ok := cc.Connections[strings.ToLower(strings.TrimSpace(name))]
	return c, ok
}

// ByRole resolves a connection by role, falling back to a same-named
// connection (so a descriptor without a role still binds a typed tool when it
// is named after the role, e.g. name "mail").
func (cc *ConnectionContext) ByRole(role string) (*Connection, bool) {
	if cc == nil || role == "" {
		return nil, false
	}
	if c, ok := cc.byRole[role]; ok {
		return c, true
	}
	return cc.Get(role)
}

// ownedHeaderSet returns the connection's auth + static header keys in
// canonical form, so callers can reject model-supplied headers the connection
// owns regardless of case.
func ownedHeaderSet(conn *Connection) map[string]struct{} {
	out := make(map[string]struct{}, len(conn.AuthHeaders)+len(conn.StaticHeaders)+1)
	for k := range conn.AuthHeaders {
		out[http.CanonicalHeaderKey(k)] = struct{}{}
	}
	for k := range conn.StaticHeaders {
		out[http.CanonicalHeaderKey(k)] = struct{}{}
	}
	if conn.OAuth1 != nil {
		out[http.CanonicalHeaderKey("Authorization")] = struct{}{}
	}
	return out
}

// Names returns the sorted-ish list of connection names for error messages.
func (cc *ConnectionContext) Names() []string {
	if cc == nil {
		return nil
	}
	out := make([]string, 0, len(cc.Connections))
	for _, c := range cc.Connections {
		out = append(out, c.Name)
	}
	return out
}

// ConnectionError is a typed caller error surfaced at the tool boundary so a
// missing/unconfigured connection reads as a provisioning problem, not a
// downstream 401.
type ConnectionError struct {
	Conn      string   // requested connection name or role
	Available []string // connection names the agent does have
}

func (e *ConnectionError) Error() string {
	if len(e.Available) == 0 {
		return fmt.Sprintf("connection %q is not configured for this agent, and no connections are provisioned; ask an operator to provision it (agent metadata connections + agent secret)", e.Conn)
	}
	return fmt.Sprintf("connection %q is not configured for this agent; available: [%s]", e.Conn, strings.Join(e.Available, ", "))
}

// joinURL resolves a caller-supplied path against a connection base URL.
//   - A leading "/" (or bare) path is joined to base with a single slash.
//   - An absolute http(s) URL is allowed ONLY when its host matches base's
//     host, preventing a connection's credentials from being aimed at an
//     arbitrary host.
func joinURL(base, path string) (string, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	path = strings.TrimSpace(path)
	if path == "" {
		return base, nil
	}
	if strings.HasPrefix(strings.ToLower(path), "http://") || strings.HasPrefix(strings.ToLower(path), "https://") {
		bu, err := url.Parse(base)
		if err != nil {
			return "", fmt.Errorf("connection: invalid base_url %q: %w", base, err)
		}
		pu, err := url.Parse(path)
		if err != nil {
			return "", fmt.Errorf("connection: invalid url %q: %w", path, err)
		}
		if !strings.EqualFold(pu.Host, bu.Host) {
			return "", fmt.Errorf("connection: url host %q does not match connection host %q; use a path or a same-host URL", pu.Host, bu.Host)
		}
		return path, nil
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return base + path, nil
}

// Do performs a server-side HTTP request for a connection. It sets the
// connection's auth + static headers, then extraHeaders (typed-tool overrides
// such as X-Dialog-Id / X-GIS-Agent-Id), and returns the status code and body.
// The secret never enters a shell command or process args.
func (cc *ConnectionContext) Do(ctx context.Context, conn *Connection, method, path string, body []byte, contentType string, extraHeaders map[string]string) (int, []byte, error) {
	if conn == nil {
		return 0, nil, fmt.Errorf("connection: nil connection")
	}
	full, err := joinURL(conn.BaseURL, path)
	if err != nil {
		return 0, nil, err
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		method = http.MethodGet
	}
	var rdr io.Reader
	if len(body) > 0 {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, full, rdr)
	if err != nil {
		return 0, nil, err
	}
	// Apply caller-supplied headers FIRST, then the connection's static and
	// auth headers, so connection-owned headers always win. http.Header.Set
	// canonicalizes keys, so an injected "X-API-Key" overrides a caller's
	// differently-cased "x-api-key" — the model can never override injected
	// credentials regardless of header casing.
	for k, v := range extraHeaders {
		if v == "" {
			continue
		}
		req.Header.Set(k, v)
	}
	for k, v := range conn.StaticHeaders {
		req.Header.Set(k, v)
	}
	for k, v := range conn.AuthHeaders {
		req.Header.Set(k, v)
	}
	if len(body) > 0 && contentType != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", contentType)
	}
	// OAuth 1.0a signing must run after Content-Type is final so form bodies
	// can participate when applicable. Overwrites any static Authorization.
	if conn.OAuth1 != nil {
		ct := req.Header.Get("Content-Type")
		if err := signOAuth1Request(req, conn.OAuth1, ct, body); err != nil {
			return 0, nil, err
		}
	}
	client := cc.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, respBody, nil
}

// connErr wraps an error as a failed tool result (analogous to vaultErr).
func connErr(err error) *types.ToolResult {
	return &types.ToolResult{Output: fmt.Sprintf("connection: %v", err), ExitCode: 1}
}

// connResult formats an HTTP status + body into a tool result, mirroring the
// "HTTP {code}\n\n{body}" shape tool.fetch already returns. A non-2xx status is
// still returned as output (ExitCode 0) so the model sees the API's own error
// payload rather than an opaque failure.
func connResult(status int, body []byte) *types.ToolResult {
	out := fmt.Sprintf("HTTP %d\n\n%s", status, strings.TrimSpace(string(body)))
	if len(out) > fetchMaxOutputSize {
		out = out[:fetchMaxOutputSize] + "\n... (truncated)"
	}
	return &types.ToolResult{Output: out, ExitCode: 0}
}

// connJSON marshals a value as an indented-JSON tool result. Shares the same
// formatter as the vault tools (vaultJSON) so the tool-result JSON shape cannot
// drift between the two.
func connJSON(v any) *types.ToolResult {
	return vaultJSON(v)
}
