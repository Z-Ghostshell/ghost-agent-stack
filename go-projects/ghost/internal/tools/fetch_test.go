package tools

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/dialogctx"
)

func TestBuildCurlCommand_AutoContentType_JSONBody(t *testing.T) {
	t.Parallel()
	params := map[string]any{
		"headers": map[string]any{"X-API-Key": "secret"},
	}
	cmd := buildCurlCommand("http://example.com/api", "POST", params, `{"key":"val"}`, "", "")

	if !containsFlag(cmd, "-H", "'Content-Type: application/json'") {
		t.Errorf("expected auto Content-Type header for JSON body, got:\n%s", cmd)
	}
}

func TestBuildCurlCommand_NoAutoContentType_WhenExplicit(t *testing.T) {
	t.Parallel()
	params := map[string]any{
		"headers": map[string]any{"Content-Type": "text/plain"},
	}
	cmd := buildCurlCommand("http://example.com/api", "POST", params, `{"key":"val"}`, "", "")

	if containsFlag(cmd, "-H", "'Content-Type: application/json'") {
		t.Errorf("should not override explicit Content-Type, got:\n%s", cmd)
	}
}

func TestBuildCurlCommand_NoAutoContentType_NonJSON(t *testing.T) {
	t.Parallel()
	params := map[string]any{}
	cmd := buildCurlCommand("http://example.com/api", "POST", params, "plain text body", "", "")

	if containsFlag(cmd, "-H", "'Content-Type: application/json'") {
		t.Errorf("should not add JSON Content-Type for non-JSON body, got:\n%s", cmd)
	}
}

func TestBuildCurlCommand_NoAutoContentType_EmptyBody(t *testing.T) {
	t.Parallel()
	params := map[string]any{}
	cmd := buildCurlCommand("http://example.com/api", "GET", params, "", "", "")

	if containsFlag(cmd, "-H", "'Content-Type: application/json'") {
		t.Errorf("should not add Content-Type for empty body, got:\n%s", cmd)
	}
}

func TestBuildCurlCommand_AutoContentType_ArrayBody(t *testing.T) {
	t.Parallel()
	params := map[string]any{}
	cmd := buildCurlCommand("http://example.com/api", "POST", params, `[{"a":1}]`, "", "")

	if !containsFlag(cmd, "-H", "'Content-Type: application/json'") {
		t.Errorf("expected auto Content-Type for JSON array body, got:\n%s", cmd)
	}
}

func TestNormalizeHeaderKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  string
	}{
		{"X-API-Key", "X-API-Key"},
		{"X_API_Key", "X-API-Key"},
		{"Content-Type", "Content-Type"},
		{"Content_Type", "Content-Type"},
		{"Authorization", "Authorization"},
	}
	for _, tc := range tests {
		if got := normalizeHeaderKey(tc.input); got != tc.want {
			t.Errorf("normalizeHeaderKey(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestBuildCurlCommand_HeaderUnderscoreNormalized(t *testing.T) {
	t.Parallel()
	params := map[string]any{
		"headers": map[string]any{"X_API_Key": "secret"},
	}
	cmd := buildCurlCommand("http://example.com/api", "GET", params, "", "", "")

	if containsFlag(cmd, "-H", "'X_API_Key: secret'") {
		t.Errorf("underscored header key should be normalized, got:\n%s", cmd)
	}
	if !containsFlag(cmd, "-H", "'X-API-Key: secret'") {
		t.Errorf("expected normalized header key X-API-Key, got:\n%s", cmd)
	}
}

func TestLooksLikeJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  bool
	}{
		{`{"key":"val"}`, true},
		{`[1,2,3]`, true},
		{`  {"spaced":true}`, true},
		{`plain text`, false},
		{``, false},
		{`<html>`, false},
	}
	for _, tc := range tests {
		if got := looksLikeJSON(tc.input); got != tc.want {
			t.Errorf("looksLikeJSON(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestBuildCurlCommand_BodyFile_NoAutoContentType(t *testing.T) {
	t.Parallel()
	params := map[string]any{}
	cmd := buildCurlCommand("http://example.com/api", "POST", params, "", "payload.json", "")

	if containsFlag(cmd, "-H", "'Content-Type: application/json'") {
		t.Errorf("should not auto-detect Content-Type for body_file (cannot inspect file), got:\n%s", cmd)
	}
}

func TestBuildCurlCommand_InjectsDialogID(t *testing.T) {
	t.Parallel()
	params := map[string]any{
		"headers": map[string]any{"X-API-Key": "secret"},
	}
	cmd := buildCurlCommand("http://example.com/api", "GET", params, "", "", "dlg-123")

	if !containsFlag(cmd, "-H", "'X-Dialog-Id: dlg-123'") {
		t.Errorf("expected injected X-Dialog-Id header, got:\n%s", cmd)
	}
}

func TestBuildCurlCommand_DropsModelSuppliedDialogID(t *testing.T) {
	t.Parallel()
	params := map[string]any{
		"headers": map[string]any{"X-Dialog-Id": "spoofed"},
	}
	cmd := buildCurlCommand("http://example.com/api", "GET", params, "", "", "dlg-real")

	if containsFlag(cmd, "-H", "'X-Dialog-Id: spoofed'") {
		t.Errorf("model-supplied X-Dialog-Id should be dropped, got:\n%s", cmd)
	}
	if !containsFlag(cmd, "-H", "'X-Dialog-Id: dlg-real'") {
		t.Errorf("expected context X-Dialog-Id to win, got:\n%s", cmd)
	}
}

// --- connection path ---

func TestFetch_ConnectionInjectsAuth(t *testing.T) {
	var gotKey, gotDialog, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-Key")
		gotDialog = r.Header.Get("X-Dialog-Id")
		gotPath = r.URL.EscapedPath()
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	cc := NewConnectionContext("agent-1", []*Connection{{
		Name: "gw", Role: "", BaseURL: srv.URL,
		AuthHeaders:    map[string]string{"X-API-Key": "gw_key"},
		InjectDialogID: true,
	}})
	ft := NewFetchToolWithConnections(nil, cc)

	ctx := dialogctx.With(context.Background(), "mail-e1")
	res, err := ft.Execute(ctx, map[string]any{
		"connection": "gw",
		"url":        "/user-inbox/ingest",
		"method":     "POST",
		"body":       `{"email_id":"e1"}`,
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if gotKey != "gw_key" {
		t.Errorf("X-API-Key = %q, want gw_key", gotKey)
	}
	if gotDialog != "mail-e1" {
		t.Errorf("X-Dialog-Id = %q, want mail-e1", gotDialog)
	}
	if gotPath != "/user-inbox/ingest" {
		t.Errorf("path = %q", gotPath)
	}
	if !strings.Contains(res.Output, "HTTP 200") {
		t.Errorf("output = %q", res.Output)
	}
}

func TestFetch_UnknownConnection_TypedError(t *testing.T) {
	cc := NewConnectionContext("agent-1", []*Connection{{
		Name: "gw", BaseURL: "https://x", AuthHeaders: map[string]string{"X-API-Key": "k"},
	}})
	ft := NewFetchToolWithConnections(nil, cc)
	res, err := ft.Execute(context.Background(), map[string]any{"connection": "agent-mail", "url": "/x"})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if res.ExitCode != 1 || !strings.Contains(res.Output, "agent-mail") {
		t.Errorf("expected typed error naming agent-mail, got exit=%d out=%q", res.ExitCode, res.Output)
	}
}

func TestFetch_ConnectionRejectsBodyFile(t *testing.T) {
	cc := NewConnectionContext("agent-1", []*Connection{{
		Name: "gw", BaseURL: "https://x", AuthHeaders: map[string]string{"X-API-Key": "k"},
	}})
	ft := NewFetchToolWithConnections(nil, cc)
	res, err := ft.Execute(context.Background(), map[string]any{
		"connection": "gw", "url": "/x", "body_file": "payload.json",
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if res.ExitCode != 1 || !strings.Contains(res.Output, "body_file") {
		t.Errorf("expected body_file rejection, got exit=%d out=%q", res.ExitCode, res.Output)
	}
}

func TestFetch_ConnectionCannotOverrideAuthViaHeaderCasing(t *testing.T) {
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-Key")
		_, _ = io.WriteString(w, "{}")
	}))
	defer srv.Close()
	cc := NewConnectionContext("agent-1", []*Connection{{
		Name: "gw", BaseURL: srv.URL, AuthHeaders: map[string]string{"X-API-Key": "injected_secret"},
	}})
	ft := NewFetchToolWithConnections(nil, cc)
	// Model attempts to override the injected key using a different casing.
	_, err := ft.Execute(context.Background(), map[string]any{
		"connection": "gw", "url": "/x",
		"headers": map[string]any{"x-api-key": "attacker", "X_API_Key": "attacker2"},
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if gotKey != "injected_secret" {
		t.Errorf("X-API-Key = %q, want injected_secret (model must not override injected auth)", gotKey)
	}
}

func TestFetch_ConnectionDropsModelDialogID(t *testing.T) {
	var gotDialog string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotDialog = r.Header.Get("X-Dialog-Id")
		_, _ = io.WriteString(w, "{}")
	}))
	defer srv.Close()
	cc := NewConnectionContext("agent-1", []*Connection{{
		Name: "gw", BaseURL: srv.URL, AuthHeaders: map[string]string{"X-API-Key": "k"}, InjectDialogID: true,
	}})
	ft := NewFetchToolWithConnections(nil, cc)
	ctx := dialogctx.With(context.Background(), "real-dlg")
	_, err := ft.Execute(ctx, map[string]any{
		"connection": "gw", "url": "/x",
		"headers": map[string]any{"X-Dialog-Id": "spoofed"},
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if gotDialog != "real-dlg" {
		t.Errorf("X-Dialog-Id = %q, want context value real-dlg", gotDialog)
	}
}

func TestFetch_ConnectionAllowsModelDialogIDWhenNotInjected(t *testing.T) {
	var gotDialog string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotDialog = r.Header.Get("X-Dialog-Id")
		_, _ = io.WriteString(w, "{}")
	}))
	defer srv.Close()
	cc := NewConnectionContext("agent-1", []*Connection{{
		Name: "gw", BaseURL: srv.URL, AuthHeaders: map[string]string{"X-API-Key": "k"},
		InjectDialogID: false,
	}})
	ft := NewFetchToolWithConnections(nil, cc)
	_, err := ft.Execute(context.Background(), map[string]any{
		"connection": "gw", "url": "/x",
		"headers": map[string]any{"X-Dialog-Id": "mail-e1"},
	})
	if err != nil {
		t.Fatalf("exec err: %v", err)
	}
	if gotDialog != "mail-e1" {
		t.Errorf("X-Dialog-Id = %q, want mail-e1 (model allowed when InjectDialogID=false)", gotDialog)
	}
}

// containsFlag checks whether a curl command string contains a -H flag
// followed by the expected quoted value.
func containsFlag(cmd, flag, quotedVal string) bool {
	search := flag + " " + quotedVal
	return len(cmd) > 0 && len(search) > 0 && indexOf(cmd, search) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
