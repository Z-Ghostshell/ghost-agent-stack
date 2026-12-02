package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// PasswordContext binds the syscall.password.* tools to one agent's book.
type PasswordContext struct {
	Service *passwordbook.Service
	Broker  *passwordbook.Broker
}

// LockedSentinel is the marker a gated tool returns when the book is locked.
//
// The agent loop watches for it and pushes an unlock prompt to the user, in the
// same way a staged vault edit surfaces a review card.
const LockedSentinel = "password_book_locked"

// lockedPayload is returned — with exit code 0 — when a secret is needed but the
// book is locked.
//
// Exit code 0 is deliberate. A non-zero result is logged as a tool failure and
// reads to the model as something to retry or work around; being locked is
// neither. It is a state the user has to resolve, so it is reported as a
// successful call whose result says "ask the user to unlock".
func lockedPayload(collection string) *types.ToolResult {
	return passwordJSON(map[string]any{
		"status":     "locked",
		"sentinel":   LockedSentinel,
		"collection": collection,
		"reason":     "unlock_required",
		"hint":       "The password book is locked. Ask the user to unlock it with the Unlock button, then retry.",
	})
}

// IsLockedSentinel reports whether a tool result is the locked marker. Used by
// the agent loop to decide whether to surface an unlock prompt.
func IsLockedSentinel(output string) bool {
	var m map[string]any
	if err := json.Unmarshal([]byte(output), &m); err != nil {
		return false
	}
	return m["sentinel"] == LockedSentinel
}

func passwordJSON(v any) *types.ToolResult {
	b, _ := json.MarshalIndent(v, "", "  ")
	return &types.ToolResult{Output: string(b), ExitCode: 0}
}

func passwordErr(err error) *types.ToolResult {
	return &types.ToolResult{Output: "password book operation unavailable; use the app to check the book", ExitCode: 1}
}

// handle maps a service error to either the locked sentinel or a tool error.
func (pc *PasswordContext) handle(err error) *types.ToolResult {
	if errors.Is(err, passwordbook.ErrLocked) {
		return lockedPayload(pc.Service.Client.Collection)
	}
	if errors.Is(err, passwordbook.ErrNotInitialized) {
		return passwordJSON(map[string]any{
			"status": "not_initialized",
			"hint":   "The password book has not been set up yet. Ask the user to create it in the app.",
		})
	}
	return passwordErr(err)
}

// --- syscall.password.list ---

type SyscallPasswordListTool struct{ pc *PasswordContext }

func NewSyscallPasswordListTool(pc *PasswordContext) *SyscallPasswordListTool {
	return &SyscallPasswordListTool{pc: pc}
}

func (t *SyscallPasswordListTool) Name() string { return "syscall.password.list" }
func (t *SyscallPasswordListTool) Description() string {
	return "List password book entries (kind, name, account/cardholder/fingerprint, url, tags). Never returns secrets. Works even when the book is locked, so use this to find an entry's path before requesting approved credential use. Kinds: password, card, ssh_key (SSH, PEM/RSA, PKCS#12, PGP, or other key file), secure_note, api_key, identity. ssh_key metadata includes key_format, key_type, fingerprint, and filenames; the private key stays sealed."
}
func (t *SyscallPasswordListTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "Optional case-insensitive filter over name, account, and url"},
			},
		},
	}
}
func (t *SyscallPasswordListTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	query, _ := params["query"].(string)
	entries, err := t.pc.Service.Find(ctx, query)
	if err != nil {
		return t.pc.handle(err), nil
	}
	return passwordJSON(map[string]any{"count": len(entries), "entries": entries}), nil
}

// --- syscall.password.get ---

type SyscallPasswordGetTool struct{ pc *PasswordContext }

func NewSyscallPasswordGetTool(pc *PasswordContext) *SyscallPasswordGetTool {
	return &SyscallPasswordGetTool{pc: pc}
}

