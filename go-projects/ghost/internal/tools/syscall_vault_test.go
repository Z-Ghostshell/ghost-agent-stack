package tools_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

const testTenant = "t-1"

// newVaultStub spins up an httptest server that captures the most recent
// request (method, URL, decoded JSON body) so tests can assert on what the
// syscall.vault.* tools actually send to gvsvd.
type vaultStub struct {
	server   *httptest.Server
	method   string
	url      string // escaped path (preserves %20 etc.)
	rawQuery string
	body     map[string]any
	rawBody  string
	respond  func(w http.ResponseWriter, r *http.Request)
}

func newVaultStub(t *testing.T) *vaultStub {
	t.Helper()
	s := &vaultStub{}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.method = r.Method
		s.url = r.URL.EscapedPath()
		s.rawQuery = r.URL.RawQuery
		raw, _ := io.ReadAll(r.Body)
		s.rawBody = string(raw)
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &s.body)
		}
		if s.respond != nil {
			s.respond(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(s.server.Close)
	return s
}

func newCtx(stub *vaultStub, defaults ...string) *tools.VaultContext {
	vc := tools.NewVaultContext(stub.server.URL, testTenant, "bearer-key", defaults, "agent-1")
	return vc
}

// --- discover ---

func TestVaultDiscover_EndpointIncludesV1Prefix(t *testing.T) {
	stub := newVaultStub(t)
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"collections":[{"ID":"col-aaaa","Name":"notes"}]}`))
	}
	vc := tools.NewVaultContext(stub.server.URL+"/v1", testTenant, "bearer-key", []string{"notes"}, "agent-1")

	res, err := tools.NewSyscallVaultDiscoverTool(vc).Execute(context.Background(), nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("discover exec failed: err=%v exit=%d out=%q", err, res.ExitCode, res.Output)
	}
	if stub.url != "/v1/tenants/"+testTenant+"/collections" {
		t.Fatalf("expected GET /v1/tenants/.../collections, got %s", stub.url)
	}
}

func TestVaultDiscover_PopulatesCollCacheAndReturnsCapabilities(t *testing.T) {
	stub := newVaultStub(t)
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"collections":[
			{"ID":"col-aaaa","Name":"notes"},
			{"id":"col-bbbb","name":"reference"}
		]}`))
	}
	vc := newCtx(stub, "notes")
	vc.Grants = []string{"read", "write"}

	res, err := tools.NewSyscallVaultDiscoverTool(vc).Execute(context.Background(), nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("discover exec failed: err=%v exit=%d out=%q", err, res.ExitCode, res.Output)
	}
	if !strings.Contains(stub.url, "/v1/tenants/"+testTenant+"/collections") {
		t.Fatalf("expected GET /v1/tenants/.../collections, got %s", stub.url)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.Output), &out); err != nil {
		t.Fatalf("discover output not json: %v", err)
	}
	if out["tenant_id"] != testTenant {
		t.Errorf("tenant_id = %v, want %s", out["tenant_id"], testTenant)
	}
	if out["default_collection"] != "notes" {
		t.Errorf("default_collection = %v, want notes", out["default_collection"])
	}
	cols, _ := out["collections"].([]any)
	if len(cols) != 2 {
		t.Fatalf("collections = %d, want 2", len(cols))
	}
	first, _ := cols[0].(map[string]any)
	caps, _ := first["capabilities"].([]any)
	if len(caps) != 2 || caps[0] != "read" || caps[1] != "write" {
		t.Errorf("capabilities = %v, want [read write]", caps)
	}
}

