package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialogctx"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// VaultContext holds per-agent binding data for syscall.vault.* tools.
// The binding is initialized once per agent during buildToolRegistry from
// per-agent metadata (vault_tenant_id, vault_grants) + decrypted agent
// secret (GHOST_VAULT_KEY), with world YAML (WorldCfg.Vault) as fallback.
type VaultContext struct {
	Endpoint           string
	TenantID           string
	APIKey             string
	DefaultCollections []string
	// Grants lists tenant-scoped capabilities held by APIKey, e.g.
	// ["read","write","admin"]. Populated from agent metadata at provision
	// time so discover can report capabilities without a vault "whoami".
	Grants  []string
	AgentID string

	HTTP         *http.Client
	EventEmitter events.Emitter

	collMu    sync.RWMutex
	collCache map[string]string
	// collNameByID is the reverse of collCache. It exists so the restricted-
	// collection guard can map a UUID back to a name; resolveCollection accepts
	// a raw UUID without a server round-trip, so a name-only check would be
	// bypassed by an agent passing back an id it read from discover.
	collNameByID map[string]string
}

func NewVaultContext(endpoint, tenantID, apiKey string, defaultCollections []string, agentID string) *VaultContext {
	return &VaultContext{
		Endpoint:           strings.TrimRight(strings.TrimSpace(endpoint), "/"),
		TenantID:           tenantID,
		APIKey:             apiKey,
		DefaultCollections: defaultCollections,
		AgentID:            agentID,
		HTTP:               &http.Client{Timeout: 60 * time.Second},
		collCache:          map[string]string{},
		collNameByID:       map[string]string{},
	}
}

// apiURL joins the configured vault endpoint (typically …/v1) with an API path.
// Paths passed to doJSON/doBytes use the gvsvd route suffix (/tenants/… or
// /v1/tenants/…). When the endpoint already ends with /v1, a leading /v1 on
// the path is stripped so we never call …/v1/v1/tenants/… (which gvsvd 404s).
func (vc *VaultContext) apiURL(path string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	base := vc.Endpoint
	if strings.HasSuffix(base, "/v1") && strings.HasPrefix(path, "/v1/") {
		path = strings.TrimPrefix(path, "/v1")
	}
	return base + path
}

// encodePath URL-escapes each segment of a vault document path while
// preserving the "/" separators that the gvsvd router expects.
func encodePath(p string) string {
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return ""
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

func (vc *VaultContext) defaultCollection() string {
	if len(vc.DefaultCollections) > 0 {
		return vc.DefaultCollections[0]
	}
	return ""
}

func (vc *VaultContext) doJSON(ctx context.Context, method, path string, body any) (map[string]any, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, vc.apiURL(path), rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+vc.APIKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := vc.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("vault http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if len(b) == 0 {
		return nil, nil
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nonJSONBody(b, resp.Header.Get("Content-Type")), nil
	}
	return out, nil
}

// nonJSONBody wraps a response body that is not JSON. Vault returns raw bytes
// (no JSON envelope) for content=raw reads; when the document is binary — a
// PNG, PDF, or other non-text blob — those bytes are not valid UTF-8. Stuffing
// them into a tool result as a Go string produces invalid-UTF-8 / NUL-laden
// text, which downstream LLM providers (OpenAI, Anthropic) reject, failing the
// whole conversation. So we only surface the body as text when it is safe
// (valid UTF-8, no NUL); otherwise we return a compact binary descriptor the
// model can reason about without ever seeing the raw bytes.
func nonJSONBody(b []byte, contentType string) map[string]any {
	if isProbablyText(b) {
		return map[string]any{"raw": string(b)}
	}
	sum := sha256.Sum256(b)
	desc := map[string]any{
		"binary": true,
		"bytes":  len(b),
		"sha256": hex.EncodeToString(sum[:]),
		"note":   "binary content omitted; not readable as text. Use content=metadata for version info, or content=text for extracted text.",
	}
	if ct := strings.TrimSpace(contentType); ct != "" {
		desc["content_type"] = ct
	}
	return desc
}

// isProbablyText reports whether b can be safely represented as a JSON string
// value: it must be valid UTF-8 and free of NUL bytes (which some providers
// reject even inside otherwise-valid UTF-8).
func isProbablyText(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	return !bytes.ContainsRune(b, 0)
}

func (vc *VaultContext) doBytes(ctx context.Context, method, path string, body []byte, contentType string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, method, vc.apiURL(path), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+vc.APIKey)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := vc.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("vault http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if len(b) == 0 {
		return nil, nil
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nonJSONBody(b, resp.Header.Get("Content-Type")), nil
	}
	return out, nil
}

