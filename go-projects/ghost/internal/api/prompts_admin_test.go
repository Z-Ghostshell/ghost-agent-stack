package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestPromptDumpKind(t *testing.T) {
	t.Parallel()
	cases := []struct {
		filename string
		want     string
	}{
		{"20260102-150405.000-whisper.json", "whisper"},
		{"20260102-150405.000-whisper-SUC.json", "whisper"},
		{"20260102-150405.000-whisper-FAILED.json", "whisper"},
		{"20260102-150405.000-SUC.json", "action"},
		{"20260102-150405.000-FAILED.json", "action"},
		{"20260102-150405.000-suc.json", "action"},
		{"20260102-150405.000-failed.json", "action"},
		{"20260102-150405.000-iter1.json", "iteration"},
		{"20260102-150405.000-iter12.json", "iteration"},
		{"20260102-150405.000-consolidation.json", "other"},
		{"misc.json", "other"},
	}
	for _, tc := range cases {
		if got := promptDumpKind(tc.filename); got != tc.want {
			t.Errorf("promptDumpKind(%q) = %q, want %q", tc.filename, got, tc.want)
		}
	}
}

func TestPromptDumpOutcome(t *testing.T) {
	t.Parallel()
	cases := []struct {
		filename string
		want     string
	}{
		{"20260102-150405.000-whisper-SUC.json", "suc"},
		{"20260102-150405.000-whisper-FAILED.json", "failed"},
		{"20260102-150405.000-whisper.json", ""},
		{"20260102-150405.000-SUC.json", "suc"},
		{"20260102-150405.000-FAILED.json", "failed"},
		{"20260102-150405.000-iter0.json", ""},
		{"20260102-150405.000-consolidation.json", ""},
	}
	for _, tc := range cases {
		if got := promptDumpOutcome(tc.filename); got != tc.want {
			t.Errorf("promptDumpOutcome(%q) = %q, want %q", tc.filename, got, tc.want)
		}
	}
}

func TestPromptDebugValidYMD(t *testing.T) {
	t.Parallel()
	if !promptDebugValidYMD("20260102") {
		t.Error("expected 20260102 valid")
	}
	if promptDebugValidYMD("20260231") {
		t.Error("expected invalid calendar day rejected")
	}
	if promptDebugValidYMD("2026010") || promptDebugValidYMD("abcdefgh") {
		t.Error("expected bad format rejected")
	}
}

func TestPromptDebugSortKey(t *testing.T) {
	t.Parallel()
	k1, ok1 := promptDebugSortKey("20260102-150405.000-SUC.json")
	k2, ok2 := promptDebugSortKey("20260102-160000.000-SUC.json")
	if !ok1 || !ok2 {
		t.Fatal("expected parse ok")
	}
	if k2 <= k1 {
		t.Errorf("later time should sort greater key, got k1=%d k2=%d", k1, k2)
	}
	if _, ok := promptDebugSortKey("nope.json"); ok {
		t.Error("expected no key for bad filename")
	}
}

