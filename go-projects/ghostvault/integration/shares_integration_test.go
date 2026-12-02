//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/api"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/blob"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/embed"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/extract"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/index"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/search"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"

	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestHTMLPackageSharePendingVersion(t *testing.T) {
	ctx := context.Background()

	pgC, err := tcpostgres.Run(ctx,
		"pgvector/pgvector:pg16",
		tcpostgres.WithDatabase("ghostvault"),
		tcpostgres.WithUsername("ghostvault"),
		tcpostgres.WithPassword("ghostvault"),
		tcpostgres.BasicWaitStrategies(),
		tcpostgres.WithSQLDriver("pgx"),
	)
	if err != nil {
		t.Fatalf("postgres container: %v", err)
	}
	t.Cleanup(func() { _ = pgC.Terminate(ctx) })

	dsn, err := pgC.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("dsn: %v", err)
	}
	if err := migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	st, err := store.New(ctx, dsn)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(st.Close)

	const dim = 16
	if _, err := st.Pool.Exec(ctx, "ALTER TABLE chunk_embeddings ALTER COLUMN embedding TYPE vector(16)"); err != nil {
		t.Fatalf("alter dim: %v", err)
	}

	root := t.TempDir()
	bs, err := blob.New(filepath.Join(root, "blobs"))
	if err != nil {
		t.Fatalf("blob: %v", err)
	}

	cfg := config.Defaults()
	cfg.AdminKey = adminKey
	cfg.Embedding.Dim = dim
	em := &fakeEmbedder{dim: dim}
	emRT := embed.NewRuntime(em)
	if _, err := st.BootstrapClusterConfig(ctx, cfg); err != nil {
		t.Fatalf("bootstrap cluster config: %v", err)
	}

	ix := index.New(st, bs, extract.NewRegistry(extract.DefaultConfig()), emRT, cfg.Chunker, cfg.Embedding, cfg.Worker)
	sr := search.New(st, emRT, cfg.Search, cfg.Embedding)
	srv := api.New(cfg, st, bs, ix, sr, emRT)

	wctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	ix.RunWorkers(wctx, "share-test")

	server := httptest.NewServer(srv.Routes())
	t.Cleanup(server.Close)

	c := &client{base: server.URL, token: adminKey, t: t}

	resp := c.json("POST", "/v1/admin/tenants", map[string]any{"name": "share-test", "quota_bytes": 1 << 30})
	tenantID := resp["tenant"].(map[string]any)["ID"].(string)
	userKey := resp["admin_api_key"].(string)
	c.token = userKey

	coll := c.json("POST", "/v1/tenants/"+tenantID+"/collections", map[string]any{"name": "site"})
	collectionID := coll["ID"].(string)

	upload := func(path string, body []byte) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(
			"POST",
			server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/"+path+"?mime=text/html",
			bytes.NewReader(body),
		)
		req.Header.Set("Authorization", "Bearer "+userKey)
		req.Header.Set("Content-Type", "text/html")
		httpResp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer httpResp.Body.Close()
		b, _ := io.ReadAll(httpResp.Body)
		if httpResp.StatusCode/100 != 2 {
			t.Fatalf("upload %s: http %d: %s", path, httpResp.StatusCode, b)
		}
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return out
	}

	indexBody := []byte("<!DOCTYPE html><html><head><title>Test</title></head><body>Hello</body></html>")
	indexResp := upload("site/index.html", indexBody)
	if indexResp["status"] != "pending" {
		t.Fatalf("expected pending status without wait, got %v", indexResp["status"])
	}
	upload("site/doc-site.css", []byte("body { color: black; }"))

	shareBody, _ := json.Marshal(map[string]any{
		"display_name":  "Test site",
		"share_type":    "html_package",
		"collection_id": collectionID,
		"folder_prefix": "site/",
		"entry_path":    "index.html",
		"paths":         []string{"index.html", "doc-site.css"},
		"ttl_days":      7,
	})
	req, _ := http.NewRequest("POST", server.URL+"/v1/tenants/"+tenantID+"/shares", bytes.NewReader(shareBody))
	req.Header.Set("Authorization", "Bearer "+userKey)
	req.Header.Set("Content-Type", "application/json")
	httpResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer httpResp.Body.Close()
	b, _ := io.ReadAll(httpResp.Body)
	t.Logf("share response: http %d: %s", httpResp.StatusCode, b)
	if httpResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for pending version share, got %d: %s", httpResp.StatusCode, b)
	}
	var shareResp map[string]any
	if err := json.Unmarshal(b, &shareResp); err != nil {
		t.Fatalf("decode share response: %v", err)
	}
	if shareResp["access_code"] == nil || shareResp["access_code"] == "" {
		t.Fatalf("expected access_code in share response: %v", shareResp)
	}
	if !strings.Contains(string(b), "share_token") {
		t.Fatalf("expected share payload: %s", b)
	}

	// Give worker time to finish indexing (not required for share creation).
	time.Sleep(3 * time.Second)
}

