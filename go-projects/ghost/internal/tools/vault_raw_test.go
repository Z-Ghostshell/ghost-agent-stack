package tools_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

// doRaw and putRawDoc are unexported, so they are exercised through the mail
// attachment tools — the only callers, and the ones whose behaviour matters.
// These tests pin the two properties the ordinary vault helpers do NOT have:
// binary bytes survive, and an oversize document is refused rather than
// buffered whole.

func TestVaultRaw_BinaryBytesSurviveIntoAttachment(t *testing.T) {
	// nonJSONBody would turn this into a {"binary":true,...} descriptor: not
	// valid UTF-8, and NUL-laden.
	blob := []byte{0x89, 'P', 'N', 'G', 0x00, 0x1a, 0xff, 0xfe, 'x'}
	vs := newMailVaultStub(t, blob, "image/png")
	stub := newConnStub(t)

	res, err := tools.NewSyscallMailSendTool(mailCtx(stub), vs.ctx()).Execute(context.Background(), map[string]any{
		"to": "x@y.z", "subject": "s", "text_body": "b",
		"attachments": []any{map[string]any{"path": "img/logo.png"}},
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("exec: err=%v exit=%d out=%q", err, res.ExitCode, res.Output)
	}
	var body struct {
		Attachments []struct {
			ContentBase64 string `json:"content_base64"`
		} `json:"attachments"`
	}
	if err := json.Unmarshal([]byte(stub.body), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	got, err := base64.StdEncoding.DecodeString(body.Attachments[0].ContentBase64)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !bytes.Equal(got, blob) {
		t.Errorf("binary bytes did not survive: got %v want %v", got, blob)
	}
}

func TestVaultRaw_RefusesOversizeBody(t *testing.T) {
	// Metadata under-reports the size, so the budget pre-check passes and the
	// LimitReader in doRaw is what has to catch this. Guards against a server
	// (or a lying stat) streaming an unbounded body into memory.
	big := bytes.Repeat([]byte("A"), (20<<20)+1024)
	vs := newMailVaultStub(t, big, "application/octet-stream")
	vs.sizeBytes = 10 // lie
	stub := newConnStub(t)

	res, err := tools.NewSyscallMailSendTool(mailCtx(stub), vs.ctx()).Execute(context.Background(), map[string]any{
		"to": "x@y.z", "subject": "s", "text_body": "b",
		"attachments": []any{map[string]any{"path": "huge.bin"}},
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if res.ExitCode != 1 || !strings.Contains(res.Output, "limit") {
		t.Errorf("want an oversize refusal, got exit=%d out=%q", res.ExitCode, res.Output)
	}
	if stub.method != "" {
		t.Error("mail must not be called for an oversize attachment")
	}
}

func TestVaultRaw_PutUsesBinaryFormatAndNoWait(t *testing.T) {
	vs := newMailVaultStub(t, nil, "")
	stub := newConnStub(t)
	stub.respond = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"filename":"n.svg","content_type":"image/svg+xml","content_base64":"PHN2Zz48L3N2Zz4="}`))
	}
	_, err := tools.NewSyscallMailGetAttachmentTool(mailCtx(stub), vs.ctx()).Execute(
		context.Background(), map[string]any{"id": "1", "index": float64(0)})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	// An SVG has no NUL bytes, so the server's binary sniff would classify it
	// as text and then reject the mime — content_format=binary is what makes
	// this write land at all.
	if !strings.Contains(vs.writeQuery, "content_format=binary") {
		t.Errorf("missing content_format=binary: %q", vs.writeQuery)
	}
	// Binary is never indexed, so waiting for the index only buys a timeout.
	if !strings.Contains(vs.writeQuery, "wait=false") {
		t.Errorf("missing wait=false: %q", vs.writeQuery)
	}
	if !strings.Contains(vs.writeQuery, "mime=image%2Fsvg%2Bxml") {
		t.Errorf("mime not escaped into the query: %q", vs.writeQuery)
	}
}
