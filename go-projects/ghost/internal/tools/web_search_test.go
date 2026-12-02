package tools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

func TestWebSearchToolName(t *testing.T) {
	t.Parallel()
	if got := tools.NewWebSearchToolSerpAPI("http://x", "k").Name(); got != "tool.web_search" {
		t.Errorf("Name() = %q, want %q", got, "tool.web_search")
	}
}

func TestWebSearchToolActionCost(t *testing.T) {
	t.Parallel()
	if got := tools.NewWebSearchToolSerpAPI("http://x", "k").ActionCost(); got != 3 {
		t.Errorf("ActionCost() = %d, want 3", got)
	}
}

func TestWebSearchToolSpec(t *testing.T) {
	t.Parallel()
	spec := tools.NewWebSearchToolSerpAPI("http://x", "k").Spec()

	if spec.Name != "tool.web_search" {
		t.Errorf("Spec().Name = %q", spec.Name)
	}
	if spec.Description == "" {
		t.Error("Spec().Description is empty; it is the only per-tool text the model sees")
	}
	props, ok := spec.Parameters["properties"].(map[string]any)
	if !ok {
		t.Fatalf("Spec().Parameters[properties] is %T, want map[string]any", spec.Parameters["properties"])
	}
	for _, key := range []string{"query", "num_results"} {
		if _, ok := props[key]; !ok {
			t.Errorf("Spec() missing property %q", key)
		}
	}
	// The provider adapters type-assert this concretely; []any would break them.
	req, ok := spec.Parameters["required"].([]string)
	if !ok {
		t.Fatalf("Spec().Parameters[required] is %T, want []string", spec.Parameters["required"])
	}
	if len(req) != 1 || req[0] != "query" {
		t.Errorf("Spec().required = %v, want [query]", req)
	}
}

func TestWebSearchToolMissingQuery(t *testing.T) {
	t.Parallel()
	tool := tools.NewWebSearchToolSerpAPI("http://x", "k")

	for _, params := range []map[string]any{
		{},
		{"query": ""},
		{"query": "   "},
		{"query": 42},
	} {
		result, err := tool.Execute(context.Background(), params)
		if err == nil {
			t.Errorf("Execute(%v) = nil error, want a validation error", params)
		}
		if result != nil {
			t.Errorf("Execute(%v) returned a result alongside the error", params)
		}
	}
}

// serpBody builds a SerpAPI-shaped response.
func serpBody(t *testing.T, results []map[string]any, extra map[string]any) string {
	t.Helper()
	payload := map[string]any{"organic_results": results}
	for k, v := range extra {
		payload[k] = v
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal test payload: %v", err)
	}
	return string(b)
}