// ResolveCollectionByName resolves a collection name to its UUID.
func (vc *VaultContext) ResolveCollectionByName(ctx context.Context, name string) (string, error) {
	return vc.resolveCollection(ctx, name)
}

// DoBytes performs a raw HTTP request against the vault API.
func (vc *VaultContext) DoBytes(ctx context.Context, method, path string, body []byte, contentType string) (map[string]any, error) {
	return vc.doBytes(ctx, method, path, body, contentType)
}

// DoJSON performs a JSON HTTP request against the vault API.
func (vc *VaultContext) DoJSON(ctx context.Context, method, path string, body any) (map[string]any, error) {
	return vc.doJSON(ctx, method, path, body)
}

func (vc *VaultContext) resolveCollection(ctx context.Context, ref string) (string, error) {
	if ref == "" {
		ref = vc.defaultCollection()
	}
	if ref == "" {
		return "", fmt.Errorf("collection is required and no default configured; call syscall.vault.discover to list collections")
	}
	if isUUID(ref) {
		return ref, nil
	}
	vc.collMu.RLock()
	if id, ok := vc.collCache[ref]; ok {
		vc.collMu.RUnlock()
		return id, nil
	}
	vc.collMu.RUnlock()
	out, err := vc.doJSON(ctx, http.MethodGet, "/v1/tenants/"+vc.TenantID+"/collections", nil)
	if err != nil {
		return "", err
	}
	cs, _ := out["collections"].([]any)
	for _, raw := range cs {
		m, _ := raw.(map[string]any)
		id, name := collectionIDName(m)
		if id != "" && name != "" {
			vc.cacheCollection(name, id)
			if name == ref {
				return id, nil
			}
		}
	}
	return "", fmt.Errorf("collection %q not found", ref)
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
				return false
			}
		}
	}
	return true
}

func vaultErr(err error) *types.ToolResult {
	return &types.ToolResult{Output: fmt.Sprintf("vault: %v", err), ExitCode: 1}
}

func vaultJSON(v any) *types.ToolResult {
	b, _ := json.MarshalIndent(v, "", "  ")
	return &types.ToolResult{Output: string(b), ExitCode: 0}
}

func vaultStringish(v any) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	s = strings.TrimSpace(s)
	return s, s != ""
}

// vaultVersionStatus reports the envelope-level status and the per-version
// status separately. They can disagree — a failed write can still carry a
// version stuck at "pending" — and collapsing them hides the failure.
func vaultVersionStatus(envelope map[string]any) (envStatus, versionStatus, errMsg string) {
	if envelope == nil {
		return "", "", ""
	}
	if s, ok := vaultStringish(envelope["status"]); ok {
		envStatus = s
	}
	rawVersion := envelope["version"]
	version, _ := rawVersion.(map[string]any)
	if version == nil {
		return envStatus, "", ""
	}
	if s, ok := vaultStringish(version["Status"]); ok {
		versionStatus = s
	} else if s, ok := vaultStringish(version["status"]); ok {
		versionStatus = s
	}
	if e, ok := vaultStringish(version["Error"]); ok {
		errMsg = e
	} else if e, ok := vaultStringish(version["error"]); ok {
		errMsg = e
	}
	return envStatus, versionStatus, errMsg
}

func vaultStatusReady(status string) bool {
	return status == "" || strings.EqualFold(status, "ready")
}

func vaultWriteResult(envelope map[string]any) *types.ToolResult {
	res := vaultJSON(envelope)
	envStatus, versionStatus, errMsg := vaultVersionStatus(envelope)
	if vaultStatusReady(envStatus) && vaultStatusReady(versionStatus) {
		return res
	}
	reported := envStatus
	if reported == "" {
		reported = versionStatus
	}
	warn := fmt.Sprintf("vault write warning: document saved but indexing status=%s", reported)
	if versionStatus != "" && !strings.EqualFold(versionStatus, reported) {
		warn += fmt.Sprintf(" (version=%s)", versionStatus)
	}
	if errMsg != "" {
		warn += " (" + errMsg + ")"
	}
	warn += ". Semantic search will not find this note until indexing succeeds."
	res.Output = warn + "\n" + res.Output
	return res
}

// --- syscall.vault.search ---

type SyscallVaultSearchTool struct{ vc *VaultContext }

