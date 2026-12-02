package tools_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

// newTestWebReadTool relaxes the outbound address policy, because httptest servers
// bind 127.0.0.1 — which the production policy correctly refuses. The guard itself is
// covered by the Blocked* tests below and by urlguard_test.go.
func newTestWebReadTool() *tools.WebReadTool {
	tool := tools.NewWebReadTool()
	tool.SetAllowPrivateHosts(true)
	return tool
}

func TestWebReadToolName(t *testing.T) {
	t.Parallel()
	if got := tools.NewWebReadTool().Name(); got != "tool.web_read" {
		t.Errorf("Name() = %q, want %q", got, "tool.web_read")
	}
}

func TestWebReadToolActionCost(t *testing.T) {
	t.Parallel()
	if got := tools.NewWebReadTool().ActionCost(); got != 2 {
		t.Errorf("ActionCost() = %d, want 2", got)
	}
}

func TestWebReadToolSpec(t *testing.T) {
	t.Parallel()
	spec := tools.NewWebReadTool().Spec()

	if spec.Name != "tool.web_read" {
		t.Errorf("Spec().Name = %q", spec.Name)
	}
	if spec.Description == "" {
		t.Error("Spec().Description is empty; it is the only per-tool text the model sees")
	}
	props, ok := spec.Parameters["properties"].(map[string]any)
	if !ok {
		t.Fatalf("Spec().Parameters[properties] is %T, want map[string]any", spec.Parameters["properties"])
	}
	for _, key := range []string{"url", "max_chars"} {
		if _, ok := props[key]; !ok {
			t.Errorf("Spec() missing property %q", key)
		}
	}
	req, ok := spec.Parameters["required"].([]string)
	if !ok {
		t.Fatalf("Spec().Parameters[required] is %T, want []string", spec.Parameters["required"])
	}
	if len(req) != 1 || req[0] != "url" {
		t.Errorf("Spec().required = %v, want [url]", req)
	}
}

func TestWebReadToolMissingURL(t *testing.T) {
	t.Parallel()
	tool := newTestWebReadTool()

	for _, params := range []map[string]any{{}, {"url": ""}, {"url": "  "}, {"url": 42}} {
		result, err := tool.Execute(context.Background(), params)
		if err == nil {
			t.Errorf("Execute(%v) = nil error, want a validation error", params)
		}
		if result != nil {
			t.Errorf("Execute(%v) returned a result alongside the error", params)
		}
	}
}

