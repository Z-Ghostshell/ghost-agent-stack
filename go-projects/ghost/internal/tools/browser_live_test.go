package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBrowserLiveToolExecute(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/browser-live/execute" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-GIS-Agent-Id") != "agent-1" {
			t.Errorf("missing agent header, got %q", r.Header.Get("X-GIS-Agent-Id"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"securityVersion": 1,
			"ok":              true,
			"text":            "Page: Test\nURL: https://example.com\n\nInteractive elements:\n[1] button \"Go\"",
		})
	}))
	defer srv.Close()

	tool := NewBrowserLiveTool("agent-1")
	tool.SetBaseURL(srv.URL)

	res, err := tool.Execute(context.Background(), map[string]any{"action": "state"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res.Output == "" || (!strings.Contains(res.Output, "Example") && !strings.Contains(res.Output, "Test")) {
		t.Fatalf("unexpected output: %q", res.Output)
	}
}

func TestBrowserLiveToolCloudRelayPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/browser-live/execute" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer svc-key" {
			t.Errorf("auth header = %q", got)
		}
		if r.Header.Get("X-GIS-Agent-Id") != "agent-1" {
			t.Errorf("agent header = %q", r.Header.Get("X-GIS-Agent-Id"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"securityVersion": 1,
			"ok":              true,
			"text":            "Page: Cloud",
		})
	}))
	defer srv.Close()

	tool := NewBrowserLiveTool("agent-1")
	tool.SetBaseURL(srv.URL)
	tool.SetServiceKey("svc-key")

	res, err := tool.Execute(context.Background(), map[string]any{"action": "state"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(res.Output, "Cloud") {
		t.Fatalf("unexpected output: %q", res.Output)
	}
}

func TestBrowserLiveToolBridgeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"securityVersion": 1,
			"ok":              false,
			"error":           "no tab armed — user must arm a tab in the Ghost Browser extension",
		})
	}))
	defer srv.Close()

	tool := NewBrowserLiveTool("agent-1")
	tool.SetBaseURL(srv.URL)

	_, err := tool.Execute(context.Background(), map[string]any{"action": "click", "index": float64(1)})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "browser_action_failed") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBrowserLiveToolValidation(t *testing.T) {
	tool := NewBrowserLiveTool("agent-1")
	_, err := tool.Execute(context.Background(), map[string]any{"action": "click"})
	if err == nil || !strings.Contains(err.Error(), "index") {
		t.Fatalf("expected index error, got %v", err)
	}
	_, err = tool.Execute(context.Background(), map[string]any{"action": "open"})
	if err == nil || !strings.Contains(err.Error(), "open requires 'url'") {
		t.Fatalf("expected open url error, got %v", err)
	}
	_, err = tool.Execute(context.Background(), map[string]any{"action": "close"})
	if err == nil || !strings.Contains(err.Error(), "close requires 'tab_id'") {
		t.Fatalf("expected close tab_id error, got %v", err)
	}
}