func NewSyscallVaultSearchTool(vc *VaultContext) *SyscallVaultSearchTool {
	return &SyscallVaultSearchTool{vc: vc}
}
func (t *SyscallVaultSearchTool) Name() string { return "syscall.vault.search" }
func (t *SyscallVaultSearchTool) Description() string {
	return "Search the vault. Modes: hybrid (default), dense, lexical, grep (substring), exact."
}
func (t *SyscallVaultSearchTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":       map[string]any{"type": "string", "description": "Search query"},
				"mode":        map[string]any{"type": "string", "enum": []string{"hybrid", "dense", "lexical", "grep", "exact"}},
				"k":           map[string]any{"type": "integer", "description": "Top K results (default 10)"},
				"collections": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Collection names; defaults to bound collections"},
				"path_prefix": map[string]any{"type": "string"},
				"return":      map[string]any{"type": "string", "enum": []string{"metadata", "full"}, "description": "metadata (default) returns snippets only; full includes full chunk text"},
			},
			"required": []string{"query"},
		},
	}
}
func (t *SyscallVaultSearchTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	query, _ := params["query"].(string)
	if query == "" {
		return &types.ToolResult{Output: "query is required", ExitCode: 1}, nil
	}
	body := map[string]any{"query": query}
	if v, ok := params["mode"].(string); ok && v != "" {
		body["mode"] = v
	}
	if v, ok := params["k"].(float64); ok && v > 0 {
		body["k"] = int(v)
	}
	if v, ok := params["path_prefix"].(string); ok && v != "" {
		body["path_prefix"] = v
	}
	if v, ok := params["return"].(string); ok && v != "" {
		body["return"] = v
	}
	// Always send an explicit, filtered collection list. An absent or empty
	// "collections" field makes gvsvd search the entire tenant, so this cannot
	// fall through to "unset" the way the pre-guard code did.
	cols, err := t.vc.allowedSearchCollections(ctx, stringSliceParam(params, "collections"))
	if err != nil {
		return vaultErr(err), nil
	}
	body["collections"] = cols
	out, err := t.vc.doJSON(ctx, http.MethodPost, "/v1/tenants/"+t.vc.TenantID+"/search", body)
	if err != nil {
		return vaultErr(err), nil
	}
	return vaultJSON(out), nil
}

// --- syscall.vault.read ---

type SyscallVaultReadTool struct{ vc *VaultContext }

func NewSyscallVaultReadTool(vc *VaultContext) *SyscallVaultReadTool {
	return &SyscallVaultReadTool{vc: vc}
}
func (t *SyscallVaultReadTool) Name() string { return "syscall.vault.read" }
func (t *SyscallVaultReadTool) Description() string {
	return "Read a document by path. content=text returns extracted text (HTML is tag-stripped, same as vault embeddings — no inline images); content=raw returns the original source bytes (use for HTML/code you intend to edit — NOT for binary files like images/PDFs, which come back as a metadata-only descriptor; oversized HTML data: URIs are omitted from the tool result); content=metadata returns version metadata only."
}
func (t *SyscallVaultReadTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"collection": map[string]any{"type": "string"},
				"path":       map[string]any{"type": "string"},
				"content":    map[string]any{"type": "string", "enum": []string{"text", "raw", "metadata"}},
			},
			"required": []string{"path"},
		},
	}
}
func (t *SyscallVaultReadTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	path, _ := params["path"].(string)
	if path == "" {
		return &types.ToolResult{Output: "path is required", ExitCode: 1}, nil
	}
	col, _ := params["collection"].(string)
	if refused := t.vc.guardCollection(ctx, col); refused != nil {
		return refused, nil
	}
	cid, err := t.vc.resolveCollection(ctx, col)
	if err != nil {
		return vaultErr(err), nil
	}
	mode, _ := params["content"].(string)
	if mode == "" {
		mode = "text"
	}
	endpoint := "/v1/tenants/" + t.vc.TenantID + "/collections/" + cid + "/paths/" + encodePath(path) + "?content=" + url.QueryEscape(mode)
	out, err := t.vc.doJSON(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return vaultErr(err), nil
	}
	if mode == "raw" {
		out = sanitizeVaultRawForAgent(out)
	}
	return vaultJSON(out), nil
}

// --- syscall.vault.write ---

type SyscallVaultWriteTool struct{ vc *VaultContext }