func TestWebReadToolSuccess(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ua := r.Header.Get("User-Agent"); !strings.Contains(ua, "GhostAgent") {
			t.Errorf("User-Agent = %q, want it to identify Ghost", ua)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<html><head><title>Container Costs</title>
<style>.x{color:red}</style></head><body>
<header><nav>site nav junk</nav></header>
<article><h1>Used 40ft prices</h1>
<p>Cargo-worthy units start near $1,750.</p>
<h2>New one-trip</h2><p>New units list at $4,100.</p></article>
<footer>footer junk</footer><script>var s = "script junk"</script>
</body></html>`)
	}))
	defer srv.Close()

	result, err := newTestWebReadTool().Execute(context.Background(), map[string]any{"url": srv.URL})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0. Output:\n%s", result.ExitCode, result.Output)
	}

	lines := strings.SplitN(result.Output, "\n", 3)
	if lines[0] != "# Container Costs" {
		t.Errorf("first line = %q, want the markdown title", lines[0])
	}
	if lines[1] != srv.URL {
		t.Errorf("second line = %q, want the final URL %q", lines[1], srv.URL)
	}
	for _, want := range []string{"# Used 40ft prices", "$1,750", "## New one-trip", "$4,100"} {
		if !strings.Contains(result.Output, want) {
			t.Errorf("output missing %q:\n%s", want, result.Output)
		}
	}
	for _, leaked := range []string{"site nav junk", "footer junk", "script junk", "color:red"} {
		if strings.Contains(result.Output, leaked) {
			t.Errorf("output leaked boilerplate %q:\n%s", leaked, result.Output)
		}
	}
}

// The model should cite where it landed, not the URL it asked for.
func TestWebReadToolReportsFinalURLAfterRedirect(t *testing.T) {
	t.Parallel()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, srv.URL+"/final", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<html><head><title>Landed</title></head><body><p>Arrived.</p></body></html>`)
	}))
	defer srv.Close()

	result, err := newTestWebReadTool().Execute(context.Background(), map[string]any{"url": srv.URL + "/start"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(result.Output, srv.URL+"/final") {
		t.Errorf("output should cite the post-redirect URL:\n%s", result.Output)
	}
}

func TestWebReadToolBlockedScheme(t *testing.T) {
	t.Parallel()
	// Guard runs before any request, so the production tool is used here.
	tool := tools.NewWebReadTool()

	for _, raw := range []string{"file:///etc/passwd", "gopher://x/", "data:text/html,x", "ftp://x/"} {
		result, err := tool.Execute(context.Background(), map[string]any{"url": raw})
		if err != nil {
			t.Fatalf("Execute(%q) error = %v, want a refused result instead", raw, err)
		}
		if result.ExitCode != 1 {
			t.Errorf("Execute(%q) ExitCode = %d, want 1", raw, result.ExitCode)
		}
		if !strings.Contains(result.Output, "Refused") {
			t.Errorf("Execute(%q) output = %q, want a refusal message", raw, result.Output)
		}
	}
}

// Proves the guard is actually wired into Execute, not merely present in the package.
func TestWebReadToolBlockedLoopback(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `<html><body><p>should never be read</p></body></html>`)
	}))
	defer srv.Close()

	// Production tool: no SetAllowPrivateHosts.
	result, err := tools.NewWebReadTool().Execute(context.Background(), map[string]any{"url": srv.URL})
	if err != nil {
		t.Fatalf("Execute() error = %v, want a refused result instead", err)
	}
	if result.ExitCode != 1 {
		t.Fatalf("ExitCode = %d, want 1 — the SSRF guard is not wired in. Output:\n%s", result.ExitCode, result.Output)
	}
	if strings.Contains(result.Output, "should never be read") {
		t.Errorf("loopback page body reached the model:\n%s", result.Output)
	}
}

func TestWebReadToolBlockedMetadataEndpoint(t *testing.T) {
	t.Parallel()
	result, err := tools.NewWebReadTool().
		Execute(context.Background(), map[string]any{"url": "http://169.254.169.254/latest/meta-data/"})
	if err != nil {
		t.Fatalf("Execute() error = %v, want a refused result instead", err)
	}
	if result.ExitCode != 1 {
		t.Errorf("cloud metadata endpoint was not refused. Output:\n%s", result.Output)
	}
}

func TestWebReadToolBlockedPort(t *testing.T) {
	t.Parallel()
	// The in-cluster services an agent must not reach.
	for _, raw := range []string{
		"http://ghostvault:8080/v1/collections",
		"http://example.com:5432/",
		"http://toolbox-devtools:9090/health",
	} {
		result, err := tools.NewWebReadTool().Execute(context.Background(), map[string]any{"url": raw})
		if err != nil {
			t.Fatalf("Execute(%q) error = %v, want a refused result instead", raw, err)
		}
		if result.ExitCode != 1 {
			t.Errorf("Execute(%q) ExitCode = %d, want 1", raw, result.ExitCode)
		}
		if !strings.Contains(result.Output, "port") {
			t.Errorf("Execute(%q) output should mention the port: %q", raw, result.Output)
		}
	}
}

func TestWebReadToolHTTPError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, "Not Found — try the archive")
	}))
	defer srv.Close()

	result, err := newTestWebReadTool().Execute(context.Background(), map[string]any{"url": srv.URL})
	if err != nil {
		t.Fatalf("Execute() error = %v, want a failed result instead", err)
	}
	if result.ExitCode != 1 {
		t.Errorf("ExitCode = %d, want 1", result.ExitCode)
	}
	if !strings.Contains(result.Output, "HTTP 404") {
		t.Errorf("output should name the status:\n%s", result.Output)
	}
	// A 404 body often says where to look instead; the model should see it.
	if !strings.Contains(result.Output, "try the archive") {
		t.Errorf("output should include the body preview:\n%s", result.Output)
	}
}