func TestBrowserLiveToolOpenForwardsURL(t *testing.T) {
	var gotAction, gotURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		gotAction, _ = body["action"].(string)
		gotURL, _ = body["url"].(string)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"securityVersion": 1,
			"ok":              true,
			"text":            "Tab: 1847\nPage: Example\nURL: https://example.com",
		})
	}))
	defer srv.Close()

	tool := NewBrowserLiveTool("agent-1")
	tool.SetBaseURL(srv.URL)

	res, err := tool.Execute(context.Background(), map[string]any{
		"action": "open",
		"url":    "https://example.com",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if gotAction != "open" {
		t.Fatalf("action = %q", gotAction)
	}
	if gotURL != "https://example.com" {
		t.Fatalf("url = %q", gotURL)
	}
	if !strings.Contains(res.Output, "Tab: 1847") {
		t.Fatalf("unexpected output: %q", res.Output)
	}
}

func TestBrowserLiveToolTabsAndTabID(t *testing.T) {
	var gotAction string
	var gotTabID float64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		gotAction, _ = body["action"].(string)
		gotTabID, _ = body["tabId"].(float64)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"securityVersion": 1,
			"ok":              true,
			"text":            "Captured tabs: 1\nFocused: 12",
		})
	}))
	defer srv.Close()

	tool := NewBrowserLiveTool("agent-1")
	tool.SetBaseURL(srv.URL)

	res, err := tool.Execute(context.Background(), map[string]any{
		"action": "tabs",
		"tab_id": float64(12),
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if gotAction != "tabs" {
		t.Fatalf("action = %q", gotAction)
	}
	if int(gotTabID) != 12 {
		t.Fatalf("tabId = %v", gotTabID)
	}
	if !strings.Contains(res.Output, "Captured tabs") {
		t.Fatalf("unexpected output: %q", res.Output)
	}
}

func TestBrowserLiveToolCloseForwardsTabID(t *testing.T) {
	var gotAction string
	var gotTabID float64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		gotAction, _ = body["action"].(string)
		gotTabID, _ = body["tabId"].(float64)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"securityVersion": 1,
			"ok":              true,
			"text":            "Captured tabs: 0\nFocused: (none)",
		})
	}))
	defer srv.Close()

	tool := NewBrowserLiveTool("agent-1")
	tool.SetBaseURL(srv.URL)

	res, err := tool.Execute(context.Background(), map[string]any{
		"action": "close",
		"tab_id": float64(12),
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if gotAction != "close" {
		t.Fatalf("action = %q", gotAction)
	}
	if int(gotTabID) != 12 {
		t.Fatalf("tabId = %v", gotTabID)
	}
	if !strings.Contains(res.Output, "Captured tabs: 0") {
		t.Fatalf("unexpected output: %q", res.Output)
	}
}

func TestBrowserLiveActionCost(t *testing.T) {
	if browserLiveActionCost("extract") != 2 {
		t.Fatalf("extract cost")
	}
	if browserLiveActionCost("state") != 2 {
		t.Fatalf("state cost")
	}
	if browserLiveActionCost("wait") != 2 {
		t.Fatalf("wait cost")
	}
	if browserLiveActionCost("tabs") != 2 {
		t.Fatalf("tabs cost")
	}
	if browserLiveActionCost("scroll") != 2 {
		t.Fatalf("scroll cost")
	}
	if browserLiveActionCost("click") != 4 {
		t.Fatalf("click cost")
	}
	if browserLiveActionCost("type") != 4 {
		t.Fatalf("type cost")
	}
	if browserLiveActionCost("navigate") != 8 {
		t.Fatalf("navigate cost")
	}
	if browserLiveActionCost("open") != 8 {
		t.Fatalf("open cost")
	}
	if browserLiveActionCost("screenshot") != 8 {
		t.Fatalf("screenshot cost")
	}
	if browserLiveActionCost("close") != 8 {
		t.Fatalf("close cost")
	}
	if browserLiveActionCost("outline") != 2 {
		t.Fatalf("outline cost")
	}
	if browserLiveActionCost("collect") != 4 {
		t.Fatalf("collect cost")
	}
	if browserLiveActionCost("expand") != 8 {
		t.Fatalf("expand cost")
	}
	if browserLiveActionCost("autoscroll") != 8 {
		t.Fatalf("autoscroll cost")
	}
}

func TestBrowserLiveToolActionCostsMatchesExecute(t *testing.T) {
	t.Parallel()
	got := (&BrowserLiveTool{}).ActionCosts()
	if got["navigate"] != 8 || got["collect"] != 4 || got["extract"] != 2 {
		t.Fatalf("ActionCosts = %#v", got)
	}
	for action, cost := range got {
		if want := browserLiveActionCost(action); cost != want {
			t.Errorf("ActionCosts[%q]=%d, browserLiveActionCost=%d", action, cost, want)
		}
	}
	if len(got) != len(browserLiveActions) {
		t.Fatalf("ActionCosts len %d, enum %d", len(got), len(browserLiveActions))
	}
}

func TestBrowserLiveToolExtractForwardsParams(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"securityVersion": 1,
			"ok":              true,
			"text":            "Extract scope=viewport chars=12\n---\nhello world\n---",
		})
	}))
	defer srv.Close()

	tool := NewBrowserLiveTool("agent-1")
	tool.SetBaseURL(srv.URL)

	res, err := tool.Execute(context.Background(), map[string]any{
		"action":    "extract",
		"scope":     "viewport",
		"max_chars": float64(8000),
		"query":     "NVFP4",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got["action"] != "extract" {
		t.Fatalf("action = %v", got["action"])
	}
	if got["scope"] != "viewport" {
		t.Fatalf("scope = %v", got["scope"])
	}
	if got["maxChars"] != float64(8000) {
		t.Fatalf("maxChars = %v", got["maxChars"])
	}
	if got["query"] != "NVFP4" {
		t.Fatalf("query = %v", got["query"])
	}
	if res.ActionCost == nil || *res.ActionCost != 2 {
		t.Fatalf("ActionCost = %v", res.ActionCost)
	}
	if !strings.Contains(res.Output, "hello world") {
		t.Fatalf("output = %q", res.Output)
	}
}

func TestBrowserLiveToolScreenshotImages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"securityVersion": 1,
			"ok":              true,
			"text":            "Page: Shot",
			"screenshot":      "ZmFrZQ==",
		})
	}))
	defer srv.Close()

	tool := NewBrowserLiveTool("agent-1")
	tool.SetBaseURL(srv.URL)
	res, err := tool.Execute(context.Background(), map[string]any{"action": "screenshot"})
	if err == nil || res != nil || !strings.Contains(err.Error(), "safe_screenshot_unavailable") {
		t.Fatalf("unsafe screenshot accepted")
	}
	res, err = tool.Execute(context.Background(), map[string]any{"action": "state"})
	if err != nil || len(res.Images) != 0 {
		t.Fatalf("unsolicited screenshot accepted: %v", err)
	}
}

