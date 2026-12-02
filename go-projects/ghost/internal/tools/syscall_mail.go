package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// syscall.mail.* is the universal agent-mail capability. Every agent with a
// mailbox talks to the same /inbox/* API, so mail is modeled once here over a role:"mail"
// connection. The bk_ mail key is injected by the connection — the LLM never
// supplies auth. The engine knows "email", not any specific business.
//
// The tools bind to the agent's mail connection via ConnectionContext.ByRole
// ("mail"), falling back to a connection named "mail".

const mailRole = "mail"

// mailConn resolves the agent's mail connection or returns a typed error result.
func mailConn(cc *ConnectionContext) (*Connection, *types.ToolResult) {
	if cc == nil {
		return nil, connErr(&ConnectionError{Conn: mailRole})
	}
	conn, ok := cc.ByRole(mailRole)
	if !ok {
		return nil, connErr(&ConnectionError{Conn: mailRole, Available: cc.Names()})
	}
	return conn, nil
}

// mailDo performs the request and formats the HTTP result.
func mailDo(ctx context.Context, cc *ConnectionContext, conn *Connection, method, path string, body any) *types.ToolResult {
	var raw []byte
	ct := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return connErr(err)
		}
		raw = b
		ct = "application/json"
	}
	status, respBody, err := cc.Do(ctx, conn, method, path, raw, ct, nil)
	if err != nil {
		return connErr(err)
	}
	return connResult(status, respBody)
}

func mailStringParam(params map[string]any, key string) string {
	s, _ := params[key].(string)
	return strings.TrimSpace(s)
}

// --- syscall.mail.list_inbox ---

type SyscallMailListInboxTool struct{ cc *ConnectionContext }

func NewSyscallMailListInboxTool(cc *ConnectionContext) *SyscallMailListInboxTool {
	return &SyscallMailListInboxTool{cc: cc}
}
func (t *SyscallMailListInboxTool) Name() string { return "syscall.mail.list_inbox" }
func (t *SyscallMailListInboxTool) Description() string {
	return "List inbox emails. Filter by status (unread/read/replied/archived), handle, limit, offset. Auth is injected server-side."
}
func (t *SyscallMailListInboxTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"status": map[string]any{"type": "string", "enum": []string{"unread", "read", "replied", "archived"}, "description": "Status filter (default unread)"},
				"handle": map[string]any{"type": "string", "description": "Recipient handle/address filter"},
				"limit":  map[string]any{"type": "integer", "description": "Max results (<=100)"},
				"offset": map[string]any{"type": "integer", "description": "Pagination offset"},
			},
		},
	}
}
func (t *SyscallMailListInboxTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	conn, errResult := mailConn(t.cc)
	if errResult != nil {
		return errResult, nil
	}
	q := url.Values{}
	status := mailStringParam(params, "status")
	if status == "" {
		status = "unread"
	}
	q.Set("status", status)
	if h := mailStringParam(params, "handle"); h != "" {
		q.Set("handle", h)
	}
	if v, ok := params["limit"].(float64); ok && v > 0 {
		q.Set("limit", fmt.Sprintf("%d", int(v)))
	}
	if v, ok := params["offset"].(float64); ok && v > 0 {
		q.Set("offset", fmt.Sprintf("%d", int(v)))
	}
	return mailDo(ctx, t.cc, conn, "GET", "/inbox/?"+q.Encode(), nil), nil
}

// --- syscall.mail.get_email ---

type SyscallMailGetEmailTool struct{ cc *ConnectionContext }

func NewSyscallMailGetEmailTool(cc *ConnectionContext) *SyscallMailGetEmailTool {
	return &SyscallMailGetEmailTool{cc: cc}
}
func (t *SyscallMailGetEmailTool) Name() string { return "syscall.mail.get_email" }
func (t *SyscallMailGetEmailTool) Description() string {
	return "Get a single email by id, including body, sender, subject, and attachment metadata."
}
func (t *SyscallMailGetEmailTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{"id": map[string]any{"type": "string", "description": "Email id"}},
			"required":   []string{"id"},
		},
	}
}
func (t *SyscallMailGetEmailTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	conn, errResult := mailConn(t.cc)
	if errResult != nil {
		return errResult, nil
	}
	id := mailStringParam(params, "id")
	if id == "" {
		return &types.ToolResult{Output: "id is required", ExitCode: 1}, nil
	}
	return mailDo(ctx, t.cc, conn, "GET", "/inbox/"+url.PathEscape(id), nil), nil
}