func TestVaultDiscover_EmptyGrantsReportsFullAccess(t *testing.T) {
	stub := newVaultStub(t)
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"collections":[{"ID":"col-aaaa","Name":"notes"}]}`))
	}
	vc := newCtx(stub) // no defaults, no grants

	res, _ := tools.NewSyscallVaultDiscoverTool(vc).Execute(context.Background(), nil)
	var out map[string]any
	_ = json.Unmarshal([]byte(res.Output), &out)
	grants, _ := out["grants"].([]any)
	if len(grants) != 3 {
		t.Fatalf("legacy grants = %v, want [read write admin]", grants)
	}
}

// --- search return=full pass-through ---

func TestVaultSearch_ReturnFullForwardedInBody(t *testing.T) {
	stub := newVaultStub(t)
	vc := newCtx(stub, "notes")
	_, err := tools.NewSyscallVaultSearchTool(vc).Execute(context.Background(), map[string]any{
		"query":  "q3 budget",
		"return": "full",
	})
	if err != nil {
		t.Fatalf("search exec failed: %v", err)
	}
	if stub.method != http.MethodPost {
		t.Errorf("method = %s, want POST", stub.method)
	}
	if stub.body["return"] != "full" {
		t.Errorf("body.return = %v, want full", stub.body["return"])
	}
	if stub.body["query"] != "q3 budget" {
		t.Errorf("body.query = %v", stub.body["query"])
	}
}

func TestVaultSearch_DefaultsCollectionsFromBinding(t *testing.T) {
	stub := newVaultStub(t)
	vc := newCtx(stub, "notes", "archive")
	_, _ = tools.NewSyscallVaultSearchTool(vc).Execute(context.Background(), map[string]any{"query": "x"})
	cols, _ := stub.body["collections"].([]any)
	if len(cols) != 2 || cols[0] != "notes" {
		t.Errorf("expected default collections forwarded, got %v", cols)
	}
}

// --- write: path encoding + content_format ---

func TestVaultWrite_PathEncodedPerSegment(t *testing.T) {
	stub := newVaultStub(t)
	// Pre-cache "notes" → "col-aaaa" so write doesn't hit collections endpoint.
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/collections") && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"collections":[{"ID":"col-aaaa","Name":"notes"}]}`))
			return
		}
		stub.method = r.Method
		stub.url = r.URL.EscapedPath()
		stub.rawQuery = r.URL.RawQuery
		raw, _ := io.ReadAll(r.Body)
		stub.rawBody = string(raw)
		_, _ = w.Write([]byte(`{"status":"ready"}`))
	}
	vc := newCtx(stub, "notes")

	_, err := tools.NewSyscallVaultWriteTool(vc).Execute(context.Background(), map[string]any{
		"path":           "inbox/2026-06-01 q3 plan.md",
		"content":        "hello",
		"content_format": "markdown",
	})
	if err != nil {
		t.Fatalf("write exec failed: %v", err)
	}
	// Path separators preserved; spaces encoded.
	if !strings.Contains(stub.url, "/paths/inbox/2026-06-01%20q3%20plan.md") {
		t.Errorf("write URL = %s, want path-escaped segments preserving /", stub.url)
	}
	if !strings.Contains(stub.rawQuery, "content_format=markdown") {
		t.Errorf("query = %s, missing content_format", stub.rawQuery)
	}
	if !strings.Contains(stub.rawQuery, "wait=true") {
		t.Errorf("query = %s, expected wait=true default", stub.rawQuery)
	}
}

func TestVaultWrite_WarnsWhenIndexingFailed(t *testing.T) {
	stub := newVaultStub(t)
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/collections") && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"collections":[{"ID":"col-aaaa","Name":"notes"}]}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"document": {"Path": "inbox/note.md"},
			"version": {"Status": "failed", "Error": "embed: embedding API key not configured"}
		}`))
	}
	vc := newCtx(stub, "notes")
	res, err := tools.NewSyscallVaultWriteTool(vc).Execute(context.Background(), map[string]any{
		"path":    "inbox/note.md",
		"content": "hello",
	})
	if err != nil {
		t.Fatalf("write exec failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("exit = %d, want 0 (warning, not hard fail)", res.ExitCode)
	}
	if !strings.Contains(res.Output, "indexing status=failed") {
		t.Fatalf("missing indexing warning: %s", res.Output)
	}
	if !strings.Contains(res.Output, "embedding API key not configured") {
		t.Fatalf("missing embed error: %s", res.Output)
	}
}

// A failed envelope must not be masked by a version still sitting at "pending".
func TestVaultWrite_EnvelopeFailureBeatsPendingVersion(t *testing.T) {
	stub := newVaultStub(t)
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/collections") && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"collections":[{"ID":"col-aaaa","Name":"notes"}]}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"status": "failed",
			"document": {"Path": "inbox/note.md"},
			"version": {"Status": "pending"}
		}`))
	}
	vc := newCtx(stub, "notes")
	res, err := tools.NewSyscallVaultWriteTool(vc).Execute(context.Background(), map[string]any{
		"path":    "inbox/note.md",
		"content": "hello",
	})
	if err != nil {
		t.Fatalf("write exec failed: %v", err)
	}
	if !strings.Contains(res.Output, "indexing status=failed") {
		t.Fatalf("envelope failure not reported: %s", res.Output)
	}
	if !strings.Contains(res.Output, "version=pending") {
		t.Fatalf("version status not reported alongside: %s", res.Output)
	}
}

