package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
)

const (
	testTenant     = "tenant-1"
	testCollection = "11111111-1111-1111-1111-111111111111"
)

func testCLI(server *httptest.Server) *cli {
	return &cli{baseURL: server.URL, token: "test-secret", http: server.Client()}
}

func writeTestFile(t *testing.T, root, name, contents string) {
	t.Helper()
	fullPath := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()
	runErr := fn()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out), runErr
}

func collectionListResponse(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"collections":[{"ID":%q,"Name":"docs"}]}`, testCollection)
}

func TestCollectSyncFilesRecursiveStableMIMEAndEmpty(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "z.txt", "z")
	writeTestFile(t, root, "nested/a.md", "a")
	writeTestFile(t, root, "nested/data.unknown", "data")
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	files, err := collectSyncFiles(root, "managed/docs")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, file := range files {
		got = append(got, file.relPath+"|"+file.remotePath)
	}
	want := []string{
		"nested/a.md|managed/docs/nested/a.md",
		"nested/data.unknown|managed/docs/nested/data.unknown",
		"z.txt|managed/docs/z.txt",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("files mismatch\ngot:  %#v\nwant: %#v", got, want)
	}

	empty, err := collectSyncFiles(filepath.Join(root, "empty"), "managed/docs")
	if err != nil {
		t.Fatal(err)
	}
	if len(empty) != 0 {
		t.Fatalf("empty directory returned %d files", len(empty))
	}
}

func TestCollectSyncFilesRejectsSymlinksAndSpecialFiles(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "target.md", "target")
	if err := os.Symlink(filepath.Join(root, "target.md"), filepath.Join(root, "link.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := collectSyncFiles(root, "managed"); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink error, got %v", err)
	}

	if runtime.GOOS != "windows" {
		specialRoot := t.TempDir()
		if err := syscall.Mkfifo(filepath.Join(specialRoot, "pipe"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := collectSyncFiles(specialRoot, "managed"); err == nil || !strings.Contains(err.Error(), "special file") {
			t.Fatalf("expected special-file error, got %v", err)
		}
	}
}

func TestCollectSyncFilesMatchesServerPathValidation(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "a..b.md", "body")
	if _, err := collectSyncFiles(root, "managed"); err == nil || !strings.Contains(err.Error(), "invalid relative path") {
		t.Fatalf("expected invalid-path error, got %v", err)
	}
}

func TestManagedPrefixRejection(t *testing.T) {
	for _, prefix := range []string{"", "/", ".", "../x", "x/../y", "x..y", "/absolute", `x\\y`, "x//y", "x/./y"} {
		t.Run(strings.ReplaceAll(prefix, "/", "_"), func(t *testing.T) {
			if cleaned, err := cleanManagedPrefix(prefix); err == nil {
				t.Fatalf("cleanManagedPrefix(%q) = %q, want error", prefix, cleaned)
			}
		})
	}
	if got, err := cleanManagedPrefix("managed/docs/"); err != nil || got != "managed/docs" {
		t.Fatalf("clean valid prefix = %q, %v", got, err)
	}
}

func TestSyncDirExactCollectionLookupAndUploadOrder(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "b.md", "b")
	writeTestFile(t, root, "a file.json", `{}`)
	var uploads []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Errorf("missing authorization")
		}
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
			collectionListResponse(w)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/list"):
			if got := r.URL.Query().Get("limit"); got != "1000" {
				t.Errorf("limit = %q", got)
			}
			if got := r.URL.Query().Get("prefix"); got != "managed/" {
				t.Errorf("prefix = %q", got)
			}
			fmt.Fprint(w, `{"documents":[]}`)
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/paths/"):
			uploads = append(uploads, strings.TrimPrefix(r.URL.Path, "/v1/tenants/tenant-1/collections/"+testCollection+"/paths/"))
			if r.URL.Query().Has("mime") {
				t.Error("sync-dir should let GhostVault infer MIME from the path")
			}
			fmt.Fprint(w, `{"status":"pending"}`)
		default:
			http.Error(w, "unexpected request", http.StatusNotFound)
		}
	}))
	defer server.Close()

	out, err := captureStdout(t, func() error {
		return testCLI(server).syncDir([]string{testTenant, testCollection, root, "-prefix", "managed"})
	})
	if err != nil {
		t.Fatal(err)
	}
	wantUploads := []string{"managed/a file.json", "managed/b.md"}
	if !reflect.DeepEqual(uploads, wantUploads) {
		t.Fatalf("upload order = %#v, want %#v", uploads, wantUploads)
	}
	if strings.Contains(out, "test-secret") || !strings.Contains(out, `"uploaded": 2`) {
		t.Fatalf("bad summary: %s", out)
	}
}

func TestSyncDirOptionalCreateAndConflictRelist(t *testing.T) {
	for _, tc := range []struct {
		name     string
		conflict bool
	}{
		{name: "create"},
		{name: "conflict relist", conflict: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			var lists, creates int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
					lists++
					if tc.conflict && lists == 2 {
						collectionListResponse(w)
					} else {
						fmt.Fprint(w, `{"collections":[]}`)
					}
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/collections"):
					creates++
					if tc.conflict {
						http.Error(w, "already exists", http.StatusConflict)
					} else {
						w.WriteHeader(http.StatusCreated)
						fmt.Fprintf(w, `{"ID":%q,"Name":"docs"}`, testCollection)
					}
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/list"):
					fmt.Fprint(w, `{"documents":[]}`)
				default:
					http.Error(w, "unexpected", http.StatusNotFound)
				}
			}))
			defer server.Close()
			_, err := captureStdout(t, func() error {
				return testCLI(server).syncDir([]string{testTenant, "docs", root, "-prefix", "managed", "-create-collection"})
			})
			if err != nil {
				t.Fatal(err)
			}
			if creates != 1 || lists != 1+boolInt(tc.conflict) {
				t.Fatalf("creates=%d lists=%d", creates, lists)
			}
		})
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"collections":[]}`)
	}))
	defer server.Close()
	if err := testCLI(server).syncDir([]string{testTenant, "docs", t.TempDir(), "-prefix", "managed"}); err == nil || !strings.Contains(err.Error(), "-create-collection") {
		t.Fatalf("expected optional-create error, got %v", err)
	}
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func TestSyncDirWaitRequiresReady(t *testing.T) {
	for _, status := range []string{"ready", "pending", "failed", ""} {
		t.Run("status_"+status, func(t *testing.T) {
			root := t.TempDir()
			writeTestFile(t, root, "file.md", "body")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
					collectionListResponse(w)
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/list"):
					fmt.Fprint(w, `{"documents":[]}`)
				case r.Method == http.MethodPost:
					if r.URL.Query().Get("wait") != "true" {
						t.Error("wait query missing")
					}
					if status == "" {
						fmt.Fprint(w, `{}`)
					} else {
						fmt.Fprintf(w, `{"status":%q}`, status)
					}
				}
			}))
			defer server.Close()
			_, err := captureStdout(t, func() error {
				return testCLI(server).syncDir([]string{testTenant, "docs", root, "-prefix", "managed", "-wait"})
			})
			if status == "ready" && err != nil {
				t.Fatal(err)
			}
			if status != "ready" && err == nil {
				t.Fatalf("status %q unexpectedly succeeded", status)
			}
		})
	}
}

