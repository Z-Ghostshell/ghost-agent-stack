package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/actionenv"
)

func TestListActionEnvBundles(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GHOST_PROMPT_DEBUG_DIR", root)
	ae := filepath.Join(root, "agent-environment", "agent-1", "20060102-150405.000")
	if err := os.MkdirAll(ae, 0o755); err != nil {
		t.Fatal(err)
	}
	m := actionenv.ManifestV1{
		Schema: 1, Bundle: "action-env", RunID: "20060102-150405.000", AgentID: "agent-1",
		Trigger: "inbox", Terminal: "SUC", CapturedAtRFC3339: "2006-01-02T15:04:05Z",
	}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(ae, "manifest.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	var s Server
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/action-env", nil)
	s.listActionEnvBundles(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Items []struct {
			AgentID string `json:"agent_id"`
			RunID   string `json:"run_id"`
		} `json:"items"`
		Total            int    `json:"total"`
		PromptDebugDir   string `json:"prompt_debug_dir"`
		AgentEnvironment string `json:"agent_environment"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 1 || len(out.Items) != 1 {
		t.Fatalf("expected 1 item, got total=%d len=%d", out.Total, len(out.Items))
	}
	if out.Items[0].AgentID != "agent-1" || out.Items[0].RunID != "20060102-150405.000" {
		t.Fatalf("unexpected item: %#v", out.Items[0])
	}
	if out.PromptDebugDir == "" {
		t.Fatal("expected prompt_debug_dir in response")
	}
	if out.AgentEnvironment != "agent-environment" {
		t.Fatalf("agent_environment: %q", out.AgentEnvironment)
	}
}

func TestListActionEnvBundles_partialManifestRead(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GHOST_PROMPT_DEBUG_DIR", root)
	base := filepath.Join(root, "agent-environment", "heavy-agent")
	// Enough bundles to exceed read cap at default floor (512) with tiny limit.
	const nBundles = actionEnvManifestReadFloor + 3
	for i := 0; i < nBundles; i++ {
		rid := fmt.Sprintf("19990102-120000.%03d", i)
		ae := filepath.Join(base, rid)
		if err := os.MkdirAll(ae, 0o755); err != nil {
			t.Fatal(err)
		}
		m := actionenv.ManifestV1{
			Schema: 1, Bundle: "action-env", RunID: rid, AgentID: "heavy-agent",
			Trigger: "inbox", Terminal: "SUC", CapturedAtRFC3339: "1999-01-02T12:00:00Z",
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ae, "manifest.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var s Server
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/action-env?limit=5&agent_id=heavy-agent", nil)
	s.listActionEnvBundles(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Total               int   `json:"total"`
		PartialManifestRead bool  `json:"partial_manifest_read"`
		BundlesScanned      int   `json:"bundles_scanned"`
		ManifestsRead       int   `json:"manifests_read"`
		Items               []any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Total != nBundles || out.BundlesScanned != nBundles {
		t.Fatalf("bundles counted wrong: %+v", out)
	}
	if !out.PartialManifestRead || out.ManifestsRead != actionEnvManifestReadFloor {
		t.Fatalf("expected partial read cap at floor=%d got %+v", actionEnvManifestReadFloor, out)
	}
	if len(out.Items) > 5 {
		t.Fatalf("limit 5 violated: %d", len(out.Items))
	}
}

func TestListActionEnvBundles_promptDebugUnset(t *testing.T) {
	if err := os.Unsetenv("GHOST_PROMPT_DEBUG_DIR"); err != nil {
		t.Fatal(err)
	}
	var s Server
	s.cp = nil
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/action-env", nil)
	s.listActionEnvBundles(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status want 503, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestGetActionEnvAssets(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GHOST_PROMPT_DEBUG_DIR", root)
	ae := filepath.Join(root, "agent-environment", "a1", "r1")
	if err := os.MkdirAll(filepath.Join(ae, "db"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ae, "manifest.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ae, "db", "x.json"), []byte(`[]`), 0o644); err != nil {
		t.Fatal(err)
	}
	var s Server
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/action-env/a1/r1/assets", nil)
	req.SetPathValue("agent_id", "a1")
	req.SetPathValue("run_id", "r1")
	s.getActionEnvAssets(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Assets []struct {
			Path      string `json:"path"`
			SizeBytes int64  `json:"size_bytes"`
		} `json:"assets"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Count < 2 {
		t.Fatalf("expected at least 2 files, got %d", out.Count)
	}
}

func TestActionEnvBundlePathPromptDebugRejectsDotDot(t *testing.T) {
	if _, ok := actionEnvBundlePathPromptDebug("/data", "..", "r"); ok {
		t.Fatal("expected reject")
	}
}