// --- read: path encoded segment-wise ---

func TestVaultRead_PathEncoded(t *testing.T) {
	stub := newVaultStub(t)
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/collections") && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"collections":[{"ID":"col-aaaa","Name":"notes"}]}`))
			return
		}
		stub.method = r.Method
		stub.url = r.URL.EscapedPath()
		_, _ = w.Write([]byte(`{"text":"hello"}`))
	}
	vc := newCtx(stub, "notes")
	_, err := tools.NewSyscallVaultReadTool(vc).Execute(context.Background(), map[string]any{
		"path": "archive/a b/c.md",
	})
	if err != nil {
		t.Fatalf("read exec failed: %v", err)
	}
	if !strings.Contains(stub.url, "/paths/archive/a%20b/c.md") {
		t.Errorf("read URL = %s, want segment-wise escape", stub.url)
	}
}

// --- read content=raw on a binary blob must not emit raw bytes as text ---

// TestVaultRead_BinaryRawReturnsSafeDescriptor guards the FAILED-conversation
// bug: reading a PNG with content=raw made vault return raw image bytes (not
// JSON), which the tool used to stuff verbatim into {"raw": string(b)}. Those
// invalid-UTF-8 / NUL bytes then poisoned the tool message and the LLM provider
// rejected the request. The read must instead surface a text-safe descriptor.
func TestVaultRead_BinaryRawReturnsSafeDescriptor(t *testing.T) {
	// A minimal PNG header: has a NUL byte and the 0xFF/0x89 non-UTF-8 bytes.
	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}
	stub := newVaultStub(t)
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/collections") && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"collections":[{"ID":"col-aaaa","Name":"work"}]}`))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}
	vc := newCtx(stub, "work")

	res, err := tools.NewSyscallVaultReadTool(vc).Execute(context.Background(), map[string]any{
		"path":    "launch/init/ghost-sketch.png",
		"content": "raw",
	})
	if err != nil {
		t.Fatalf("read exec failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("read failed: %q", res.Output)
	}
	// The tool output is JSON-marshaled; it must be valid UTF-8 with no NUL and
	// must not contain the raw PNG signature bytes.
	if !utf8.ValidString(res.Output) {
		t.Fatalf("output not valid UTF-8")
	}
	if strings.ContainsRune(res.Output, 0) {
		t.Fatalf("output contains NUL byte")
	}
	if strings.Contains(res.Output, "\x89PNG") {
		t.Fatalf("output leaked raw PNG bytes: %q", res.Output)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.Output), &out); err != nil {
		t.Fatalf("output not json: %v", err)
	}
	if out["binary"] != true {
		t.Errorf("expected binary=true, got %v (out=%v)", out["binary"], out)
	}
	if out["content_type"] != "image/png" {
		t.Errorf("expected content_type=image/png, got %v", out["content_type"])
	}
	if _, ok := out["sha256"].(string); !ok {
		t.Errorf("expected sha256 in descriptor, got %v", out)
	}
}