// --- syscall.mail.get_thread ---

type SyscallMailGetThreadTool struct{ cc *ConnectionContext }

func NewSyscallMailGetThreadTool(cc *ConnectionContext) *SyscallMailGetThreadTool {
	return &SyscallMailGetThreadTool{cc: cc}
}
func (t *SyscallMailGetThreadTool) Name() string { return "syscall.mail.get_thread" }
func (t *SyscallMailGetThreadTool) Description() string {
	return "Get a thread by id with all messages (inbound + outbound) in chronological order. Use to check for prior outbound before replying."
}
func (t *SyscallMailGetThreadTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{"thread_id": map[string]any{"type": "string", "description": "Thread id"}},
			"required":   []string{"thread_id"},
		},
	}
}
func (t *SyscallMailGetThreadTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	conn, errResult := mailConn(t.cc)
	if errResult != nil {
		return errResult, nil
	}
	id := mailStringParam(params, "thread_id")
	if id == "" {
		return &types.ToolResult{Output: "thread_id is required", ExitCode: 1}, nil
	}
	return mailDo(ctx, t.cc, conn, "GET", "/inbox/threads/"+url.PathEscape(id), nil), nil
}

// --- syscall.mail.list_threads ---

type SyscallMailListThreadsTool struct{ cc *ConnectionContext }

func NewSyscallMailListThreadsTool(cc *ConnectionContext) *SyscallMailListThreadsTool {
	return &SyscallMailListThreadsTool{cc: cc}
}
func (t *SyscallMailListThreadsTool) Name() string { return "syscall.mail.list_threads" }
func (t *SyscallMailListThreadsTool) Description() string {
	return "List inbox threads."
}
func (t *SyscallMailListThreadsTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
	}
}
func (t *SyscallMailListThreadsTool) Execute(ctx context.Context, _ map[string]any) (*types.ToolResult, error) {
	conn, errResult := mailConn(t.cc)
	if errResult != nil {
		return errResult, nil
	}
	return mailDo(ctx, t.cc, conn, "GET", "/inbox/threads", nil), nil
}

// --- syscall.mail.reply ---

// SyscallMailReplyTool carries a VaultContext for attachments. vc may be nil:
// registration is gated on the mail connection alone, so an agent with mail but
// no vault keeps a working reply and is told what is missing only if it asks
// for an attachment.
type SyscallMailReplyTool struct {
	cc *ConnectionContext
	vc *VaultContext
}

func NewSyscallMailReplyTool(cc *ConnectionContext, vc *VaultContext) *SyscallMailReplyTool {
	return &SyscallMailReplyTool{cc: cc, vc: vc}
}
func (t *SyscallMailReplyTool) Name() string { return "syscall.mail.reply" }
func (t *SyscallMailReplyTool) Description() string {
	return "Reply to an email by id. Threading headers are set automatically and the original is marked replied. Attach vault documents with 'attachments'."
}
func (t *SyscallMailReplyTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":          map[string]any{"type": "string", "description": "Email id to reply to"},
				"text_body":   map[string]any{"type": "string", "description": "Plain-text reply body"},
				"html_body":   map[string]any{"type": "string", "description": "Optional HTML reply body"},
				"attachments": mailAttachmentsSpec(),
			},
			"required": []string{"id", "text_body"},
		},
	}
}
func (t *SyscallMailReplyTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	conn, errResult := mailConn(t.cc)
	if errResult != nil {
		return errResult, nil
	}
	id := mailStringParam(params, "id")
	textBody := mailStringParam(params, "text_body")
	if id == "" || textBody == "" {
		return &types.ToolResult{Output: "id and text_body are required", ExitCode: 1}, nil
	}
	body := map[string]any{"text_body": textBody}
	if h := mailStringParam(params, "html_body"); h != "" {
		body["html_body"] = h
	} else {
		body["html_body"] = nil
	}
	attachments, attachErr := resolveVaultAttachments(ctx, t.vc, params["attachments"])
	if attachErr != nil {
		return attachErr, nil
	}
	if len(attachments) > 0 {
		body["attachments"] = attachments
	}
	return mailDo(ctx, t.cc, conn, "POST", "/inbox/"+url.PathEscape(id)+"/reply", body), nil
}