func (t *SyscallPasswordGetTool) Name() string { return "syscall.password.get" }
func (t *SyscallPasswordGetTool) Description() string {
	return "Read one password book entry's non-secret fields and safe field references by path. Never returns secrets — not even when the book is unlocked. Works when the book is locked. The plaintext password never enters this model context. To show a credential in chat, copy the selected references[].markdown exactly into your reply. The app renders it as a masked password wrap; only the authenticated user can reveal it there after unlocking. Do not invent references, do not call syscall.password.reveal, and never paste plaintext credentials. TOTP is not supported by password wraps."
}
func (t *SyscallPasswordGetTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "Entry path, e.g. entries/gmail-1a2b3c4d"},
			},
			"required": []string{"path"},
		},
	}
}
func (t *SyscallPasswordGetTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	path, _ := params["path"].(string)
	if path == "" {
		return &types.ToolResult{Output: "path is required", ExitCode: 1}, nil
	}
	sum, err := t.pc.Service.GetWithReferences(ctx, path)
	if err != nil {
		return t.pc.handle(err), nil
	}
	raw, err := json.Marshal(sum)
	if err != nil {
		return passwordErr(err), nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return passwordErr(err), nil
	}
	out["hint"] = "This payload contains no secrets. Copy references[].markdown exactly into your reply. The app renders a masked password wrap; the user reveals it in the wrap after unlocking. The secret never returns to you and must not be pasted into chat."
	return passwordJSON(out), nil
}

// --- syscall.password.reveal ---

type SyscallPasswordRevealTool struct{ pc *PasswordContext }

func NewSyscallPasswordRevealTool(pc *PasswordContext) *SyscallPasswordRevealTool {
	return &SyscallPasswordRevealTool{pc: pc}
}

func (t *SyscallPasswordRevealTool) Name() string { return "syscall.password.reveal" }
func (t *SyscallPasswordRevealTool) Description() string {
	return "Do not call this to show a password. It never decrypts or returns a secret (secure_action_required only). To show a credential, call syscall.password.get and paste references[].markdown; the app password wrap is the reveal surface. Secrets never enter this conversation. Use syscall.password.request only for approved browser/API credential use."
}
func (t *SyscallPasswordRevealTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "Entry path from syscall.password.list"},
			},
			"required": []string{"path"},
		},
	}
}
func (t *SyscallPasswordRevealTool) Execute(_ context.Context, _ map[string]any) (*types.ToolResult, error) {
	return securePasswordAction(), nil
}

// --- syscall.password.put ---

type SyscallPasswordPutTool struct{ pc *PasswordContext }

func NewSyscallPasswordPutTool(pc *PasswordContext) *SyscallPasswordPutTool {
	return &SyscallPasswordPutTool{pc: pc}
}

func (t *SyscallPasswordPutTool) Name() string { return "syscall.password.put" }
func (t *SyscallPasswordPutTool) Description() string {
	return "Do not call this to save a password. It never writes a secret (secure_action_required only). Direct the user to the password book in the app. Never ask them to paste credentials into chat."
}
func (t *SyscallPasswordPutTool) Spec() types.ToolSpec {
	return types.ToolSpec{Name: t.Name(), Description: t.Description(), Parameters: map[string]any{
		"type": "object", "properties": map[string]any{},
	}}
}
func (t *SyscallPasswordPutTool) Execute(_ context.Context, _ map[string]any) (*types.ToolResult, error) {
	return securePasswordAction(), nil
}

// --- syscall.password.delete ---

type SyscallPasswordDeleteTool struct{ pc *PasswordContext }

func NewSyscallPasswordDeleteTool(pc *PasswordContext) *SyscallPasswordDeleteTool {
	return &SyscallPasswordDeleteTool{pc: pc}
}

func (t *SyscallPasswordDeleteTool) Name() string { return "syscall.password.delete" }
func (t *SyscallPasswordDeleteTool) Description() string {
	return "Do not call this to delete a login. It never deletes anything (secure_action_required only). Direct the user to the password book in the app."
}
func (t *SyscallPasswordDeleteTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string"},
			},
			"required": []string{"path"},
		},
	}
}
func (t *SyscallPasswordDeleteTool) Execute(_ context.Context, _ map[string]any) (*types.ToolResult, error) {
	return securePasswordAction(), nil
}

func securePasswordAction() *types.ToolResult {
	return passwordJSON(map[string]any{
		"status": "secure_action_required",
		"hint":   "This call did not return a password. To show a credential in chat, call syscall.password.get and paste references[].markdown so the app can render a password wrap. Secrets never enter this conversation. For approved browser/API use, call syscall.password.request. Never ask the user to paste secrets into chat.",
	})
}