// TestVaultRead_TextRawStillReturnsRaw ensures the guard does not regress the
// common case: raw reads of text (HTML/code) still round-trip as {"raw": ...}.
func TestVaultRead_TextRawStillReturnsRaw(t *testing.T) {
	stub := newVaultStub(t)
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/collections") && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"collections":[{"ID":"col-aaaa","Name":"work"}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><h1>hi</h1>"))
	}
	vc := newCtx(stub, "work")

	res, err := tools.NewSyscallVaultReadTool(vc).Execute(context.Background(), map[string]any{
		"path":    "launch/init/index.html",
		"content": "raw",
	})
	if err != nil {
		t.Fatalf("read exec failed: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.Output), &out); err != nil {
		t.Fatalf("output not json: %v", err)
	}
	if out["raw"] != "<!doctype html><h1>hi</h1>" {
		t.Errorf("expected raw html round-trip, got %v", out)
	}
}

// TestVaultRead_RawHTMLWithDataURIIsSanitized guards the organize-note failure
// mode: content=raw on image/sketch digests returned multi-MB base64 data: URIs
// and blew the LLM context. The tool must omit those URIs from the agent result.
func TestVaultRead_RawHTMLWithDataURIIsSanitized(t *testing.T) {
	payload := strings.Repeat("B", 150_000)
	body := `<!doctype html><html data-source="image-note"><img src="data:image/jpeg;base64,` +
		payload + `"><p>keep me</p></html>`
	stub := newVaultStub(t)
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/collections") && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"collections":[{"ID":"col-aaaa","Name":"notes"}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(body))
	}
	vc := newCtx(stub, "notes")

	res, err := tools.NewSyscallVaultReadTool(vc).Execute(context.Background(), map[string]any{
		"path":    "image-notes/digest.html",
		"content": "raw",
	})
	if err != nil {
		t.Fatalf("read exec failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("read failed: %q", res.Output)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.Output), &out); err != nil {
		t.Fatalf("output not json: %v", err)
	}
	raw, _ := out["raw"].(string)
	if strings.Contains(raw, payload[:32]) {
		t.Fatalf("base64 leaked into tool output")
	}
	if !strings.Contains(raw, "keep me") {
		t.Fatalf("prose missing: %q", raw)
	}
	if out["data_uris_stripped"] == nil {
		t.Fatalf("expected data_uris_stripped flag, got %v", out)
	}
}

// --- propose posts to dialog proposals API ---

func TestVaultPropose_DialogProposalsEndpoint(t *testing.T) {
	stub := newVaultStub(t)
	stub.respond = func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/collections") && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"collections":[{"ID":"col-aaaa","Name":"notes"}]}`))
			return
		}
		stub.method = r.Method
		stub.url = r.URL.EscapedPath()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"proposal_id":"p-1","paths":["notes/a.md"],"op_types":["update"]}`))
	}
	vc := newCtx(stub, "notes")
	res, err := tools.NewSyscallVaultProposeTool(vc).Execute(context.Background(), map[string]any{
		"dialog_id": "dlg-1",
		"ops": []any{
			map[string]any{"op": "update", "path": "notes/a.md", "content": "# A"},
		},
	})
	if err != nil {
		t.Fatalf("propose exec failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("propose failed: %q", res.Output)
	}
	if stub.method != http.MethodPost {
		t.Fatalf("expected POST, got %s", stub.method)
	}
	if !strings.Contains(stub.url, "/dialogs/dlg-1/proposals") {
		t.Fatalf("URL = %s, want dialog proposals path", stub.url)
	}
}

// --- write rejects missing collection when none bound ---

func TestVaultWrite_NoCollectionConfigured(t *testing.T) {
	stub := newVaultStub(t)
	vc := newCtx(stub) // no default collections

	res, err := tools.NewSyscallVaultWriteTool(vc).Execute(context.Background(), map[string]any{
		"path":    "inbox/x.md",
		"content": "hi",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode == 0 {
		t.Fatalf("expected non-zero exit when no collection configured, got %q", res.Output)
	}
	if !strings.Contains(res.Output, "discover") {
		t.Errorf("error should hint at discover, got %q", res.Output)
	}
}