func NewSyscallVaultWriteTool(vc *VaultContext) *SyscallVaultWriteTool {
	return &SyscallVaultWriteTool{vc: vc}
}
func (t *SyscallVaultWriteTool) Name() string { return "syscall.vault.write" }
func (t *SyscallVaultWriteTool) Description() string {
	return "Write a document at path. wait=true blocks until indexed."
}
func (t *SyscallVaultWriteTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"collection":     map[string]any{"type": "string"},
				"path":           map[string]any{"type": "string"},
				"content":        map[string]any{"type": "string", "description": "Document body (text/markdown/html/code)"},
				"mime":           map[string]any{"type": "string", "description": "MIME type (default text/markdown)"},
				"content_format": map[string]any{"type": "string", "enum": []string{"plain", "markdown", "html", "code", "data"}, "description": "Optional content format hint (immutable per version)"},
				"wait":           map[string]any{"type": "boolean", "description": "Block until indexed (default true for agents)"},
			},
			"required": []string{"path", "content"},
		},
	}
}
func (t *SyscallVaultWriteTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	path, _ := params["path"].(string)
	content, _ := params["content"].(string)
	if path == "" || content == "" {
		return &types.ToolResult{Output: "path and content are required", ExitCode: 1}, nil
	}
	col, _ := params["collection"].(string)
	if refused := t.vc.guardCollection(ctx, col); refused != nil {
		return refused, nil
	}
	cid, err := t.vc.resolveCollection(ctx, col)
	if err != nil {
		return vaultErr(err), nil
	}
	mime, _ := params["mime"].(string)
	if mime == "" {
		mime = "text/markdown"
	}
	wait := true
	if v, ok := params["wait"].(bool); ok {
		wait = v
	}
	q := url.Values{}
	q.Set("mime", mime)
	if v, ok := params["content_format"].(string); ok && v != "" {
		q.Set("content_format", v)
	}
	if wait {
		q.Set("wait", "true")
	}
	endpoint := "/v1/tenants/" + t.vc.TenantID + "/collections/" + cid + "/paths/" + encodePath(path) + "?" + q.Encode()
	out, err := t.vc.doBytes(ctx, http.MethodPost, endpoint, []byte(content), mime)
	if err != nil {
		return vaultErr(err), nil
	}
	if wait {
		return vaultWriteResult(out), nil
	}
	return vaultJSON(out), nil
}

// --- syscall.vault.list ---

type SyscallVaultListTool struct{ vc *VaultContext }

func NewSyscallVaultListTool(vc *VaultContext) *SyscallVaultListTool {
	return &SyscallVaultListTool{vc: vc}
}
func (t *SyscallVaultListTool) Name() string { return "syscall.vault.list" }
func (t *SyscallVaultListTool) Description() string {
	return "List documents in a collection by path prefix."
}
func (t *SyscallVaultListTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"collection": map[string]any{"type": "string"},
				"prefix":     map[string]any{"type": "string"},
			},
		},
	}
}
func (t *SyscallVaultListTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	col, _ := params["collection"].(string)
	if refused := t.vc.guardCollection(ctx, col); refused != nil {
		return refused, nil
	}
	cid, err := t.vc.resolveCollection(ctx, col)
	if err != nil {
		return vaultErr(err), nil
	}
	endpoint := "/v1/tenants/" + t.vc.TenantID + "/collections/" + cid + "/list"
	if pf, _ := params["prefix"].(string); pf != "" {
		endpoint += "?prefix=" + url.QueryEscape(pf)
	}
	out, err := t.vc.doJSON(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return vaultErr(err), nil
	}
	return vaultJSON(out), nil
}

// --- syscall.vault.propose ---

type SyscallVaultProposeTool struct{ vc *VaultContext }