func TestWebSearchToolSerpAPISuccess(t *testing.T) {
	t.Parallel()
	var gotQuery, gotEngine, gotKey, gotNum string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		gotQuery, gotEngine, gotKey, gotNum = q.Get("q"), q.Get("engine"), q.Get("api_key"), q.Get("num")
		w.Header().Set("Content-Type", "application/json")
		// Deliberately out of position order to prove the tool sorts by position.
		_, _ = fmt.Fprint(w, serpBody(t, []map[string]any{
			{"position": 2, "title": "Second Source", "link": "https://b.example/2", "snippet": "Second snippet."},
			{"position": 1, "title": "First Source", "link": "https://a.example/1", "snippet": "First snippet."},
			{"position": 3, "title": "Third Source", "link": "https://c.example/3"},
		}, nil))
	}))
	defer srv.Close()

	tool := tools.NewWebSearchToolSerpAPI(srv.URL, "test-key")
	result, err := tool.Execute(context.Background(), map[string]any{"query": "container price 2026"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0. Output:\n%s", result.ExitCode, result.Output)
	}

	if gotEngine != "google" {
		t.Errorf("engine param = %q, want google", gotEngine)
	}
	if gotQuery != "container price 2026" {
		t.Errorf("q param = %q", gotQuery)
	}
	if gotKey != "test-key" {
		t.Errorf("api_key param = %q", gotKey)
	}
	if gotNum != "6" {
		t.Errorf("num param = %q, want the default 6", gotNum)
	}

	out := result.Output
	for _, want := range []string{
		"Web search: container price 2026",
		"[1] First Source", "https://a.example/1", "First snippet.",
		"[2] Second Source", "https://b.example/2",
		"[3] Third Source", "https://c.example/3",
		"(no snippet)", // the third result has none
		"3 results via serpapi",
		"use tool.web_read on a URL before quoting it",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	// Ordering by position, not by response order.
	if strings.Index(out, "First Source") > strings.Index(out, "Second Source") {
		t.Errorf("results not sorted by position:\n%s", out)
	}
	if strings.Contains(out, "test-key") {
		t.Errorf("api key leaked into model-visible output:\n%s", out)
	}
}

func TestWebSearchToolSerpAPIAnswerBox(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, serpBody(t,
			[]map[string]any{{"position": 1, "title": "Organic", "link": "https://a.example/1", "snippet": "s"}},
			map[string]any{"answer_box": map[string]any{
				"title":  "Average price",
				"answer": "$1,750",
				"link":   "https://box.example/answer",
			}}))
	}))
	defer srv.Close()

	result, err := tools.NewWebSearchToolSerpAPI(srv.URL, "k").
		Execute(context.Background(), map[string]any{"query": "price"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(result.Output, "[1] Answer box: Average price") {
		t.Errorf("answer box not surfaced first:\n%s", result.Output)
	}
	if !strings.Contains(result.Output, "$1,750") {
		t.Errorf("answer box text missing:\n%s", result.Output)
	}
	if !strings.Contains(result.Output, "[2] Organic") {
		t.Errorf("organic result should follow the answer box:\n%s", result.Output)
	}
}

// SerpAPI reports quota and key failures with HTTP 200 and an "error" field, so a
// status-only check would treat them as success.
func TestWebSearchToolSerpAPIErrorFieldWithHTTP200(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"error":"Invalid API key. Your API key should be here: https://serpapi.com/manage-api-key"}`)
	}))
	defer srv.Close()

	result, err := tools.NewWebSearchToolSerpAPI(srv.URL, "bad").
		Execute(context.Background(), map[string]any{"query": "x"})
	if err != nil {
		t.Fatalf("Execute() error = %v, want a failed result instead", err)
	}
	if result.ExitCode != 1 {
		t.Errorf("ExitCode = %d, want 1. Output:\n%s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "Invalid API key") {
		t.Errorf("output should carry the upstream reason:\n%s", result.Output)
	}
	if !strings.Contains(result.Output, "serpapi") {
		t.Errorf("output should name the provider:\n%s", result.Output)
	}
}

func TestWebSearchToolSerpAPIHTTPError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"error":"unauthorized"}`)
	}))
	defer srv.Close()

	result, err := tools.NewWebSearchToolSerpAPI(srv.URL, "k").
		Execute(context.Background(), map[string]any{"query": "x"})
	if err != nil {
		t.Fatalf("Execute() error = %v, want a failed result instead", err)
	}
	if result.ExitCode != 1 {
		t.Errorf("ExitCode = %d, want 1", result.ExitCode)
	}
	if !strings.Contains(result.Output, "401") {
		t.Errorf("output should mention the status:\n%s", result.Output)
	}
}

func TestWebSearchToolSerpAPIMalformedJSON(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{not json at all`)
	}))
	defer srv.Close()

	result, err := tools.NewWebSearchToolSerpAPI(srv.URL, "k").
		Execute(context.Background(), map[string]any{"query": "x"})
	if err != nil {
		t.Fatalf("Execute() error = %v, want a failed result instead", err)
	}
	if result.ExitCode != 1 {
		t.Errorf("ExitCode = %d, want 1", result.ExitCode)
	}
}

func TestWebSearchToolNoResults(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"organic_results":[]}`)
	}))
	defer srv.Close()

	result, err := tools.NewWebSearchToolSerpAPI(srv.URL, "k").
		Execute(context.Background(), map[string]any{"query": "nothing at all"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	// "Nothing found" is a valid answer, not a failure — the model should report it
	// rather than retrying against an apparent error.
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0 for an empty result set", result.ExitCode)
	}
	if !strings.Contains(result.Output, "No results.") {
		t.Errorf("output should say no results:\n%s", result.Output)
	}
}

