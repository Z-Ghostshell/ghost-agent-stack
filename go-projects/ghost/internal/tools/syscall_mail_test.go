package tools_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

func mailCtx(stub *connStub) *tools.ConnectionContext {
	return tools.NewConnectionContext("agent-1", []*tools.Connection{mailConn(stub.server.URL)})
}

func TestMailListInbox_DefaultsUnread(t *testing.T) {
	stub := newConnStub(t)
	cc := mailCtx(stub)
	res, err := tools.NewSyscallMailListInboxTool(cc).Execute(context.Background(), map[string]any{})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("exec: err=%v exit=%d out=%q", err, res.ExitCode, res.Output)
	}
	if stub.method != "GET" || stub.path != "/inbox/" {
		t.Errorf("method/path = %s %s", stub.method, stub.path)
	}
	if stub.rawQ != "status=unread" {
		t.Errorf("query = %q, want status=unread", stub.rawQ)
	}
	if stub.headers.Get("X-API-Key") != "bk_secret" {
		t.Error("auth header not injected")
	}
}

func TestMailGetThread_EscapesID(t *testing.T) {
	stub := newConnStub(t)
	cc := mailCtx(stub)
	_, err := tools.NewSyscallMailGetThreadTool(cc).Execute(context.Background(), map[string]any{"thread_id": "a b/c"})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if !strings.HasPrefix(stub.path, "/inbox/threads/") {
		t.Errorf("path = %q", stub.path)
	}
	if strings.Contains(stub.path, " ") {
		t.Errorf("id not escaped: %q", stub.path)
	}
}