func NewSyscallVaultProposeTool(vc *VaultContext) *SyscallVaultProposeTool {
	return &SyscallVaultProposeTool{vc: vc}
}
func (t *SyscallVaultProposeTool) Name() string { return "syscall.vault.propose" }
func (t *SyscallVaultProposeTool) Description() string {
	return "Stage vault edits for user review (create/update/delete/rename). Does not index until the user commits in the app."
}
func (t *SyscallVaultProposeTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"dialog_id":  map[string]any{"type": "string", "description": "Active dialog id (optional if bound to channel)"},
				"collection": map[string]any{"type": "string"},
				"ops": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"op":             map[string]any{"type": "string", "enum": []string{"create", "update", "delete", "rename"}},
							"path":           map[string]any{"type": "string"},
							"to_path":        map[string]any{"type": "string", "description": "Destination path for rename ops"},
							"content":        map[string]any{"type": "string"},
							"mime":           map[string]any{"type": "string"},
							"content_format": map[string]any{"type": "string", "enum": []string{"plain", "markdown", "html", "code", "data"}},
						},
						"required": []string{"op", "path"},
					},
				},
			},
			"required": []string{"ops"},
		},
	}
}
func (t *SyscallVaultProposeTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	dialogID, _ := params["dialog_id"].(string)
	if dialogID == "" {
		dialogID = dialogctx.From(ctx)
	}
	if dialogID == "" {
		return &types.ToolResult{Output: "dialog_id is required (pass explicitly or bind to a dialog channel)", ExitCode: 1}, nil
	}
	rawOps, _ := params["ops"].([]any)
	if len(rawOps) == 0 {
		return &types.ToolResult{Output: "ops is required", ExitCode: 1}, nil
	}
	col, _ := params["collection"].(string)
	if refused := t.vc.guardCollection(ctx, col); refused != nil {
		return refused, nil
	}
	cid, err := t.vc.resolveCollection(ctx, col)
	if err != nil {
		return vaultErr(err), nil
	}
	ops := make([]map[string]any, 0, len(rawOps))
	for _, raw := range rawOps {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		op := map[string]any{
			"op":   m["op"],
			"path": m["path"],
		}
		if v, ok := m["to_path"].(string); ok && v != "" {
			op["to_path"] = v
		}
		if v, ok := m["content"].(string); ok {
			op["content"] = v
		}
		if v, ok := m["mime"].(string); ok && v != "" {
			op["mime"] = v
		}
		if v, ok := m["content_format"].(string); ok && v != "" {
			op["content_format"] = v
		}
		ops = append(ops, op)
	}
	body := map[string]any{
		"collection_id": cid,
		"agent_id":      t.vc.AgentID,
		"ops":           ops,
	}
	endpoint := "/v1/tenants/" + t.vc.TenantID + "/dialogs/" + url.PathEscape(dialogID) + "/proposals"
	out, err := t.vc.doJSON(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return vaultErr(err), nil
	}
	if t.vc.EventEmitter != nil {
		t.vc.EventEmitter.Emit(ctx, &types.Event{
			ID:         types.NewEventID(),
			AgentID:    t.vc.AgentID,
			Kind:       types.EventKindVaultProposal,
			Importance: types.ImportanceHigh,
			Timestamp:  time.Now(),
			Data: map[string]any{
				"dialog_id":   dialogID,
				"proposal_id": out["proposal_id"],
				"paths":       out["paths"],
				"op_types":    out["op_types"],
			},
		})
	}
	return vaultJSON(out), nil
}

// --- syscall.vault.read_draft ---

type SyscallVaultReadDraftTool struct{ vc *VaultContext }

func NewSyscallVaultReadDraftTool(vc *VaultContext) *SyscallVaultReadDraftTool {
	return &SyscallVaultReadDraftTool{vc: vc}
}
func (t *SyscallVaultReadDraftTool) Name() string { return "syscall.vault.read_draft" }
func (t *SyscallVaultReadDraftTool) Description() string {
	return "Read the active staged draft for a path in the current dialog. Returns 404 if none."
}
func (t *SyscallVaultReadDraftTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"dialog_id":  map[string]any{"type": "string"},
				"collection": map[string]any{"type": "string"},
				"path":       map[string]any{"type": "string"},
				"content":    map[string]any{"type": "string", "enum": []string{"text", "raw", "metadata"}},
			},
			"required": []string{"path"},
		},
	}
}
func (t *SyscallVaultReadDraftTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	path, _ := params["path"].(string)
	if path == "" {
		return &types.ToolResult{Output: "path is required", ExitCode: 1}, nil
	}
	dialogID, _ := params["dialog_id"].(string)
	if dialogID == "" {
		dialogID = dialogctx.From(ctx)
	}
	if dialogID == "" {
		return &types.ToolResult{Output: "dialog_id is required", ExitCode: 1}, nil
	}
	col, _ := params["collection"].(string)
	if refused := t.vc.guardCollection(ctx, col); refused != nil {
		return refused, nil
	}
	cid, err := t.vc.resolveCollection(ctx, col)
	if err != nil {
		return vaultErr(err), nil
	}
	mode, _ := params["content"].(string)
	if mode == "" {
		mode = "text"
	}
	endpoint := "/v1/tenants/" + t.vc.TenantID + "/dialogs/" + url.PathEscape(dialogID) +
		"/collections/" + cid + "/paths/" + encodePath(path) + "?content=" + url.QueryEscape(mode)
	out, err := t.vc.doJSON(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return vaultErr(err), nil
	}
	return vaultJSON(out), nil
}