func TestWebSearchToolNumResultsClamped(t *testing.T) {
	t.Parallel()
	var gotNum string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotNum = r.URL.Query().Get("num")
		_, _ = fmt.Fprint(w, `{"organic_results":[]}`)
	}))
	defer srv.Close()
	tool := tools.NewWebSearchToolSerpAPI(srv.URL, "k")

	// JSON numbers decode as float64; an int-only assertion would silently default.
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"float64 over max clamps to 10", float64(99), "10"},
		{"float64 in range passes", float64(3), "3"},
		{"int in range passes", 4, "4"},
		{"zero falls back to default", float64(0), "6"},
		{"negative falls back to default", float64(-5), "6"},
		{"absent falls back to default", nil, "6"},
	}
	for _, tc := range tests {
		params := map[string]any{"query": "x"}
		if tc.value != nil {
			params["num_results"] = tc.value
		}
		if _, err := tool.Execute(context.Background(), params); err != nil {
			t.Fatalf("%s: Execute() error = %v", tc.name, err)
		}
		if gotNum != tc.want {
			t.Errorf("%s: num param = %q, want %q", tc.name, gotNum, tc.want)
		}
	}
}

func TestWebSearchToolOutputCapped(t *testing.T) {
	t.Parallel()
	huge := strings.Repeat("lorem ipsum dolor sit amet ", 4000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		results := make([]map[string]any, 0, 10)
		for i := range 10 {
			results = append(results, map[string]any{
				"position": i + 1,
				"title":    strings.Repeat("T", 5000),
				"link":     fmt.Sprintf("https://e.example/%d", i),
				"snippet":  huge,
			})
		}
		_, _ = fmt.Fprint(w, serpBody(t, results, nil))
	}))
	defer srv.Close()

	result, err := tools.NewWebSearchToolSerpAPI(srv.URL, "k").
		Execute(context.Background(), map[string]any{"query": "x", "num_results": float64(10)})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	// Nothing downstream truncates a tool result before it enters model context.
	if len(result.Output) > 65536+64 {
		t.Errorf("len(output) = %d, want <= ~65536", len(result.Output))
	}
}

// Regression, and the most consequential one in this file. net/http wraps transport
// failures in *url.Error, whose Error() prints the whole request URL — including
// ?api_key= / ?key=. That error string becomes model-visible tool output, so an
// unredacted DNS failure or timeout pasted the provider credential straight into the
// agent's context, where it would persist in the dialog transcript and could be
// written into a vault note.
func TestWebSearchToolDoesNotLeakAPIKeyOnTransportFailure(t *testing.T) {
	t.Parallel()
	const serpKey = "SECRET_SERPAPI_KEY_abc123"
	const geminiKey = "AIzaSECRETGEMINIKEYvalue"

	tests := []struct {
		name string
		tool *tools.WebSearchTool
		key  string
	}{
		{"serpapi", tools.NewWebSearchToolSerpAPI("https://serpapi-nonexistent-zzz.invalid/search.json", serpKey), serpKey},
		{"gemini", tools.NewWebSearchToolGemini("https://gemini-nonexistent-zzz.invalid/v1beta/models", geminiKey), geminiKey},
	}
	for _, tc := range tests {
		result, err := tc.tool.Execute(context.Background(), map[string]any{"query": "anything"})
		if err != nil {
			t.Fatalf("%s: Execute() error = %v, want a failed result instead", tc.name, err)
		}
		if result.ExitCode != 1 {
			t.Errorf("%s: ExitCode = %d, want 1", tc.name, result.ExitCode)
		}
		if strings.Contains(result.Output, tc.key) {
			t.Errorf("%s: API KEY LEAKED into model-visible output:\n%s", tc.name, result.Output)
		}
		if !strings.Contains(result.Output, "[redacted]") {
			t.Errorf("%s: expected a [redacted] marker where the key was:\n%s", tc.name, result.Output)
		}
	}
}

func TestWebSearchToolDoesNotLeakAPIKeyOnTimeout(t *testing.T) {
	t.Parallel()
	const key = "SECRET_SERPAPI_KEY_timeout_path"
	// A server that never responds, so the client's own timeout produces the error.
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	tool := tools.NewWebSearchToolSerpAPI(srv.URL+"/search.json", key)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	result, err := tool.Execute(ctx, map[string]any{"query": "anything"})
	if err != nil {
		t.Fatalf("Execute() error = %v, want a failed result instead", err)
	}
	if strings.Contains(result.Output, key) {
		t.Errorf("API KEY LEAKED on the timeout path:\n%s", result.Output)
	}
}

