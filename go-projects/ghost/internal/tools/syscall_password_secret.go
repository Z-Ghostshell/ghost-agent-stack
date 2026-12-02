package tools

import (
	"context"
	"strings"
	"sync"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const (
	// SecretSendUserStub is the only user text a secret send may persist.
	SecretSendUserStub = "Secret send."
	// PasswordCaptureSentinel marks a metadata-only request to open the editor.
	PasswordCaptureSentinel = "password_capture"
	passwordSealTool        = "syscall.password.seal"
	passwordCaptureTool     = "syscall.password.capture"
)

// SecretSendRecord collects non-secret stubs for one explicit secret send.
// The activation broadcasts and persists this text instead of the model reply.
type SecretSendRecord struct {
	mu    sync.Mutex
	lines []string
}

type secretSendKey struct{}

// WithSecretSend marks ctx so seal may write and both tools can record a stub.
func WithSecretSend(ctx context.Context, rec *SecretSendRecord) context.Context {
	if rec == nil {
		rec = &SecretSendRecord{}
	}
	return context.WithValue(ctx, secretSendKey{}, rec)
}

func secretSendRecord(ctx context.Context) (*SecretSendRecord, bool) {
	rec, ok := ctx.Value(secretSendKey{}).(*SecretSendRecord)
	return rec, ok && rec != nil
}

// Add records one non-secret line. Callers must not pass a secret.
func (r *SecretSendRecord) Add(line string) {
	line = strings.TrimSpace(line)
	if r == nil || line == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, line)
}

// Text is the assistant stub for this activation.
func (r *SecretSendRecord) Text() string {
	if r == nil {
		return "Secret send. Nothing from this message was saved in the conversation."
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) == 0 {
		return "Secret send. Nothing from this message was saved in the conversation."
	}
	return strings.Join(r.lines, "\n")
}

func secretParamString(params map[string]any, key string) string {
	v, _ := params[key].(string)
	return strings.TrimSpace(v)
}

func captureHasSecret(params map[string]any) bool {
	for _, key := range []string{
		"number", "cvv", "pin", "password", "secret", "totp",
		"private_key", "passphrase", "api_key", "personal_id", "social_security_number",
	} {
		if secretParamString(params, key) != "" {
			return true
		}
	}
	return false
}

// --- syscall.password.seal ---

type SyscallPasswordSealTool struct{ pc *PasswordContext }

func NewSyscallPasswordSealTool(pc *PasswordContext) *SyscallPasswordSealTool {
	return &SyscallPasswordSealTool{pc: pc}
}

func (t *SyscallPasswordSealTool) Name() string { return passwordSealTool }
func (t *SyscallPasswordSealTool) Description() string {
	return "Seal one password-book entry during an explicit secret send. Returns only path, name, and last4. Never call this on an ordinary chat turn. Never repeat the secret in your reply."
}
func (t *SyscallPasswordSealTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"kind":       map[string]any{"type": "string", "description": "password, card, ssh_key (SSH, PEM/RSA, PKCS#12, PGP, or other key file), secure_note, api_key, or identity"},
				"name":       map[string]any{"type": "string"},
				"account":    map[string]any{"type": "string"},
				"url":        map[string]any{"type": "string"},
				"notes":      map[string]any{"type": "string"},
				"cardholder": map[string]any{"type": "string"},
				"brand":      map[string]any{"type": "string"},
				"exp_month":  map[string]any{"type": "string"},
				"exp_year":   map[string]any{"type": "string"},
				"password":   map[string]any{"type": "string", "description": "Sealed. Never echo this."},
				"number":     map[string]any{"type": "string", "description": "Card number. Sealed. Never echo this."},
				"cvv":        map[string]any{"type": "string", "description": "Sealed. Never echo this."},
				"pin":        map[string]any{"type": "string", "description": "Sealed. Never echo this."},
			},
			"required": []string{"kind", "name"},
		},
	}
}