// --- syscall.vault.delete ---

type SyscallVaultDeleteTool struct{ vc *VaultContext }

func NewSyscallVaultDeleteTool(vc *VaultContext) *SyscallVaultDeleteTool {
	return &SyscallVaultDeleteTool{vc: vc}
}
func (t *SyscallVaultDeleteTool) Name() string { return "syscall.vault.delete" }
func (t *SyscallVaultDeleteTool) Description() string {
	return "Soft-delete a document at path. The vault GC removes blobs after the retention grace window."
}
func (t *SyscallVaultDeleteTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"collection": map[string]any{"type": "string"},
				"path":       map[string]any{"type": "string"},
			},
			"required": []string{"path"},
		},
	}
}
func (t *SyscallVaultDeleteTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	path, _ := params["path"].(string)
	if path == "" {
		return &types.ToolResult{Output: "path is required", ExitCode: 1}, nil
	}
	col, _ := params["collection"].(string)
	if refused := t.vc.guardCollection(ctx, col); refused != nil {
		return refused, nil
	}
	cid, err := t.vc.resolveCollection(ctx, col)
	if err != nil {
		return vaultErr(err), nil
	}
	endpoint := "/v1/tenants/" + t.vc.TenantID + "/collections/" + cid + "/paths/" + encodePath(path)
	if _, err := t.vc.doJSON(ctx, http.MethodDelete, endpoint, nil); err != nil {
		return vaultErr(err), nil
	}
	return &types.ToolResult{Output: fmt.Sprintf("vault: %s deleted", path), ExitCode: 0}, nil
}

// --- syscall.vault.discover ---

type SyscallVaultDiscoverTool struct{ vc *VaultContext }

func NewSyscallVaultDiscoverTool(vc *VaultContext) *SyscallVaultDiscoverTool {
	return &SyscallVaultDiscoverTool{vc: vc}
}
func (t *SyscallVaultDiscoverTool) Name() string { return "syscall.vault.discover" }
func (t *SyscallVaultDiscoverTool) Description() string {
	return "Discover the bound vault tenant and collections the agent can use. Returns {tenant_id, grants, default_collection, collections: [{name, id, capabilities}]}."
}
func (t *SyscallVaultDiscoverTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}
func (t *SyscallVaultDiscoverTool) Execute(ctx context.Context, _ map[string]any) (*types.ToolResult, error) {
	out, err := t.vc.doJSON(ctx, http.MethodGet, "/v1/tenants/"+t.vc.TenantID+"/collections", nil)
	if err != nil {
		return vaultErr(err), nil
	}
	caps := vc_capabilities(t.vc)
	rawCols, _ := out["collections"].([]any)
	cols := make([]map[string]any, 0, len(rawCols))
	for _, raw := range rawCols {
		m, _ := raw.(map[string]any)
		id, name := collectionIDName(m)
		if id == "" || name == "" {
			continue
		}
		// Cache before filtering: the runtime's own callers resolve
		// __agent_config and __user_skills by name through this same context,
		// and a warm cache saves them a round-trip.
		t.vc.cacheCollection(name, id)
		// Omit restricted collections rather than listing them as reachable.
		// Discover is the agent's map of the vault, and a recall skill told to
		// "search every collection you can reach" will faithfully search
		// whatever appears here. Listing the password book and then refusing
		// reads of it would produce a confusing dead end; not listing it is the
		// honest answer, since it is genuinely not reachable this way.
		if isRestrictedCollectionName(name) {
			continue
		}
		cols = append(cols, map[string]any{
			"name":         name,
			"id":           id,
			"capabilities": caps,
		})
	}
	resp := map[string]any{
		"tenant_id":          t.vc.TenantID,
		"grants":             caps,
		"default_collection": t.vc.defaultCollection(),
		"collections":        cols,
	}
	return vaultJSON(resp), nil
}

// vc_capabilities returns the effective grant list to report to discover
// callers. Empty grants means the binding is operator/world-shared and is
// treated as full access for backward compatibility.
func vc_capabilities(vc *VaultContext) []string {
	if len(vc.Grants) > 0 {
		out := make([]string, len(vc.Grants))
		copy(out, vc.Grants)
		return out
	}
	return []string{"read", "write", "admin"}
}