// groundingBody builds a Gemini google_search grounding response.
func groundingBody(t *testing.T, answer string, chunks []map[string]any) string {
	t.Helper()
	payload := map[string]any{
		"candidates": []map[string]any{{
			"content":           map[string]any{"role": "model", "parts": []map[string]any{{"text": answer}}},
			"groundingMetadata": map[string]any{"groundingChunks": chunks},
		}},
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal test payload: %v", err)
	}
	return string(b)
}

// The two backends must be indistinguishable in shape to the model — only the footer
// and the (no snippet) markers differ. This is the contract the design rests on.
func TestWebSearchToolGeminiFallbackMatchesSerpAPIShape(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, ":generateContent") {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		// No explicit router auth, so the key rides in the query parameter.
		if got := r.URL.Query().Get("key"); got != "g-key" {
			t.Errorf("key param = %q, want g-key", got)
		}
		_, _ = fmt.Fprint(w, groundingBody(t, "Sources agree prices are flat.", []map[string]any{
			{"web": map[string]any{"uri": "https://a.example/1", "title": "First Source"}},
			{"web": map[string]any{"uri": "https://b.example/2", "title": "Second Source"}},
		}))
	}))
	defer srv.Close()

	result, err := tools.NewWebSearchToolGemini(srv.URL, "g-key").
		Execute(context.Background(), map[string]any{"query": "container price 2026"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0. Output:\n%s", result.ExitCode, result.Output)
	}

	out := result.Output
	for _, want := range []string{
		"Web search: container price 2026",
		"[1] First Source", "https://a.example/1",
		"Sources agree prices are flat.", // the shared answer rides on result 1
		"[2] Second Source", "https://b.example/2",
		"(no snippet)", // grounding gives no per-result snippets
		"2 results via gemini-grounding",
		"use tool.web_read on a URL before quoting it",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	// Structural equivalence with the SerpAPI path: same header, same [N] numbering,
	// same indented-URL layout, same footer sentence.
	if !strings.HasPrefix(out, "Web search: ") {
		t.Errorf("header differs from the SerpAPI shape:\n%s", out)
	}
	if !strings.Contains(out, "\n    https://a.example/1\n") {
		t.Errorf("URL is not indented like the SerpAPI shape:\n%s", out)
	}
}

func TestWebSearchToolGeminiNoGroundingChunks(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, groundingBody(t, "An answer with no sources.", nil))
	}))
	defer srv.Close()

	result, err := tools.NewWebSearchToolGemini(srv.URL, "k").
		Execute(context.Background(), map[string]any{"query": "x"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0", result.ExitCode)
	}
	if !strings.Contains(result.Output, "No results.") {
		t.Errorf("grounding with no chunks should read as no results:\n%s", result.Output)
	}
}

func TestWebSearchToolGeminiAPIError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"error":{"code":429,"message":"Resource has been exhausted"}}`)
	}))
	defer srv.Close()

	result, err := tools.NewWebSearchToolGemini(srv.URL, "k").
		Execute(context.Background(), map[string]any{"query": "x"})
	if err != nil {
		t.Fatalf("Execute() error = %v, want a failed result instead", err)
	}
	if result.ExitCode != 1 {
		t.Errorf("ExitCode = %d, want 1", result.ExitCode)
	}
	if !strings.Contains(result.Output, "exhausted") {
		t.Errorf("output should carry the upstream reason:\n%s", result.Output)
	}
}

func TestWebSearchToolGeminiRespectsNumResults(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunks := make([]map[string]any, 0, 8)
		for i := range 8 {
			chunks = append(chunks, map[string]any{
				"web": map[string]any{"uri": fmt.Sprintf("https://e.example/%d", i), "title": fmt.Sprintf("S%d", i)},
			})
		}
		_, _ = fmt.Fprint(w, groundingBody(t, "answer", chunks))
	}))
	defer srv.Close()

	result, err := tools.NewWebSearchToolGemini(srv.URL, "k").
		Execute(context.Background(), map[string]any{"query": "x", "num_results": float64(2)})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(result.Output, "2 results via gemini-grounding") {
		t.Errorf("grounding chunks not truncated to num_results:\n%s", result.Output)
	}
	if strings.Contains(result.Output, "[3]") {
		t.Errorf("more results returned than requested:\n%s", result.Output)
	}
}