func TestSyncDirIdempotentRerun(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "file.md", "same")
	var mu sync.Mutex
	versionCount := 0
	var hash string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
			collectionListResponse(w)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/list"):
			fmt.Fprint(w, `{"documents":[]}`)
		case r.Method == http.MethodPost:
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			if string(body) != hash {
				hash = string(body)
				versionCount++
			}
			mu.Unlock()
			fmt.Fprint(w, `{"status":"ready"}`)
		}
	}))
	defer server.Close()
	for range 2 {
		if _, err := captureStdout(t, func() error {
			return testCLI(server).syncDir([]string{testTenant, "docs", root, "-prefix", "managed", "-wait"})
		}); err != nil {
			t.Fatal(err)
		}
	}
	if versionCount != 1 {
		t.Fatalf("idempotent runs made %d versions", versionCount)
	}
}

func TestSyncDirPrunesOnlyManagedAfterWrites(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "keep.md", "keep")
	var events []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
			collectionListResponse(w)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/list"):
			fmt.Fprint(w, `{"documents":[{"Path":"managed/stale.md"},{"Path":"managed/keep.md"}]}`)
		case r.Method == http.MethodPost:
			events = append(events, "write")
			fmt.Fprint(w, `{"status":"ready"}`)
		case r.Method == http.MethodDelete:
			events = append(events, "delete:"+r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	if _, err := captureStdout(t, func() error {
		return testCLI(server).syncDir([]string{testTenant, "docs", root, "-prefix", "managed", "-prune", "-wait"})
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0] != "write" || !strings.HasSuffix(events[1], "/managed/stale.md") {
		t.Fatalf("events = %#v", events)
	}
}

func TestSyncDirDisablesPruneAfterWriteFailure(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "file.md", "body")
	deletes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
			collectionListResponse(w)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/list"):
			fmt.Fprint(w, `{"documents":[{"Path":"managed/stale.md"}]}`)
		case r.Method == http.MethodPost:
			http.Error(w, "upload unavailable", http.StatusServiceUnavailable)
		case r.Method == http.MethodDelete:
			deletes++
		}
	}))
	defer server.Close()
	if err := testCLI(server).syncDir([]string{testTenant, "docs", root, "-prefix", "managed", "-prune"}); err == nil || !strings.Contains(err.Error(), "upload unavailable") {
		t.Fatalf("expected upload error, got %v", err)
	}
	if deletes != 0 {
		t.Fatalf("made %d deletes after write failure", deletes)
	}
}