func TestBrowserLiveToolCollectForwardsParams(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"securityVersion": 1,
			"ok":              true,
			"text":            "Collect selector=shreddit-comment matched=12 offset=0 returned=12 truncated=false",
		})
	}))
	defer srv.Close()

	tool := NewBrowserLiveTool("agent-1")
	tool.SetBaseURL(srv.URL)

	res, err := tool.Execute(context.Background(), map[string]any{
		"action":              "collect",
		"selector":            "shreddit-comment",
		"fields":              map[string]any{"author": "@author", "permalink": "@permalink"},
		"limit":               float64(40),
		"offset":              float64(0),
		"max_chars_per_field": float64(500),
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got["action"] != "collect" {
		t.Fatalf("action = %v", got["action"])
	}
	if got["selector"] != "shreddit-comment" {
		t.Fatalf("selector = %v", got["selector"])
	}
	fields, _ := got["fields"].(map[string]any)
	if fields["author"] != "@author" || fields["permalink"] != "@permalink" {
		t.Fatalf("fields = %v", got["fields"])
	}
	if got["limit"] != float64(40) {
		t.Fatalf("limit = %v", got["limit"])
	}
	if got["maxCharsPerField"] != float64(500) {
		t.Fatalf("maxCharsPerField = %v", got["maxCharsPerField"])
	}
	if res.ActionCost == nil || *res.ActionCost != 4 {
		t.Fatalf("ActionCost = %v", res.ActionCost)
	}
}

func TestBrowserLiveToolCollectForwardsArrayFields(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "text": "ok", "securityVersion": 1})
	}))
	defer srv.Close()

	tool := NewBrowserLiveTool("agent-1")
	tool.SetBaseURL(srv.URL)

	_, err := tool.Execute(context.Background(), map[string]any{
		"action":   "collect",
		"selector": "shreddit-comment",
		"fields": []any{
			map[string]any{"name": "author", "selector": "", "attr": "author"},
			map[string]any{"name": "permalink", "selector": `a[href*="/comment/"]`, "attr": "href"},
			map[string]any{"name": "content", "selector": `[slot="comment"]`, "attr": ""},
		},
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	fields, _ := got["fields"].(map[string]any)
	if fields["author"] != "@author" {
		t.Fatalf("author spec = %v", fields["author"])
	}
	if fields["permalink"] != `a[href*="/comment/"]@href` {
		t.Fatalf("permalink spec = %v", fields["permalink"])
	}
	if fields["content"] != `[slot="comment"]` {
		t.Fatalf("content spec = %v", fields["content"])
	}
}

func TestBrowserLiveToolHarvestValidation(t *testing.T) {
	tool := NewBrowserLiveTool("agent-1")
	_, err := tool.Execute(context.Background(), map[string]any{"action": "collect"})
	if err == nil || !strings.Contains(err.Error(), "selector") {
		t.Fatalf("expected collect selector error, got %v", err)
	}
	_, err = tool.Execute(context.Background(), map[string]any{"action": "expand"})
	if err == nil || !strings.Contains(err.Error(), "text_contains") {
		t.Fatalf("expected expand error, got %v", err)
	}
	_, err = tool.Execute(context.Background(), map[string]any{"action": "autoscroll"})
	if err == nil || !strings.Contains(err.Error(), "count_selector") {
		t.Fatalf("expected autoscroll error, got %v", err)
	}
}

func TestBrowserLiveToolOldExtensionHarvestHint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":              false,
			"error":           "unknown action: collect",
			"securityVersion": 0,
		})
	}))
	defer srv.Close()

	tool := NewBrowserLiveTool("agent-1")
	tool.SetBaseURL(srv.URL)
	_, err := tool.Execute(context.Background(), map[string]any{
		"action":   "collect",
		"selector": "article",
	})
	if err == nil || !strings.Contains(err.Error(), "browser_update_required") {
		t.Fatalf("expected upgrade hint, got %v", err)
	}
}

func TestBrowserLiveToolAutoscrollDefaults(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"securityVersion": 1,
			"ok":              true,
			"text":            "Autoscroll scrolls=1 count=20 at_end=false timed_out=false",
		})
	}))
	defer srv.Close()

	tool := NewBrowserLiveTool("agent-1")
	tool.SetBaseURL(srv.URL)
	res, err := tool.Execute(context.Background(), map[string]any{
		"action":         "autoscroll",
		"count_selector": "shreddit-comment",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got["countSelector"] != "shreddit-comment" {
		t.Fatalf("countSelector = %v", got["countSelector"])
	}
	if got["targetCount"] != float64(100) {
		t.Fatalf("targetCount = %v", got["targetCount"])
	}
	if got["maxScrolls"] != float64(40) {
		t.Fatalf("maxScrolls = %v", got["maxScrolls"])
	}
	if res.ActionCost == nil || *res.ActionCost != 8 {
		t.Fatalf("ActionCost = %v", res.ActionCost)
	}
}