func TestWebReadToolNonReadableContentType(t *testing.T) {
	t.Parallel()
	for _, ct := range []string{"application/pdf", "image/png", "application/octet-stream", "video/mp4"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", ct)
			_, _ = fmt.Fprint(w, "\x00\x01binary")
		}))

		result, err := newTestWebReadTool().Execute(context.Background(), map[string]any{"url": srv.URL})
		srv.Close()
		if err != nil {
			t.Fatalf("Execute() with %s error = %v", ct, err)
		}
		if result.ExitCode != 1 {
			t.Errorf("%s: ExitCode = %d, want 1", ct, result.ExitCode)
		}
		if !strings.Contains(result.Output, ct) {
			t.Errorf("%s: output should name the content type: %q", ct, result.Output)
		}
	}
}

func TestWebReadToolTextPassthrough(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ ct, body string }{
		{"text/plain", "line one\nline two"},
		{"application/json", `{"price": 1750}`},
		{"text/csv", "grade,price\nused,1750"},
		{"application/xml", `<price>1750</price>`},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", tc.ct)
			_, _ = fmt.Fprint(w, tc.body)
		}))

		result, err := newTestWebReadTool().Execute(context.Background(), map[string]any{"url": srv.URL})
		srv.Close()
		if err != nil {
			t.Fatalf("Execute() with %s error = %v", tc.ct, err)
		}
		if result.ExitCode != 0 {
			t.Errorf("%s: ExitCode = %d, want 0. Output:\n%s", tc.ct, result.ExitCode, result.Output)
		}
		// Passed through verbatim, not HTML-extracted, so exact JSON/CSV survives.
		if !strings.Contains(result.Output, tc.body) {
			t.Errorf("%s: body not passed through verbatim:\n%s", tc.ct, result.Output)
		}
	}
}

func TestWebReadToolMaxCharsRespected(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, "<html><body>"+strings.Repeat("<p>0123456789</p>", 5000)+"</body></html>")
	}))
	defer srv.Close()

	result, err := newTestWebReadTool().
		Execute(context.Background(), map[string]any{"url": srv.URL, "max_chars": float64(800)})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(result.Output, "(truncated at 800 chars") {
		t.Errorf("output should carry a truncation marker naming the limit:\n%s", result.Output[max(0, len(result.Output)-200):])
	}
	// Header, URL, and the marker add a little on top of the text budget.
	if len(result.Output) > 800+400 {
		t.Errorf("len(output) = %d, want close to max_chars=800", len(result.Output))
	}
}

func TestWebReadToolMaxCharsClamped(t *testing.T) {
	t.Parallel()
	body := "<html><body><p>" + strings.Repeat("x", 100000) + "</p></body></html>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, body)
	}))
	defer srv.Close()
	tool := newTestWebReadTool()

	// Over the ceiling clamps to 60000.
	result, err := tool.Execute(context.Background(), map[string]any{"url": srv.URL, "max_chars": float64(999999)})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(result.Output, "(truncated at 60000 chars") {
		t.Errorf("max_chars should clamp to 60000, got:\n%s", result.Output[max(0, len(result.Output)-200):])
	}

	// Below the floor clamps to 500.
	result, err = tool.Execute(context.Background(), map[string]any{"url": srv.URL, "max_chars": float64(1)})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(result.Output, "(truncated at 500 chars") {
		t.Errorf("max_chars should clamp to 500, got:\n%s", result.Output[max(0, len(result.Output)-200):])
	}
}

func TestWebReadToolNoReadableText(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		// A page that is entirely boilerplate.
		_, _ = fmt.Fprint(w, `<html><body><script>var a=1</script><nav>nav</nav></body></html>`)
	}))
	defer srv.Close()

	result, err := newTestWebReadTool().Execute(context.Background(), map[string]any{"url": srv.URL})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(result.Output, "no readable text") {
		t.Errorf("output should say so explicitly rather than looking empty:\n%q", result.Output)
	}
}