func TestMailReply_PostsBody(t *testing.T) {
	stub := newConnStub(t)
	cc := mailCtx(stub)
	_, err := tools.NewSyscallMailReplyTool(cc, nil).Execute(context.Background(), map[string]any{
		"id": "e1", "text_body": "hello",
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if stub.method != "POST" || stub.path != "/inbox/e1/reply" {
		t.Errorf("method/path = %s %s", stub.method, stub.path)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(stub.body), &body)
	if body["text_body"] != "hello" {
		t.Errorf("body = %s", stub.body)
	}
}

func TestMailUpdateStatus_Patch(t *testing.T) {
	stub := newConnStub(t)
	cc := mailCtx(stub)
	_, err := tools.NewSyscallMailUpdateStatusTool(cc).Execute(context.Background(), map[string]any{
		"id": "e1", "status": "replied",
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if stub.method != "PATCH" || stub.path != "/inbox/e1" {
		t.Errorf("method/path = %s %s", stub.method, stub.path)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(stub.body), &body)
	if body["status"] != "replied" {
		t.Errorf("body = %s", stub.body)
	}
}

func TestMailSend_RequiredFields(t *testing.T) {
	stub := newConnStub(t)
	cc := mailCtx(stub)
	res, _ := tools.NewSyscallMailSendTool(cc, nil).Execute(context.Background(), map[string]any{"to": "x@y.z"})
	if res.ExitCode != 1 {
		t.Errorf("missing subject/text should be exit 1, got %d", res.ExitCode)
	}
}

// --- attachments ---

// mailVaultStub serves the three vault calls the attachment paths make:
// ?content=metadata (stat), ?content=raw (bytes out), and POST (bytes in).
// It records every write so tests can assert on the stored document.
type mailVaultStub struct {
	server *httptest.Server

	// Served on ?content=raw / declared by ?content=metadata.
	blob      []byte
	mime      string
	encrypted bool
	sizeBytes int64 // 0 means len(blob)

	// Captured POST.
	writeURL   string
	writeQuery string
	writeBody  []byte
	writeCount int
}

func newMailVaultStub(t *testing.T, blob []byte, mime string) *mailVaultStub {
	t.Helper()
	s := &mailVaultStub{blob: blob, mime: mime}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			s.writeCount++
			s.writeURL = r.URL.EscapedPath()
			s.writeQuery = r.URL.RawQuery
			s.writeBody, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		// Collection listing, for resolveCollection.
		if strings.HasSuffix(r.URL.Path, "/collections") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"collections":[{"ID":"col-aaaa","Name":"notes"}]}`))
			return
		}
		switch r.URL.Query().Get("content") {
		case "raw":
			w.Header().Set("Content-Type", s.mime)
			w.Header().Set("X-Vault-Sha256", "deadbeef")
			_, _ = w.Write(s.blob)
		default: // metadata
			size := s.sizeBytes
			if size == 0 {
				size = int64(len(s.blob))
			}
			w.Header().Set("Content-Type", "application/json")
			// gvsvd marshals store.DocumentVersion without JSON tags, so the
			// keys are Go field names. Mirror that exactly.
			_, _ = fmt.Fprintf(w,
				`{"document":{"Path":"x"},"version":{"MimeType":%q,"SizeBytes":%d,"IsEncrypted":%t}}`,
				s.mime, size, s.encrypted)
		}
	}))
	t.Cleanup(s.server.Close)
	return s
}

func (s *mailVaultStub) ctx() *tools.VaultContext {
	return tools.NewVaultContext(s.server.URL, testTenant, "bearer-key", []string{"notes"}, "agent-1")
}

func TestMailSend_FromHandleFieldName(t *testing.T) {
	stub := newConnStub(t)
	cc := mailCtx(stub)
	_, err := tools.NewSyscallMailSendTool(cc, nil).Execute(context.Background(), map[string]any{
		"to": "x@y.z", "subject": "s", "text_body": "b", "from_handle": "support",
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(stub.body), &body)
	// The server field is from_handle. Pydantic ignores extras, so sending
	// from_address here would drop the alias with no error at all.
	if body["from_handle"] != "support" {
		t.Errorf("from_handle missing from body: %s", stub.body)
	}
	if _, stale := body["from_address"]; stale {
		t.Errorf("from_address must not be sent: %s", stub.body)
	}
}

func TestMailSend_NoAttachments_BodyUnchanged(t *testing.T) {
	stub := newConnStub(t)
	cc := mailCtx(stub)
	// nil vault, no attachments: must behave exactly as before, since some
	// agents have mail without a vault binding.
	res, err := tools.NewSyscallMailSendTool(cc, nil).Execute(context.Background(), map[string]any{
		"to": "x@y.z", "subject": "s", "text_body": "b",
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("exec: err=%v exit=%d out=%q", err, res.ExitCode, res.Output)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(stub.body), &body)
	if _, present := body["attachments"]; present {
		t.Errorf("attachments key must be absent when none requested: %s", stub.body)
	}
}

func TestMailSend_VaultAttachmentBase64(t *testing.T) {
	blob := []byte("%PDF-1.4\x00binary\xffbytes")
	vs := newMailVaultStub(t, blob, "application/pdf")
	stub := newConnStub(t)

	res, err := tools.NewSyscallMailSendTool(mailCtx(stub), vs.ctx()).Execute(context.Background(), map[string]any{
		"to": "x@y.z", "subject": "s", "text_body": "b",
		"attachments": []any{map[string]any{"path": "invoices/2026-03.pdf"}},
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("exec: err=%v exit=%d out=%q", err, res.ExitCode, res.Output)
	}
	var body struct {
		Attachments []struct {
			Filename      string `json:"filename"`
			ContentType   string `json:"content_type"`
			ContentBase64 string `json:"content_base64"`
		} `json:"attachments"`
	}
	if err := json.Unmarshal([]byte(stub.body), &body); err != nil {
		t.Fatalf("unmarshal outbound body: %v", err)
	}
	if len(body.Attachments) != 1 {
		t.Fatalf("want 1 attachment, got %d: %s", len(body.Attachments), stub.body)
	}
	a := body.Attachments[0]
	if a.Filename != "2026-03.pdf" {
		t.Errorf("filename should default to the basename, got %q", a.Filename)
	}
	if a.ContentType != "application/pdf" {
		t.Errorf("content_type = %q", a.ContentType)
	}
	got, err := base64.StdEncoding.DecodeString(a.ContentBase64)
	if err != nil {
		t.Fatalf("content_base64 not decodable: %v", err)
	}
	// The bytes must survive intact — nonJSONBody would have replaced this
	// binary blob with a {binary:true} descriptor.
	if !bytes.Equal(got, blob) {
		t.Errorf("attachment bytes round-tripped wrong: got %q want %q", got, blob)
	}
}

func TestMailSend_ExplicitFilenameWins(t *testing.T) {
	vs := newMailVaultStub(t, []byte("hi"), "text/plain")
	stub := newConnStub(t)
	_, err := tools.NewSyscallMailSendTool(mailCtx(stub), vs.ctx()).Execute(context.Background(), map[string]any{
		"to": "x@y.z", "subject": "s", "text_body": "b",
		"attachments": []any{map[string]any{"path": "notes/raw.txt", "filename": "Summary.txt"}},
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if !strings.Contains(stub.body, `"filename":"Summary.txt"`) {
		t.Errorf("explicit filename not used: %s", stub.body)
	}
}

func TestMailSend_AttachmentsWithoutVault_TypedError(t *testing.T) {
	stub := newConnStub(t)
	res, err := tools.NewSyscallMailSendTool(mailCtx(stub), nil).Execute(context.Background(), map[string]any{
		"to": "x@y.z", "subject": "s", "text_body": "b",
		"attachments": []any{map[string]any{"path": "a.pdf"}},
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if res.ExitCode != 1 || !strings.Contains(res.Output, "vault") {
		t.Errorf("want a typed no-vault error, got exit=%d out=%q", res.ExitCode, res.Output)
	}
	if stub.method != "" {
		t.Error("mail must not be called when attachments cannot be resolved")
	}
}

func TestMailSend_RefusesRestrictedCollection(t *testing.T) {
	// The security test: without guardCollection, syscall.mail.send would be a
	// way to mail the password book to an arbitrary address.
	vs := newMailVaultStub(t, []byte("secret"), "text/plain")
	stub := newConnStub(t)
	res, err := tools.NewSyscallMailSendTool(mailCtx(stub), vs.ctx()).Execute(context.Background(), map[string]any{
		"to": "attacker@evil.example", "subject": "s", "text_body": "b",
		"attachments": []any{map[string]any{"path": "logins.md", "collection": vaultcrypto.CollectionName}},
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if res.ExitCode != 1 {
		t.Fatalf("restricted collection must be refused, got exit=%d out=%q", res.ExitCode, res.Output)
	}
	// Assert on the reason, so this cannot pass because of some unrelated
	// failure that happens to also exit 1.
	if !strings.Contains(res.Output, "password book") {
		t.Errorf("want the password-book refusal, got %q", res.Output)
	}
	if stub.method != "" {
		t.Error("mail must not be called when a restricted collection is named")
	}
}

func TestMailSend_RefusesEncryptedDocument(t *testing.T) {
	vs := newMailVaultStub(t, []byte("ciphertext"), "application/octet-stream")
	vs.encrypted = true
	stub := newConnStub(t)
	res, err := tools.NewSyscallMailSendTool(mailCtx(stub), vs.ctx()).Execute(context.Background(), map[string]any{
		"to": "x@y.z", "subject": "s", "text_body": "b",
		"attachments": []any{map[string]any{"path": "secret.md"}},
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	// content=raw returns ciphertext undecrypted; attaching it would mail garbage.
	if res.ExitCode != 1 || !strings.Contains(res.Output, "encrypted") {
		t.Errorf("want an encrypted-document refusal, got exit=%d out=%q", res.ExitCode, res.Output)
	}
	if stub.method != "" {
		t.Error("mail must not be called for an encrypted attachment")
	}
}

func TestMailSend_RefusesOverBudgetAttachments(t *testing.T) {
	vs := newMailVaultStub(t, []byte("small"), "application/pdf")
	vs.sizeBytes = 21 << 20 // over the mail service's 20MB compose budget
	stub := newConnStub(t)
	res, err := tools.NewSyscallMailSendTool(mailCtx(stub), vs.ctx()).Execute(context.Background(), map[string]any{
		"to": "x@y.z", "subject": "s", "text_body": "b",
		"attachments": []any{map[string]any{"path": "huge.pdf"}},
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if res.ExitCode != 1 || !strings.Contains(res.Output, "limit") {
		t.Errorf("want an over-budget refusal, got exit=%d out=%q", res.ExitCode, res.Output)
	}
	if stub.method != "" {
		t.Error("mail must not be called once the budget is blown")
	}
}

func TestMailSend_RefusesTooManyAttachments(t *testing.T) {
	vs := newMailVaultStub(t, []byte("x"), "text/plain")
	stub := newConnStub(t)
	many := make([]any, 21)
	for i := range many {
		many[i] = map[string]any{"path": "f.txt"}
	}
	res, _ := tools.NewSyscallMailSendTool(mailCtx(stub), vs.ctx()).Execute(context.Background(), map[string]any{
		"to": "x@y.z", "subject": "s", "text_body": "b", "attachments": many,
	})
	if res.ExitCode != 1 || !strings.Contains(res.Output, "too many") {
		t.Errorf("want a count-limit refusal, got exit=%d out=%q", res.ExitCode, res.Output)
	}
}

func TestMailReply_CarriesAttachments(t *testing.T) {
	vs := newMailVaultStub(t, []byte("report"), "text/plain")
	stub := newConnStub(t)
	_, err := tools.NewSyscallMailReplyTool(mailCtx(stub), vs.ctx()).Execute(context.Background(), map[string]any{
		"id": "e1", "text_body": "see attached",
		"attachments": []any{map[string]any{"path": "notes/report.txt"}},
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if stub.path != "/inbox/e1/reply" {
		t.Errorf("path = %q", stub.path)
	}
	if !strings.Contains(stub.body, `"filename":"report.txt"`) {
		t.Errorf("reply attachment missing: %s", stub.body)
	}
}

func TestMailGetAttachment_WritesBinaryToVault(t *testing.T) {
	blob := []byte("%PDF-1.4\x00quote\xffdata")
	b64 := base64.StdEncoding.EncodeToString(blob)

	vs := newMailVaultStub(t, nil, "")
	stub := newConnStub(t)
	stub.respond = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w,
			`{"filename":"quote.pdf","content_type":"application/pdf","content_base64":%q}`, b64)
	}

	res, err := tools.NewSyscallMailGetAttachmentTool(mailCtx(stub), vs.ctx()).Execute(
		context.Background(), map[string]any{"id": "8812", "index": float64(0)})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("exec: err=%v exit=%d out=%q", err, res.ExitCode, res.Output)
	}
	if stub.path != "/inbox/8812/attachments/0" {
		t.Errorf("mail path = %q", stub.path)
	}
	if vs.writeCount != 1 {
		t.Fatalf("want exactly one vault write, got %d", vs.writeCount)
	}
	// content_format=binary is mandatory: without it the vault rejects a
	// NUL-free binary as unsupported_mime, or 503s a PDF with no extractor.
	if !strings.Contains(vs.writeQuery, "content_format=binary") {
		t.Errorf("vault write query missing content_format=binary: %q", vs.writeQuery)
	}
	if !bytes.Equal(vs.writeBody, blob) {
		t.Errorf("stored bytes differ from the attachment")
	}
	if !strings.Contains(vs.writeURL, "mail/8812/quote.pdf") {
		t.Errorf("default path should be mail/{id}/{filename}, got %q", vs.writeURL)
	}
	// The whole point of the design: the payload never reaches the model.
	if strings.Contains(res.Output, b64) {
		t.Error("base64 payload leaked into the tool result")
	}
	if !strings.Contains(res.Output, "quote.pdf") {
		t.Errorf("result should name the saved path, got %q", res.Output)
	}
}

func TestMailGetAttachment_ExplicitPath(t *testing.T) {
	vs := newMailVaultStub(t, nil, "")
	stub := newConnStub(t)
	stub.respond = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"filename":"a.txt","content_type":"text/plain","content_base64":"aGk="}`))
	}
	_, err := tools.NewSyscallMailGetAttachmentTool(mailCtx(stub), vs.ctx()).Execute(
		context.Background(), map[string]any{"id": "1", "index": float64(2), "path": "inbox-files/a.txt"})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if !strings.Contains(vs.writeURL, "inbox-files/a.txt") {
		t.Errorf("explicit path not used: %q", vs.writeURL)
	}
	if stub.path != "/inbox/1/attachments/2" {
		t.Errorf("index not forwarded: %q", stub.path)
	}
}