func TestSyncDirDryRunHasZeroMutations(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "file.md", "body")
	mutations := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			mutations++
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/collections"):
			collectionListResponse(w)
		case strings.HasSuffix(r.URL.Path, "/list"):
			fmt.Fprint(w, `{"documents":[{"Path":"managed/stale.md"}]}`)
		}
	}))
	defer server.Close()
	out, err := captureStdout(t, func() error {
		return testCLI(server).syncDir([]string{testTenant, "docs", root, "-prefix", "managed", "-prune", "-dry-run"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if mutations != 0 {
		t.Fatalf("dry run made %d mutations", mutations)
	}
	if !strings.Contains(out, `"dry_run": true`) || !strings.Contains(out, `"upload_planned": 1`) || !strings.Contains(out, `"deleted": 1`) {
		t.Fatalf("bad dry-run summary: %s", out)
	}
}

func TestSyncDirRefusesPruneAtListCeiling(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/collections") {
			collectionListResponse(w)
			return
		}
		docs := make([]map[string]string, syncListLimit)
		for i := range docs {
			docs[i] = map[string]string{"Path": fmt.Sprintf("managed/%04d.md", i)}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"documents": docs})
	}))
	defer server.Close()
	err := testCLI(server).syncDir([]string{testTenant, "docs", t.TempDir(), "-prefix", "managed", "-prune"})
	if err == nil || !strings.Contains(err.Error(), "1000-item ceiling") {
		t.Fatalf("expected ceiling error, got %v", err)
	}
}

func TestSyncDirActionableHTTPAndMalformedResponses(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{
			name: "non-2xx",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "permission denied", http.StatusForbidden)
			},
			want: "http 403: permission denied",
		},
		{
			name: "malformed collection list",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, `{not-json`)
			},
			want: "malformed response",
		},
		{
			name: "malformed document list",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/collections") {
					collectionListResponse(w)
					return
				}
				fmt.Fprint(w, `{"documents":[{}]}`)
			},
			want: "document path is required",
		},
		{
			name: "server leaks outside prefix",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/collections") {
					collectionListResponse(w)
					return
				}
				fmt.Fprint(w, `{"documents":[{"Path":"outside/file.md"}]}`)
			},
			want: "outside prefix",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(tc.handler)
			defer server.Close()
			err := testCLI(server).syncDir([]string{testTenant, "docs", t.TempDir(), "-prefix", "managed"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestEscapeRemotePath(t *testing.T) {
	paths := []string{"managed/a file.md", "managed/a#b?.md", "managed/unicode-文.md"}
	sort.Strings(paths)
	for _, remotePath := range paths {
		escaped := escapeRemotePath(remotePath)
		if strings.ContainsAny(escaped, " #?") {
			t.Fatalf("escapeRemotePath(%q) = %q", remotePath, escaped)
		}
	}
}