// --- syscall.mail.send ---

// SyscallMailSendTool carries a VaultContext for attachments; see
// SyscallMailReplyTool for why vc is allowed to be nil.
type SyscallMailSendTool struct {
	cc *ConnectionContext
	vc *VaultContext
}

func NewSyscallMailSendTool(cc *ConnectionContext, vc *VaultContext) *SyscallMailSendTool {
	return &SyscallMailSendTool{cc: cc, vc: vc}
}
func (t *SyscallMailSendTool) Name() string { return "syscall.mail.send" }
func (t *SyscallMailSendTool) Description() string {
	return "Send a new outbound email from the mailbox. Use syscall.mail.reply for an existing thread. Attach vault documents with 'attachments'."
}
func (t *SyscallMailSendTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"to":          map[string]any{"type": "string", "description": "Recipient email address"},
				"subject":     map[string]any{"type": "string", "description": "Subject line"},
				"text_body":   map[string]any{"type": "string", "description": "Plain-text body"},
				"html_body":   map[string]any{"type": "string", "description": "Optional HTML body"},
				"from_handle": map[string]any{"type": "string", "description": "Optional sender alias handle — the local-part only (e.g. \"support\"), not a full address. Platform accounts only."},
				"attachments": mailAttachmentsSpec(),
			},
			"required": []string{"to", "subject", "text_body"},
		},
	}
}
func (t *SyscallMailSendTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	conn, errResult := mailConn(t.cc)
	if errResult != nil {
		return errResult, nil
	}
	to := mailStringParam(params, "to")
	subject := mailStringParam(params, "subject")
	textBody := mailStringParam(params, "text_body")
	if to == "" || subject == "" || textBody == "" {
		return &types.ToolResult{Output: "to, subject and text_body are required", ExitCode: 1}, nil
	}
	body := map[string]any{"to": to, "subject": subject, "text_body": textBody}
	if h := mailStringParam(params, "html_body"); h != "" {
		body["html_body"] = h
	} else {
		body["html_body"] = nil
	}
	// The server field is from_handle (SendEmailRequest); it wants a bare
	// local-part, not an address. Pydantic ignores unknown keys, so sending
	// from_address here failed silently — no error, and the mail went out from
	// the primary address instead of the alias.
	if f := mailStringParam(params, "from_handle"); f != "" {
		body["from_handle"] = f
	}
	attachments, attachErr := resolveVaultAttachments(ctx, t.vc, params["attachments"])
	if attachErr != nil {
		return attachErr, nil
	}
	if len(attachments) > 0 {
		body["attachments"] = attachments
	}
	return mailDo(ctx, t.cc, conn, "POST", "/inbox/send", body), nil
}

// --- syscall.mail.update_status ---

type SyscallMailUpdateStatusTool struct{ cc *ConnectionContext }

func NewSyscallMailUpdateStatusTool(cc *ConnectionContext) *SyscallMailUpdateStatusTool {
	return &SyscallMailUpdateStatusTool{cc: cc}
}
func (t *SyscallMailUpdateStatusTool) Name() string { return "syscall.mail.update_status" }
func (t *SyscallMailUpdateStatusTool) Description() string {
	return "Update an email's status (read/replied/archived/unread) by id."
}
func (t *SyscallMailUpdateStatusTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":     map[string]any{"type": "string", "description": "Email id"},
				"status": map[string]any{"type": "string", "enum": []string{"unread", "read", "replied", "archived"}, "description": "New status"},
			},
			"required": []string{"id", "status"},
		},
	}
}
func (t *SyscallMailUpdateStatusTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	conn, errResult := mailConn(t.cc)
	if errResult != nil {
		return errResult, nil
	}
	id := mailStringParam(params, "id")
	status := mailStringParam(params, "status")
	if id == "" || status == "" {
		return &types.ToolResult{Output: "id and status are required", ExitCode: 1}, nil
	}
	return mailDo(ctx, t.cc, conn, "PATCH", "/inbox/"+url.PathEscape(id), map[string]any{"status": status}), nil
}

// --- syscall.mail.get_attachment ---