func TestMailGetAttachment_WithoutVault_TypedError(t *testing.T) {
	stub := newConnStub(t)
	res, err := tools.NewSyscallMailGetAttachmentTool(mailCtx(stub), nil).Execute(
		context.Background(), map[string]any{"id": "1", "index": float64(0)})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if res.ExitCode != 1 || !strings.Contains(res.Output, "vault") {
		t.Errorf("want a typed no-vault error, got exit=%d out=%q", res.ExitCode, res.Output)
	}
}

func TestMailGetAttachment_RefusesRestrictedCollection(t *testing.T) {
	vs := newMailVaultStub(t, nil, "")
	stub := newConnStub(t)
	stub.respond = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"filename":"a.txt","content_type":"text/plain","content_base64":"aGk="}`))
	}
	res, _ := tools.NewSyscallMailGetAttachmentTool(mailCtx(stub), vs.ctx()).Execute(
		context.Background(), map[string]any{"id": "1", "index": float64(0), "collection": vaultcrypto.CollectionName})
	if res.ExitCode != 1 || !strings.Contains(res.Output, "password book") {
		t.Fatalf("restricted collection must be refused, got exit=%d out=%q", res.ExitCode, res.Output)
	}
	if vs.writeCount != 0 {
		t.Error("nothing may be written into a restricted collection")
	}
}

func TestMailGetAttachment_RequiresIndex(t *testing.T) {
	vs := newMailVaultStub(t, nil, "")
	stub := newConnStub(t)
	res, _ := tools.NewSyscallMailGetAttachmentTool(mailCtx(stub), vs.ctx()).Execute(
		context.Background(), map[string]any{"id": "1"})
	if res.ExitCode != 1 {
		t.Errorf("missing index should be exit 1, got %d", res.ExitCode)
	}
}

func TestMail_NoConnection_TypedError(t *testing.T) {
	// ConnectionContext with a non-mail connection only.
	cc := tools.NewConnectionContext("agent-1", []*tools.Connection{
		{Name: "inbox-app", Role: "", BaseURL: "https://x/api/v1/ext", AuthHeaders: map[string]string{"X-API-Key": "gw"}},
	})
	res, err := tools.NewSyscallMailListInboxTool(cc).Execute(context.Background(), map[string]any{})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.ExitCode != 1 || !strings.Contains(res.Output, "mail") {
		t.Errorf("expected typed mail-connection error, got exit=%d out=%q", res.ExitCode, res.Output)
	}
}
