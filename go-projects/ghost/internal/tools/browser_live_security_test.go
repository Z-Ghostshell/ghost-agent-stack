package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func browserTestTarget() BrowserCredentialTarget {
	return BrowserCredentialTarget{ConnectionID: "connection", TabID: 42, FrameID: 0, DocumentID: "document", ElementID: "element", Origin: "https://example.test", FormAction: "https://example.test/login"}
}

func TestBrowserLiveRejectsLegacyObservations(t *testing.T) {
	const canary = "synthetic-password-canary"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "text": canary, "screenshot": canary})
	}))
	defer srv.Close()
	tool := NewBrowserLiveTool("agent")
	tool.SetBaseURL(srv.URL)
	for _, action := range []string{"state", "extract", "wait", "outline", "tabs", "collect", "expand", "autoscroll"} {
		result, err := tool.Execute(context.Background(), map[string]any{"action": action, "selector": "article", "count_selector": "article"})
		if result != nil || err == nil || strings.Contains(err.Error(), canary) || !strings.Contains(err.Error(), "browser_update_required") {
			t.Fatalf("legacy %s not safely rejected", action)
		}
	}
}

func TestBrowserLiveGenericCannotDispatchCredentials(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer srv.Close()
	tool := NewBrowserLiveTool("agent")
	tool.SetBaseURL(srv.URL)
	for _, params := range []map[string]any{
		{"action": "credential_fill", "secret": "synthetic-canary"},
		{"action": "credential_prepare", "index": 1},
		{"action": "type", "index": 1, "text": "ordinary", "target": browserTestTarget()},
		{"action": "state", "secret": "synthetic-canary"},
	} {
		if result, err := tool.Execute(context.Background(), params); err == nil || result != nil {
			t.Fatal("generic credential path accepted")
		}
	}
	if called {
		t.Fatal("generic credential command reached bridge")
	}
}

func TestBrowserLivePrivilegedFillStatusOnly(t *testing.T) {
	const canary = "synthetic-browser-credential"
	target := browserTestTarget()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("k", 32) || r.Header.Get("X-GIS-Agent-Id") != "agent" {
			t.Error("missing privileged identity")
		}
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Fatal("request decode")
		}
		if r.URL.Path == "/v1/browser-live/credential/prepare" {
			if body["secret"] != nil {
				t.Error("prepare contains secret")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "securityVersion": 1, "target": target})
			return
		}
		if r.URL.Path != "/v1/browser-live/credential/fill" || body["secret"] != canary || body["action"] != nil || body["text"] != nil {
			t.Error("wrong credential protocol")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "securityVersion": 1, "status": "filled", "text": canary, "error": canary, "screenshot": canary})
	}))
	defer srv.Close()
	tool := NewBrowserLiveTool("agent")
	tool.SetBaseURL(srv.URL)
	tool.SetCredentialKey(strings.Repeat("k", 32))
	prepared, err := tool.PrepareCredentialFill(context.Background(), 42, 1)
	if err != nil || *prepared != target {
		t.Fatalf("prepare failed: %v", err)
	}
	// A fresh instance can use the immutable target: connection binding is at the bridge.
	tool = NewBrowserLiveTool("agent")
	tool.SetBaseURL(srv.URL)
	tool.SetCredentialKey(strings.Repeat("k", 32))
	if err := tool.FillCredential(context.Background(), *prepared, []byte(canary)); err != nil {
		t.Fatalf("fill: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestBrowserLiveFillNeverEchoesFailureOrFollowsRedirect(t *testing.T) {
	const canary = "synthetic-reflected-secret"
	destinationCalls := 0
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { destinationCalls++ }))
	defer destination.Close()
	for _, mode := range []string{"error", "redirect", "legacy", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch mode {
				case "redirect":
					http.Redirect(w, r, destination.URL+"/?secret="+canary, http.StatusTemporaryRedirect)
				case "legacy":
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": "filled", "text": canary})
				case "malformed":
					_, _ = w.Write([]byte(canary))
				default:
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": canary, "securityVersion": 1})
				}
			}))
			defer srv.Close()
			tool := NewBrowserLiveTool("agent")
			tool.SetBaseURL(srv.URL)
			tool.SetServiceKey("service-key")
			err := tool.FillCredential(context.Background(), browserTestTarget(), []byte(canary))
			if err == nil || strings.Contains(err.Error(), canary) {
				t.Fatal("unsafe fill failure")
			}
		})
	}
	if destinationCalls != 0 {
		t.Fatal("credential redirect followed")
	}
}

func TestBrowserLiveCredentialTargetValidation(t *testing.T) {
	for _, mutate := range []func(*BrowserCredentialTarget){
		func(t *BrowserCredentialTarget) { t.Origin = "http://example.test" },
		func(t *BrowserCredentialTarget) { t.FormAction = "https://other.test/login" },
		func(t *BrowserCredentialTarget) { t.FormAction = "https://user:pass@example.test/login" },
		func(t *BrowserCredentialTarget) { t.FrameID = 1 },
		func(t *BrowserCredentialTarget) { t.DocumentID = "" },
		func(t *BrowserCredentialTarget) { t.ElementID = "" },
		func(t *BrowserCredentialTarget) { t.ConnectionID = "" },
	} {
		target := browserTestTarget()
		mutate(&target)
		if validBrowserCredentialTarget(target) {
			t.Fatal("invalid credential target accepted")
		}
	}
	tool := NewBrowserLiveTool("agent")
	tool.SetServiceKey("")
	tool.SetCredentialKey("")
	if err := tool.FillCredential(context.Background(), browserTestTarget(), []byte("synthetic")); err == nil {
		t.Fatal("unconfigured local broker accepted")
	}
}
