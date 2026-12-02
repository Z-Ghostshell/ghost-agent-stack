package tools_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialogctx"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

// connStub captures the last request a connection tool sends.
type connStub struct {
	server  *httptest.Server
	method  string
	path    string
	rawQ    string
	headers http.Header
	body    string
	respond func(w http.ResponseWriter, r *http.Request)
}

func newConnStub(t *testing.T) *connStub {
	t.Helper()
	s := &connStub{}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.method = r.Method
		s.path = r.URL.EscapedPath()
		s.rawQ = r.URL.RawQuery
		s.headers = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		s.body = string(raw)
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

// ctxWith builds a ConnectionContext with one mail connection pointed at stub.
func ctxWith(stub *connStub, conns ...*tools.Connection) *tools.ConnectionContext {
	return tools.NewConnectionContext("agent-1", conns)
}

func mailConn(base string) *tools.Connection {
	return &tools.Connection{
		Name:        "agent-mail",
		Role:        "mail",
		BaseURL:     base,
		AuthHeaders: map[string]string{"X-API-Key": "bk_secret"},
	}
}

func TestConnection_GetAndByRole(t *testing.T) {
	stub := newConnStub(t)
	cc := ctxWith(stub, mailConn(stub.server.URL))
	if _, ok := cc.Get("AGENT-MAIL"); !ok {
		t.Error("Get should be case-insensitive")
	}
	if _, ok := cc.ByRole("mail"); !ok {
		t.Error("ByRole(mail) should resolve")
	}
	if _, ok := cc.Get("nope"); ok {
		t.Error("unknown name should not resolve")
	}
}

func TestConnection_ByRoleNameFallback(t *testing.T) {
	stub := newConnStub(t)
	// role empty, but named "mail" → ByRole("mail") falls back to name.
	c := &tools.Connection{Name: "mail", BaseURL: stub.server.URL, AuthHeaders: map[string]string{"X-API-Key": "k"}}
	cc := ctxWith(stub, c)
	if _, ok := cc.ByRole("mail"); !ok {
		t.Error("ByRole should fall back to same-named connection")
	}
}

func TestConnection_DoInjectsAuthAndJoinsPath(t *testing.T) {
	stub := newConnStub(t)
	cc := ctxWith(stub, mailConn(stub.server.URL))
	conn, _ := cc.Get("agent-mail")
	status, _, err := cc.Do(context.Background(), conn, "GET", "/inbox/?status=unread", nil, "", nil)
	if err != nil {
		t.Fatalf("Do err: %v", err)
	}
	if status != 200 {
		t.Fatalf("status = %d", status)
	}
	if stub.path != "/inbox/" || stub.rawQ != "status=unread" {
		t.Errorf("path/query = %q ? %q", stub.path, stub.rawQ)
	}
	if got := stub.headers.Get("X-API-Key"); got != "bk_secret" {
		t.Errorf("X-API-Key = %q, want bk_secret", got)
	}
}

func TestConnection_DoRejectsCrossHostAbsoluteURL(t *testing.T) {
	stub := newConnStub(t)
	cc := ctxWith(stub, mailConn(stub.server.URL))
	conn, _ := cc.Get("agent-mail")
	_, _, err := cc.Do(context.Background(), conn, "GET", "https://evil.example.com/steal", nil, "", nil)
	if err == nil {
		t.Fatal("expected cross-host URL to be rejected")
	}
	if !strings.Contains(err.Error(), "does not match") {
		t.Errorf("unexpected err: %v", err)
	}
}

func TestConnection_DoExtraHeaderInjection(t *testing.T) {
	stub := newConnStub(t)
	cc := ctxWith(stub, &tools.Connection{
		Name: "gw", BaseURL: stub.server.URL,
		AuthHeaders:   map[string]string{"X-API-Key": "gw_key"},
		StaticHeaders: map[string]string{"X-GIS-Agent-Id": "agent-1"},
	})
	conn, _ := cc.Get("gw")
	_, _, err := cc.Do(context.Background(), conn, "POST", "/user-inbox/ingest",
		[]byte(`{"email_id":"e1"}`), "application/json", map[string]string{"X-Dialog-Id": "mail-e1"})
	if err != nil {
		t.Fatalf("Do err: %v", err)
	}
	if stub.headers.Get("X-GIS-Agent-Id") != "agent-1" {
		t.Error("static X-GIS-Agent-Id not injected")
	}
	if stub.headers.Get("X-Dialog-Id") != "mail-e1" {
		t.Error("extra X-Dialog-Id not injected")
	}
	if stub.headers.Get("Content-Type") != "application/json" {
		t.Error("content-type not set")
	}
}

func TestConnectionError_Message(t *testing.T) {
	e := &tools.ConnectionError{Conn: "agent-mail", Available: []string{"inbox-app"}}
	if !strings.Contains(e.Error(), "agent-mail") || !strings.Contains(e.Error(), "inbox-app") {
		t.Errorf("error should name requested + available: %q", e.Error())
	}
	e2 := &tools.ConnectionError{Conn: "agent-mail"}
	if !strings.Contains(e2.Error(), "provision") {
		t.Errorf("empty-available error should mention provisioning: %q", e2.Error())
	}
}

func TestConnection_DoOAuth1SignsAuthorization(t *testing.T) {
	stub := newConnStub(t)
	cc := ctxWith(stub, &tools.Connection{
		Name:    "studio-x",
		BaseURL: stub.server.URL,
		OAuth1: &tools.OAuth1Credentials{
			ConsumerKey:       "ck",
			ConsumerSecret:    "cs",
			AccessToken:       "at",
			AccessTokenSecret: "ats",
			Nonce:             "fixed-nonce",
			Timestamp:         "1700000000",
		},
	})
	conn, _ := cc.Get("studio-x")
	_, _, err := cc.Do(context.Background(), conn, "POST", "/2/tweets",
		[]byte(`{"text":"hi"}`), "application/json", nil)
	if err != nil {
		t.Fatalf("Do err: %v", err)
	}
	auth := stub.headers.Get("Authorization")
	if !strings.HasPrefix(auth, "OAuth ") {
		t.Fatalf("Authorization = %q, want OAuth …", auth)
	}
	for _, part := range []string{"oauth_consumer_key=", "oauth_token=", "oauth_signature=", "oauth_signature_method="} {
		if !strings.Contains(auth, part) {
			t.Errorf("Authorization missing %q: %s", part, auth)
		}
	}
	if stub.headers.Get("Content-Type") != "application/json" {
		t.Errorf("Content-Type = %q", stub.headers.Get("Content-Type"))
	}
}

// Ensures the dialog-context path used by connection-fetch compiles/links.
func TestDialogctxRoundTrip(t *testing.T) {
	ctx := dialogctx.With(context.Background(), "mail-e1")
	if dialogctx.From(ctx) != "mail-e1" {
		t.Error("dialogctx round-trip failed")
	}
}