func (t *SyscallPasswordSealTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	rec, ok := secretSendRecord(ctx)
	if !ok {
		return securePasswordAction(), nil
	}
	if t.pc == nil || t.pc.Service == nil || t.pc.Service.Client == nil || t.pc.Service.Sessions == nil {
		return passwordJSON(map[string]any{
			"status": "unavailable",
			"hint":   "The password book is not available. Ask the user to save this in the app.",
		}), nil
	}
	cid, err := t.pc.Service.Client.CollectionID(ctx)
	if err != nil {
		return t.pc.handle(err), nil
	}
	key, ok := t.pc.Service.Sessions.Sole(t.pc.Service.AgentID, t.pc.Service.Client.TenantID, cid)
	if !ok {
		return lockedPayload(t.pc.Service.Client.Collection), nil
	}
	ctx = passwordbook.WithIdentity(ctx, passwordbook.Identity{
		PrincipalID: key.PrincipalID, SessionID: key.SessionID,
	})
	kind := secretParamString(params, "kind")
	name := secretParamString(params, "name")
	sum, err := t.pc.Service.Put(ctx, "", passwordbook.EntryInput{
		Kind: kind, Name: name,
		Account: secretParamString(params, "account"), URL: secretParamString(params, "url"),
		Notes: secretParamString(params, "notes"), Secret: secretParamString(params, "password"),
		Cardholder: secretParamString(params, "cardholder"), Brand: secretParamString(params, "brand"),
		ExpMonth: secretParamString(params, "exp_month"), ExpYear: secretParamString(params, "exp_year"),
		Number: secretParamString(params, "number"), CVV: secretParamString(params, "cvv"), PIN: secretParamString(params, "pin"),
	})
	if err != nil {
		return t.pc.handle(err), nil
	}
	line := "Saved " + sum.Kind + " " + sum.Name
	if sum.Last4 != "" {
		line += ", last4 " + sum.Last4
	}
	rec.Add(line)
	return passwordJSON(map[string]any{
		"status": "saved",
		"path":   sum.Path,
		"kind":   sum.Kind,
		"name":   sum.Name,
		"last4":  sum.Last4,
	}), nil
}

// --- syscall.password.capture ---

type SyscallPasswordCaptureTool struct{ pc *PasswordContext }

func NewSyscallPasswordCaptureTool(pc *PasswordContext) *SyscallPasswordCaptureTool {
	return &SyscallPasswordCaptureTool{pc: pc}
}

func (t *SyscallPasswordCaptureTool) Name() string { return passwordCaptureTool }
func (t *SyscallPasswordCaptureTool) Description() string {
	return "Ask the app to open the password book editor with metadata only. Do not include number, cvv, pin, password, or any other secret. The user types secrets into the editor. The secret never enters this conversation."
}
func (t *SyscallPasswordCaptureTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"kind":       map[string]any{"type": "string", "description": "password, api_key, card, ssh_key, identity, or secure_note. ssh_key holds an SSH key, a PEM/RSA pair, a PKCS#12 file, a PGP key, or another key file."},
				"key_format": map[string]any{"type": "string", "description": "For ssh_key only: openssh, pem, pkcs12, pgp, or other. Not a secret."},
				"key_type":   map[string]any{"type": "string", "description": "For ssh_key only: ed25519, rsa, ecdsa, or pkcs8. Not a secret."},
				"name":       map[string]any{"type": "string"},
				"account":    map[string]any{"type": "string"},
				"url":        map[string]any{"type": "string"},
				"notes":      map[string]any{"type": "string"},
				"cardholder": map[string]any{"type": "string"},
				"brand":      map[string]any{"type": "string"},
				"exp_month":  map[string]any{"type": "string"},
				"exp_year":   map[string]any{"type": "string"},
				"tags":       map[string]any{"type": "string", "description": "Comma-separated tags"},
			},
			"required": []string{"kind", "name"},
		},
	}
}

func (t *SyscallPasswordCaptureTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	if captureHasSecret(params) {
		return passwordJSON(map[string]any{
			"status": "refused",
			"hint":   "Secret fields are not accepted. The user enters them in the password book.",
		}), nil
	}
	kind := secretParamString(params, "kind")
	name := secretParamString(params, "name")
	if kind == "" || name == "" {
		return passwordJSON(map[string]any{
			"status": "refused",
			"hint":   "kind and name are required.",
		}), nil
	}
	if rec, ok := secretSendRecord(ctx); ok {
		rec.Add("Opened " + kind + " capture for " + name)
	}
	return passwordJSON(map[string]any{
		"status":     "capture",
		"sentinel":   PasswordCaptureSentinel,
		"kind":       kind,
		"name":       name,
		"account":    secretParamString(params, "account"),
		"url":        secretParamString(params, "url"),
		"notes":      secretParamString(params, "notes"),
		"cardholder": secretParamString(params, "cardholder"),
		"brand":      secretParamString(params, "brand"),
		"exp_month":  secretParamString(params, "exp_month"),
		"exp_year":   secretParamString(params, "exp_year"),
		"tags":       secretParamString(params, "tags"),
		"key_format": secretParamString(params, "key_format"),
		"key_type":   secretParamString(params, "key_type"),
	}), nil
}