// SyscallMailGetAttachmentTool saves one inbound attachment into the vault.
//
// The server returns the file as base64 in a JSON envelope. That envelope must
// not become the tool result — a 2 MB PDF is 2.7 MB of base64, which would
// swamp the context window and, once decoded characters land in a message, be
// rejected outright by the provider. So the bytes go straight from the mail
// response into the vault, and the model gets a path.
type SyscallMailGetAttachmentTool struct {
	cc *ConnectionContext
	vc *VaultContext
}

func NewSyscallMailGetAttachmentTool(cc *ConnectionContext, vc *VaultContext) *SyscallMailGetAttachmentTool {
	return &SyscallMailGetAttachmentTool{cc: cc, vc: vc}
}
func (t *SyscallMailGetAttachmentTool) Name() string { return "syscall.mail.get_attachment" }
func (t *SyscallMailGetAttachmentTool) Description() string {
	return "Save one attachment from an inbound email into the vault and return its path. " +
		"Take the index from attachment_meta in syscall.mail.get_email. The bytes are written server-side " +
		"and never enter this conversation; read the saved document with syscall.vault.read if it is text."
}
func (t *SyscallMailGetAttachmentTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":         map[string]any{"type": "string", "description": "Email id the attachment belongs to"},
				"index":      map[string]any{"type": "integer", "description": "Zero-based position in the email's attachment_meta list"},
				"collection": map[string]any{"type": "string", "description": "Vault collection to save into; defaults to the agent's default collection"},
				"path":       map[string]any{"type": "string", "description": "Vault path to save at; defaults to mail/{id}/{filename}"},
			},
			"required": []string{"id", "index"},
		},
	}
}

func (t *SyscallMailGetAttachmentTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	conn, errResult := mailConn(t.cc)
	if errResult != nil {
		return errResult, nil
	}
	if t.vc == nil {
		return &types.ToolResult{
			Output:   "mail: saving an attachment requires a vault binding; this agent has none.",
			ExitCode: 1,
		}, nil
	}
	id := mailStringParam(params, "id")
	if id == "" {
		return &types.ToolResult{Output: "id is required", ExitCode: 1}, nil
	}
	idxFloat, ok := params["index"].(float64)
	if !ok || idxFloat < 0 {
		return &types.ToolResult{Output: "index is required and must be a non-negative integer", ExitCode: 1}, nil
	}
	index := int(idxFloat)

	// cc.Do rather than mailDo: mailDo formats the response into a ToolResult,
	// which is exactly what must not happen to a base64 payload.
	endpoint := fmt.Sprintf("/inbox/%s/attachments/%d", url.PathEscape(id), index)
	status, respBody, err := t.cc.Do(ctx, conn, "GET", endpoint, nil, "", nil)
	if err != nil {
		return connErr(err), nil
	}
	if status/100 != 2 {
		return connResult(status, respBody), nil
	}
	var payload struct {
		Filename      string `json:"filename"`
		ContentType   string `json:"content_type"`
		ContentBase64 string `json:"content_base64"`
	}
	if err := json.Unmarshal(respBody, &payload); err != nil {
		return connErr(fmt.Errorf("mail: could not parse attachment response: %w", err)), nil
	}
	data, err := base64.StdEncoding.DecodeString(payload.ContentBase64)
	if err != nil {
		return connErr(fmt.Errorf("mail: attachment content was not valid base64: %w", err)), nil
	}

	collection := mailStringParam(params, "collection")
	if refused := t.vc.guardCollection(ctx, collection); refused != nil {
		return refused, nil
	}
	cid, err := t.vc.resolveCollection(ctx, collection)
	if err != nil {
		return vaultErr(err), nil
	}

	filename := strings.TrimSpace(payload.Filename)
	if filename == "" {
		filename = fmt.Sprintf("attachment-%d", index)
	}
	savePath := mailStringParam(params, "path")
	if savePath == "" {
		// Namespaced under mail/ so inbound files never collide with the user's
		// own notes and stay easy to find later.
		savePath = fmt.Sprintf("mail/%s/%s", id, filename)
	}
	if err := t.vc.putRawDoc(ctx, cid, savePath, payload.ContentType, data); err != nil {
		return vaultErr(err), nil
	}
	return connJSON(map[string]any{
		"saved":        true,
		"collection":   collection,
		"path":         savePath,
		"filename":     filename,
		"content_type": payload.ContentType,
		"bytes":        len(data),
	}), nil
}