func TestListPromptDebugFiles_threeSegmentLayout(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GHOST_PROMPT_DEBUG_DIR", root)
	mustMk := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustMk(filepath.Join(root, "agent-a", "20260102", "20260102-120000.000-SUC.json"))
	mustMk(filepath.Join(root, "agent-a", "20260103", "20260103-100000.000-SUC.json"))
	mustMk(filepath.Join(root, "agent-b", "20260102", "20260102-090000.000-FAILED.json"))
	// legacy two-segment path: ignored
	_ = os.MkdirAll(filepath.Join(root, "old"), 0o755)
	if err := os.WriteFile(filepath.Join(root, "old", "x.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// junk date folder: ignored
	mustMk(filepath.Join(root, "agent-a", "notadate", "20260102-120000.000-SUC.json"))

	var s Server
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/prompts?limit=50&date_from=20260101&date_to=20261231", nil)
	s.listPromptDebugFiles(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Items []struct {
			Path      string `json:"path"`
			AgentID   string `json:"agent_id"`
			Date      string `json:"date"`
			Filename  string `json:"filename"`
			SizeBytes int64  `json:"size_bytes"`
		} `json:"items"`
		Total  int      `json:"total"`
		Dates  []string `json:"dates"`
		Agents []string `json:"agents"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 3 {
		t.Fatalf("total want 3 got %d items=%v", out.Total, out.Items)
	}
	if len(out.Dates) != 2 {
		t.Fatalf("dates want 2 distinct got %v", out.Dates)
	}
	if len(out.Agents) != 2 {
		t.Fatalf("agents want 2 distinct agent ids got %v", out.Agents)
	}
	// Newest by filename timestamp first: 20260103 before 20260102
	if out.Items[0].Filename != "20260103-100000.000-SUC.json" {
		t.Errorf("first item want newest ts, got %v", out.Items[0])
	}
	if out.Items[0].Path != "llm/agent-a/20260103/20260103-100000.000-SUC.json" {
		t.Errorf("canonical path want llm/ prefix for legacy files, got %q", out.Items[0].Path)
	}
	if out.Items[0].SizeBytes != 2 {
		t.Errorf("size_bytes want 2 for `{}` file, got %d", out.Items[0].SizeBytes)
	}

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/admin/prompts?agent_id=agent-a&limit=50&date_from=20260101&date_to=20261231", nil)
	s.listPromptDebugFiles(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("status %d", rec2.Code)
	}
	var out2 struct {
		Dates []string `json:"dates"`
		Total int      `json:"total"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &out2); err != nil {
		t.Fatal(err)
	}
	if out2.Total != 2 {
		t.Fatalf("agent-a total want 2 got %d", out2.Total)
	}
	if len(out2.Dates) != 2 {
		t.Fatalf("dates for agent-a want 2 got %v", out2.Dates)
	}

	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodGet, "/api/admin/prompts?date=20260102", nil)
	s.listPromptDebugFiles(rec3, req3)
	var out3 struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(rec3.Body.Bytes(), &out3); err != nil {
		t.Fatal(err)
	}
	if out3.Total != 2 {
		t.Fatalf("date filter 20260102 want 2 files got %d", out3.Total)
	}
}

func TestListPromptDebugFiles_preciseTotalWalksOutsideRollingWindow(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GHOST_PROMPT_DEBUG_DIR", root)
	p := filepath.Join(root, "llm", "ag", "19990101", "19990101-120000.000-SUC.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var s Server
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/prompts?limit=50", nil)
	s.listPromptDebugFiles(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var def struct {
		Total                 int  `json:"total"`
		TruncatedRecentWindow bool `json:"truncated_recent_window"`
		TotalComplete         bool `json:"total_complete"`
		FullScan              bool `json:"full_scan"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &def); err != nil {
		t.Fatal(err)
	}
	if def.Total != 0 {
		t.Fatalf("rolling window want 1999 excluded, total=%d", def.Total)
	}
	if !def.TruncatedRecentWindow || def.TotalComplete || def.FullScan {
		t.Fatalf("unexpected flags: %+v", def)
	}

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/admin/prompts?limit=50&precise_total=1", nil)
	s.listPromptDebugFiles(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("status %d", rec2.Code)
	}
	var full struct {
		Total         int  `json:"total"`
		TotalComplete bool `json:"total_complete"`
		FullScan      bool `json:"full_scan"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &full); err != nil {
		t.Fatal(err)
	}
	if full.Total != 1 || !full.TotalComplete || !full.FullScan {
		t.Fatalf("precise_total want full scan, got %+v body=%s", full, rec2.Body.String())
	}
}

func TestListPromptDebugFiles_badDateQuery(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GHOST_PROMPT_DEBUG_DIR", root)
	var s Server
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/prompts?date=20260231", nil)
	s.listPromptDebugFiles(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400 got %d", rec.Code)
	}
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/admin/prompts?date_from=20260101", nil)
	s.listPromptDebugFiles(rec2, req2)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("want 400 for single-ended range got %d", rec2.Code)
	}
}

func TestGetPromptDebugFile_pathShape(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GHOST_PROMPT_DEBUG_DIR", root)
	p := filepath.Join(root, "a", "20260102", "20260102-120000.000-SUC.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"ok":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var s Server
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.SetPathValue("path", "a/20260102/20260102-120000.000-SUC.json")
	s.getPromptDebugFile(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200 got %d %s", rec.Code, rec.Body.String())
	}

	recLlm := httptest.NewRecorder()
	reqLlm := httptest.NewRequest(http.MethodGet, "/x", nil)
	reqLlm.SetPathValue("path", "llm/a/20260102/20260102-120000.000-SUC.json")
	s.getPromptDebugFile(recLlm, reqLlm)
	if recLlm.Code != http.StatusOK {
		t.Fatalf("llm/... path to legacy file want 200 got %d %s", recLlm.Code, recLlm.Body.String())
	}

	p2 := filepath.Join(root, "llm", "b", "20260102", "20260102-130000.000-SUC.json")
	if err := os.MkdirAll(filepath.Dir(p2), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p2, []byte(`{"layout":"new"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	recNew := httptest.NewRecorder()
	reqNew := httptest.NewRequest(http.MethodGet, "/x", nil)
	reqNew.SetPathValue("path", "llm/b/20260102/20260102-130000.000-SUC.json")
	s.getPromptDebugFile(recNew, reqNew)
	if recNew.Code != http.StatusOK {
		t.Fatalf("new llm layout want 200 got %d %s", recNew.Code, recNew.Body.String())
	}

	bad := httptest.NewRecorder()
	reqBad := httptest.NewRequest(http.MethodGet, "/x", nil)
	reqBad.SetPathValue("path", "a/x.json")
	s.getPromptDebugFile(bad, reqBad)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("want 400 got %d", bad.Code)
	}
}

func TestListPromptDebugFiles_categoryCursorCLI(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GHOST_PROMPT_DEBUG_DIR", root)
	p := filepath.Join(root, "cursor-cli", "agent-x", "20260102", "20260102-150405.000-SUC.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"tool":"cursor"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var s Server
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/prompts?category=cursor-cli&limit=50&date_from=20260101&date_to=20261231", nil)
	s.listPromptDebugFiles(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var out struct {
		Total    int    `json:"total"`
		Category string `json:"category"`
		Items    []struct {
			Path string `json:"path"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 1 || out.Category != "cursor-cli" {
		t.Fatalf("want 1 cursor-cli item, got total=%d category=%q", out.Total, out.Category)
	}
	if len(out.Items) != 1 || out.Items[0].Path != "cursor-cli/agent-x/20260102/20260102-150405.000-SUC.json" {
		t.Fatalf("unexpected item: %+v", out.Items)
	}
}