func TestCustomShareToken(t *testing.T) {
	ctx := context.Background()

	pgC, err := tcpostgres.Run(ctx,
		"pgvector/pgvector:pg16",
		tcpostgres.WithDatabase("ghostvault"),
		tcpostgres.WithUsername("ghostvault"),
		tcpostgres.WithPassword("ghostvault"),
		tcpostgres.BasicWaitStrategies(),
		tcpostgres.WithSQLDriver("pgx"),
	)
	if err != nil {
		t.Fatalf("postgres container: %v", err)
	}
	t.Cleanup(func() { _ = pgC.Terminate(ctx) })

	dsn, err := pgC.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("dsn: %v", err)
	}
	if err := migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	st, err := store.New(ctx, dsn)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(st.Close)

	const dim = 16
	if _, err := st.Pool.Exec(ctx, "ALTER TABLE chunk_embeddings ALTER COLUMN embedding TYPE vector(16)"); err != nil {
		t.Fatalf("alter dim: %v", err)
	}

	root := t.TempDir()
	bs, err := blob.New(filepath.Join(root, "blobs"))
	if err != nil {
		t.Fatalf("blob: %v", err)
	}

	cfg := config.Defaults()
	cfg.AdminKey = adminKey
	cfg.Embedding.Dim = dim
	em := &fakeEmbedder{dim: dim}
	emRT := embed.NewRuntime(em)
	if _, err := st.BootstrapClusterConfig(ctx, cfg); err != nil {
		t.Fatalf("bootstrap cluster config: %v", err)
	}

	ix := index.New(st, bs, extract.NewRegistry(extract.DefaultConfig()), emRT, cfg.Chunker, cfg.Embedding, cfg.Worker)
	sr := search.New(st, emRT, cfg.Search, cfg.Embedding)
	srv := api.New(cfg, st, bs, ix, sr, emRT)

	wctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	ix.RunWorkers(wctx, "custom-token-test")

	server := httptest.NewServer(srv.Routes())
	t.Cleanup(server.Close)

	c := &client{base: server.URL, token: adminKey, t: t}

	resp := c.json("POST", "/v1/admin/tenants", map[string]any{"name": "custom-token-test", "quota_bytes": 1 << 30})
	tenantID := resp["tenant"].(map[string]any)["ID"].(string)
	userKey := resp["admin_api_key"].(string)
	c.token = userKey

	coll := c.json("POST", "/v1/tenants/"+tenantID+"/collections", map[string]any{"name": "notes"})
	collectionID := coll["ID"].(string)

	uploadBody := []byte("# Hello\n\nCustom token share.")
	req, _ := http.NewRequest(
		"POST",
		server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/notes/readme.md?mime=text/markdown",
		bytes.NewReader(uploadBody),
	)
	req.Header.Set("Authorization", "Bearer "+userKey)
	req.Header.Set("Content-Type", "text/markdown")
	httpResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(httpResp.Body)
		t.Fatalf("upload readme.md: http %d: %s", httpResp.StatusCode, b)
	}

	availURL := server.URL + "/v1/tenants/" + tenantID + "/shares/token-availability?token=demo-note"
	req, _ = http.NewRequest("GET", availURL, nil)
	req.Header.Set("Authorization", "Bearer "+userKey)
	httpResp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer httpResp.Body.Close()
	b, _ := io.ReadAll(httpResp.Body)
	if httpResp.StatusCode != http.StatusOK {
		t.Fatalf("availability check: http %d: %s", httpResp.StatusCode, b)
	}
	var avail map[string]any
	if err := json.Unmarshal(b, &avail); err != nil {
		t.Fatalf("decode availability: %v", err)
	}
	if avail["available"] != true {
		t.Fatalf("expected demo-note available, got %v", avail)
	}

	createShare := func(token string) (int, map[string]any) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"display_name":  "Demo note",
			"share_type":    "single_file",
			"collection_id": collectionID,
			"paths":         []string{"notes/readme.md"},
			"share_token":   token,
		})
		req, _ := http.NewRequest("POST", server.URL+"/v1/tenants/"+tenantID+"/shares", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+userKey)
		req.Header.Set("Content-Type", "application/json")
		httpResp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer httpResp.Body.Close()
		b, _ := io.ReadAll(httpResp.Body)
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return httpResp.StatusCode, out
	}

	status, created := createShare("demo-note")
	if status != http.StatusCreated {
		t.Fatalf("expected 201 for custom token, got %d: %v", status, created)
	}
	share := created["share"].(map[string]any)
	if share["share_token"] != "demo-note" {
		t.Fatalf("expected share_token demo-note, got %v", share["share_token"])
	}
	firstShareID := share["id"]

	status, updated := createShare("demo-note")
	if status != http.StatusOK {
		t.Fatalf("expected 200 for same-user slug republish, got %d: %v", status, updated)
	}
	if updated["updated"] != true {
		t.Fatalf("expected updated=true on republish, got %v", updated["updated"])
	}
	updatedShare := updated["share"].(map[string]any)
	if updatedShare["id"] != firstShareID {
		t.Fatalf("expected same share id on republish, got %v vs %v", updatedShare["id"], firstShareID)
	}

	status, _ = createShare("meta")
	if status != http.StatusBadRequest {
		t.Fatalf("expected 400 for reserved token, got %d", status)
	}

	req, _ = http.NewRequest("GET", availURL, nil)
	req.Header.Set("Authorization", "Bearer "+userKey)
	httpResp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer httpResp.Body.Close()
	b, _ = io.ReadAll(httpResp.Body)
	if err := json.Unmarshal(b, &avail); err != nil {
		t.Fatalf("decode availability after create: %v", err)
	}
	if avail["available"] != true || avail["reason"] != "owned" {
		t.Fatalf("expected demo-note owned by same user, got %v", avail)
	}

	customCodeBody, _ := json.Marshal(map[string]any{
		"display_name":  "Custom code note",
		"share_type":    "single_file",
		"collection_id": collectionID,
		"paths":         []string{"notes/readme.md"},
		"share_token":   "custom-code-note",
		"access_code":   "TEST23",
	})
	req, _ = http.NewRequest("POST", server.URL+"/v1/tenants/"+tenantID+"/shares", bytes.NewReader(customCodeBody))
	req.Header.Set("Authorization", "Bearer "+userKey)
	req.Header.Set("Content-Type", "application/json")
	httpResp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer httpResp.Body.Close()
	b, _ = io.ReadAll(httpResp.Body)
	if httpResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for custom access code, got %d: %s", httpResp.StatusCode, b)
	}
	var customResp map[string]any
	if err := json.Unmarshal(b, &customResp); err != nil {
		t.Fatalf("decode custom code response: %v", err)
	}
	if customResp["access_code"] != "TEST23" {
		t.Fatalf("expected access_code TEST23, got %v", customResp["access_code"])
	}

	unlockBody, _ := json.Marshal(map[string]any{"code": "test23"})
	req, _ = http.NewRequest(
		"POST",
		server.URL+"/v1/public/shares/custom-code-note/unlock",
		bytes.NewReader(unlockBody),
	)
	req.Header.Set("Content-Type", "application/json")
	httpResp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusOK {
		b, _ = io.ReadAll(httpResp.Body)
		t.Fatalf("expected unlock 200, got %d: %s", httpResp.StatusCode, b)
	}

	invalidCodeBody, _ := json.Marshal(map[string]any{
		"display_name":  "Bad code",
		"share_type":    "single_file",
		"collection_id": collectionID,
		"paths":         []string{"notes/readme.md"},
		"share_token":   "bad-code-note",
		"access_code":   "ABC",
	})
	req, _ = http.NewRequest("POST", server.URL+"/v1/tenants/"+tenantID+"/shares", bytes.NewReader(invalidCodeBody))
	req.Header.Set("Authorization", "Bearer "+userKey)
	req.Header.Set("Content-Type", "application/json")
	httpResp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusBadRequest {
		b, _ = io.ReadAll(httpResp.Body)
		t.Fatalf("expected 400 for invalid access code, got %d: %s", httpResp.StatusCode, b)
	}
}
