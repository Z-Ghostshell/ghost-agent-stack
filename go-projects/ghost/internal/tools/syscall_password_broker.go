package tools

import (
	"context"
	"encoding/json"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

type SyscallPasswordRequestTool struct{ pc *PasswordContext }

func NewSyscallPasswordRequestTool(pc *PasswordContext) *SyscallPasswordRequestTool {
	return &SyscallPasswordRequestTool{pc: pc}
}

func (t *SyscallPasswordRequestTool) Name() string { return "syscall.password.request" }
func (t *SyscallPasswordRequestTool) Description() string {
	return "Request one user-approved credential operation without reading a secret. The user must open the password book and approve the exact destination and field within 60 seconds. HTTP supports a single HTTPS request with server-injected Authorization or X-API-Key and status-only output (no response body). Browser supports filling one HTTPS top-frame field, then human takeover; never type or ask for plaintext passwords. Never automatically retry a submitted operation."
}
func (t *SyscallPasswordRequestTool) Spec() types.ToolSpec {
	return types.ToolSpec{Name: t.Name(), Description: t.Description(), Parameters: map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"path":        map[string]any{"type": "string"},
			"field":       map[string]any{"type": "string", "description": "Stored secret field name; secret for login password, api_key for token, totp for a computed one-time code"},
			"operation":   map[string]any{"type": "string", "enum": []string{"http_auth", "browser_fill"}},
			"destination": map[string]any{"type": "string", "description": "Exact HTTPS URL for HTTP; browser destination is captured from the active field"},
			"method":      map[string]any{"type": "string", "enum": []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"}},
			"header":      map[string]any{"type": "string", "enum": []string{"Authorization", "X-API-Key"}},
			"scheme":      map[string]any{"type": "string", "enum": []string{"bearer", "raw"}},
			"tab_id":      map[string]any{"type": "integer"},
			"index":       map[string]any{"type": "integer"},
		},
		"required": []string{"path", "field", "operation"},
	}}
}

func (t *SyscallPasswordRequestTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	allowed := map[string]bool{"path": true, "field": true, "operation": true, "destination": true, "method": true, "header": true, "scheme": true, "tab_id": true, "index": true}
	for key := range params {
		if !allowed[key] {
			return securePasswordAction(), nil
		}
	}
	if t.pc.Broker == nil {
		return securePasswordAction(), nil
	}
	r := passwordbook.CredentialRequest{
		Path: stringParam(params, "path"), Field: stringParam(params, "field"), Operation: stringParam(params, "operation"),
		Destination: stringParam(params, "destination"), Method: stringParam(params, "method"),
		Header: stringParam(params, "header"), Scheme: stringParam(params, "scheme"),
	}
	if r.Operation == "browser_fill" {
		if r.Destination != "" || r.Method != "" || r.Header != "" || r.Scheme != "" {
			return securePasswordAction(), nil
		}
		target, err := NewBrowserLiveTool(t.pc.Service.AgentID).PrepareCredentialFill(ctx, credentialInt(params["tab_id"]), credentialInt(params["index"]))
		if err != nil {
			return passwordJSON(map[string]any{"status": "manual_takeover_required", "hint": "Update the browser extension and bridge, or complete the login manually. No plaintext fallback is available."}), nil
		}
		r.Browser = &passwordbook.BrowserTarget{
			ConnectionID: target.ConnectionID, TabID: target.TabID, FrameID: target.FrameID,
			DocumentID: target.DocumentID, ElementID: target.ElementID, Origin: target.Origin, FormAction: target.FormAction,
		}
		r.Destination = target.Origin
	}
	request, err := t.pc.Broker.Request(ctx, t.pc.Service, r)
	if err != nil {
		return t.pc.handle(err), nil
	}
	return passwordJSON(map[string]any{"status": "approval_required", "request": request,
		"hint": "Open the password book in the app to review and approve once. Do not ask for passwords in chat."}), nil
}

func credentialInt(value any) int {
	switch n := value.(type) {
	case int:
		return n
	case float64:
		if n > 0 && n <= 2147483647 && n == float64(int(n)) {
			return int(n)
		}
	case json.Number:
		if v, err := n.Int64(); err == nil && v > 0 && v <= 2147483647 {
			return int(v)
		}
	}
	return 0
}

type SyscallPasswordStatusTool struct{ pc *PasswordContext }

func NewSyscallPasswordStatusTool(pc *PasswordContext) *SyscallPasswordStatusTool {
	return &SyscallPasswordStatusTool{pc: pc}
}
func (t *SyscallPasswordStatusTool) Name() string { return "syscall.password.request_status" }
func (t *SyscallPasswordStatusTool) Description() string {
	return "Get status only for a previously requested credential operation. Never returns credentials or destination response bodies. A failed or expired request requires a fresh user approval; do not retry submissions automatically."
}
func (t *SyscallPasswordStatusTool) Spec() types.ToolSpec {
	return types.ToolSpec{Name: t.Name(), Description: t.Description(), Parameters: map[string]any{
		"type": "object", "properties": map[string]any{"request_id": map[string]any{"type": "string"}}, "required": []string{"request_id"},
	}}
}
func (t *SyscallPasswordStatusTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	if t.pc.Broker == nil {
		return securePasswordAction(), nil
	}
	status, err := t.pc.Broker.Status(ctx, t.pc.Service, stringParam(params, "request_id"))
	if err != nil {
		status = "expired_or_unavailable"
	}
	return passwordJSON(map[string]any{"status": status}), nil
}
