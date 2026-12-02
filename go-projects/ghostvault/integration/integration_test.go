//go:build integration

package integration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/db"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/api"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/blob"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/embed"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/extract"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/index"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/retention"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/search"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/internal/store"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

const adminKey = "test-admin-key-do-not-use"

func TestPhase1And2(t *testing.T) {
	ctx := context.Background()

	pgC, err := tcpostgres.Run(ctx,
		"pgvector/pgvector:pg16",
		tcpostgres.WithDatabase("ghostvault"),
		tcpostgres.WithUsername("ghostvault"),
		tcpostgres.WithPassword("ghostvault"),
		tcpostgres.BasicWaitStrategies(),
		tcpostgres.WithSQLDriver("pgx"),
	)
	_ = wait.ForLog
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
	ix.RunWorkers(wctx, "test")

	server := httptest.NewServer(srv.Routes())
	t.Cleanup(server.Close)

	c := &client{base: server.URL, token: adminKey, t: t}

	t.Run("health", func(t *testing.T) {
		if got := c.get("/healthz", nil); got != "ok" {
			t.Fatalf("healthz=%q", got)
		}
	})

	var tenantID, userID, collectionID string
	var userKey string

	t.Run("create_tenant", func(t *testing.T) {
		resp := c.json("POST", "/v1/admin/tenants", map[string]any{"name": "test", "quota_bytes": 1 << 30})
		t.Logf("create tenant: %v", resp)
		tenantID = resp["tenant"].(map[string]any)["ID"].(string)
		userID = resp["admin_user"].(map[string]any)["ID"].(string)
		userKey = resp["admin_api_key"].(string)
		if !strings.HasPrefix(userKey, "gvk_") {
			t.Fatalf("bad key: %s", userKey)
		}
	})

	c.token = userKey

	t.Run("create_collection", func(t *testing.T) {
		resp := c.json("POST", "/v1/tenants/"+tenantID+"/collections", map[string]any{"name": "docs"})
		collectionID = resp["ID"].(string)
	})

	t.Run("write_then_read", func(t *testing.T) {
		body := []byte("# Hello world\n\nThis is a test document about memory consolidation in agents.")
		req, _ := http.NewRequest("POST", server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/notes/test.md?wait=true&mime=text/markdown", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+userKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode/100 != 2 {
			t.Fatalf("write: http %d: %s", resp.StatusCode, b)
		}
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		t.Logf("write resp: %v", out)
		if out["status"] != "ready" {
			t.Fatalf("expected status=ready, got %v", out["status"])
		}

		got := c.get("/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/notes/test.md?content=text", nil)
		if !strings.Contains(got, "Hello world") {
			t.Fatalf("read: %s", got)
		}
	})

	t.Run("hybrid_search", func(t *testing.T) {
		resp := c.json("POST", "/v1/tenants/"+tenantID+"/search", map[string]any{
			"query":       "memory consolidation",
			"mode":        "hybrid",
			"k":           5,
			"collections": []string{"docs"},
		})
		hits, _ := resp["hits"].([]any)
		if len(hits) == 0 {
			t.Fatalf("expected hits, got %v", resp)
		}
		first, _ := hits[0].(map[string]any)
		if first["collection"] != "docs" {
			t.Fatalf("expected hit.collection=docs, got %v", first["collection"])
		}
		if first["collection_id"] == nil || first["collection_id"] == "" {
			t.Fatalf("expected hit.collection_id, got %v", first)
		}
		if first["path"] == nil || first["path"] == "" {
			t.Fatalf("expected hit.path, got %v", first)
		}
	})

	t.Run("encrypted_note", func(t *testing.T) {
		plain := []byte("# Secret\n\nclassified phrase xyzzy-plugh")
		path := "/v1/tenants/" + tenantID + "/collections/" + collectionID + "/paths/notes/secret.md?wait=true&mime=text/markdown&encrypt=true"
		req, _ := http.NewRequest("POST", server.URL+path, bytes.NewReader(plain))
		req.Header.Set("Authorization", "Bearer "+userKey)
		req.Header.Set("X-Vault-Encryption-Password", "test-password-123")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("encrypt write: http %d: %s", resp.StatusCode, b)
		}
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		ver, _ := out["version"].(map[string]any)
		if ver["IsEncrypted"] != true {
			t.Fatalf("expected IsEncrypted=true, got %v", ver)
		}
		if out["status"] != "ready" {
			t.Fatalf("expected status=ready, got %v", out["status"])
		}

		meta := c.get("/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/notes/secret.md?content=metadata", nil)
		if !strings.Contains(meta, `"IsEncrypted":true`) {
			t.Fatalf("metadata missing IsEncrypted: %s", meta)
		}

		reqUnlock, _ := http.NewRequest("GET", server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/notes/secret.md?content=text", nil)
		reqUnlock.Header.Set("Authorization", "Bearer "+userKey)
		respUnlock, err := http.DefaultClient.Do(reqUnlock)
		if err != nil {
			t.Fatal(err)
		}
		respUnlock.Body.Close()
		if respUnlock.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 without password, got %d", respUnlock.StatusCode)
		}

		reqBad, _ := http.NewRequest("GET", server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/notes/secret.md?content=text", nil)
		reqBad.Header.Set("Authorization", "Bearer "+userKey)
		reqBad.Header.Set("X-Vault-Encryption-Password", "wrong-password")
		respBad, err := http.DefaultClient.Do(reqBad)
		if err != nil {
			t.Fatal(err)
		}
		respBad.Body.Close()
		if respBad.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 wrong password, got %d", respBad.StatusCode)
		}

		reqGood, _ := http.NewRequest("GET", server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/notes/secret.md?content=text", nil)
		reqGood.Header.Set("Authorization", "Bearer "+userKey)
		reqGood.Header.Set("X-Vault-Encryption-Password", "test-password-123")
		respGood, err := http.DefaultClient.Do(reqGood)
		if err != nil {
			t.Fatal(err)
		}
		defer respGood.Body.Close()
		gb, _ := io.ReadAll(respGood.Body)
		if respGood.StatusCode != http.StatusOK {
			t.Fatalf("decrypt: http %d: %s", respGood.StatusCode, gb)
		}
		if !strings.Contains(string(gb), "xyzzy-plugh") {
			t.Fatalf("decrypted text missing secret: %s", gb)
		}

		for _, mode := range []string{"hybrid", "grep", "exact", "lexical"} {
			sresp := c.json("POST", "/v1/tenants/"+tenantID+"/search", map[string]any{
				"query":       "xyzzy-plugh",
				"mode":        mode,
				"k":           5,
				"collections": []string{"docs"},
				"path_prefix": "notes/secret",
			})
			hits, _ := sresp["hits"].([]any)
			if len(hits) != 0 {
				t.Fatalf("mode %s: expected 0 hits for encrypted note, got %v", mode, sresp)
			}
		}

		list := c.json("GET", "/v1/tenants/"+tenantID+"/collections/"+collectionID+"/list?prefix=notes/", nil)
		docs, _ := list["documents"].([]any)
		found := false
		for _, d := range docs {
			row, _ := d.(map[string]any)
			if row["Path"] == "notes/secret.md" && row["IsEncrypted"] == true {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("list missing encrypted flag: %v", list)
		}
	})

	t.Run("import_encrypted_note", func(t *testing.T) {
		srcPath := "/v1/tenants/" + tenantID + "/collections/" + collectionID + "/paths/notes/secret.md"
		metaBody := c.get(srcPath+"?content=metadata", nil)
		var metaOut map[string]any
		if err := json.Unmarshal([]byte(metaBody), &metaOut); err != nil {
			t.Fatalf("metadata json: %v", err)
		}
		ver, _ := metaOut["version"].(map[string]any)
		if ver == nil {
			t.Fatalf("missing version in metadata: %s", metaBody)
		}
		mime, _ := ver["MimeType"].(string)
		cf, _ := ver["ContentFormat"].(string)
		md, _ := ver["Metadata"].(map[string]any)
		if mime == "" || cf == "" || md == nil {
			t.Fatalf("bad version fields: %v", ver)
		}
		mdJSON, err := json.Marshal(md)
		if err != nil {
			t.Fatal(err)
		}

		reqRaw, _ := http.NewRequest("GET", server.URL+srcPath+"?content=raw", nil)
		reqRaw.Header.Set("Authorization", "Bearer "+userKey)
		respRaw, err := http.DefaultClient.Do(reqRaw)
		if err != nil {
			t.Fatal(err)
		}
		defer respRaw.Body.Close()
		cipher, _ := io.ReadAll(respRaw.Body)
		if respRaw.StatusCode != http.StatusOK {
			t.Fatalf("raw read: http %d", respRaw.StatusCode)
		}

		importPath := "/v1/tenants/" + tenantID + "/collections/" + collectionID + "/paths/notes/imported-secret.md?wait=true&import_encrypted=true&mime=" + url.QueryEscape(mime) + "&content_format=" + url.QueryEscape(cf) + "&metadata=" + url.QueryEscape(string(mdJSON))
		reqImport, _ := http.NewRequest("POST", server.URL+importPath, bytes.NewReader(cipher))
		reqImport.Header.Set("Authorization", "Bearer "+userKey)
		reqImport.Header.Set("Content-Type", "application/octet-stream")
		respImport, err := http.DefaultClient.Do(reqImport)
		if err != nil {
			t.Fatal(err)
		}
		defer respImport.Body.Close()
		ib, _ := io.ReadAll(respImport.Body)
		if respImport.StatusCode != http.StatusOK {
			t.Fatalf("import_encrypted write: http %d: %s", respImport.StatusCode, ib)
		}

		reqDecrypt, _ := http.NewRequest("GET", server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/notes/imported-secret.md?content=text", nil)
		reqDecrypt.Header.Set("Authorization", "Bearer "+userKey)
		reqDecrypt.Header.Set("X-Vault-Encryption-Password", "test-password-123")
		respDecrypt, err := http.DefaultClient.Do(reqDecrypt)
		if err != nil {
			t.Fatal(err)
		}
		defer respDecrypt.Body.Close()
		db, _ := io.ReadAll(respDecrypt.Body)
		if respDecrypt.StatusCode != http.StatusOK {
			t.Fatalf("decrypt imported: http %d: %s", respDecrypt.StatusCode, db)
		}
		if !strings.Contains(string(db), "xyzzy-plugh") {
			t.Fatalf("imported decrypt missing secret: %s", db)
		}

		sresp := c.json("POST", "/v1/tenants/"+tenantID+"/search", map[string]any{
			"query":       "xyzzy-plugh",
			"mode":        "hybrid",
			"k":           5,
			"collections": []string{"docs"},
			"path_prefix": "notes/imported",
		})
		hits, _ := sresp["hits"].([]any)
		if len(hits) != 0 {
			t.Fatalf("expected 0 hits for imported encrypted note, got %v", sresp)
		}
	})

	t.Run("stats_quota", func(t *testing.T) {
		resp := c.json("GET", "/v1/tenants/"+tenantID+"/stats", nil)
		t.Logf("stats: %v", resp)
		usage := resp["usage"].(map[string]any)
		if v, _ := usage["BytesUsed"].(float64); v <= 0 {
			t.Fatalf("expected bytes_used>0, got %v", usage)
		}
	})

	t.Run("write_pdf", func(t *testing.T) {
		if _, err := exec.LookPath("pdftotext"); err != nil {
			t.Skip("pdftotext not installed")
		}
		// Build PDF bytes in-test — do not load committed *.pdf fixtures (Git LFS).
		body := buildTestPDF(t, "Hello PDF")
		req, _ := http.NewRequest("POST", server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/docs/hello.pdf?wait=true&mime=application/pdf", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+userKey)
		req.Header.Set("Content-Type", "application/pdf")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode/100 != 2 {
			t.Fatalf("write pdf: http %d: %s", resp.StatusCode, b)
		}
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		if out["status"] != "ready" {
			t.Fatalf("expected status=ready, got %v", out)
		}
		got := c.get("/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/docs/hello.pdf?content=text", nil)
		if !strings.Contains(strings.ToLower(got), "hello") {
			t.Fatalf("read pdf text: %s", got)
		}
		resp2 := c.json("POST", "/v1/tenants/"+tenantID+"/search", map[string]any{
			"query":       "Hello PDF",
			"mode":        "grep",
			"k":           5,
			"collections": []string{"docs"},
		})
		hits, _ := resp2["hits"].([]any)
		if len(hits) == 0 {
			t.Fatalf("expected pdf hits, got %v", resp2)
		}
	})

	t.Run("write_css", func(t *testing.T) {
		body := []byte("body { color: red; }\n")
		req, _ := http.NewRequest("POST", server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/styles/doc-site.css?wait=true&content_format=css&mime=text/css", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+userKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode/100 != 2 {
			t.Fatalf("write css: http %d: %s", resp.StatusCode, b)
		}
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		if out["status"] != "ready" {
			t.Fatalf("expected status=ready, got %v", out)
		}
		ver, _ := out["version"].(map[string]any)
		if ver["ContentFormat"] != "css" {
			t.Fatalf("expected ContentFormat=css, got %v", ver["ContentFormat"])
		}
		got := c.get("/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/styles/doc-site.css?content=raw", nil)
		if !strings.Contains(got, "color: red") {
			t.Fatalf("read css: %s", got)
		}
	})

	t.Run("organize_move_paths", func(t *testing.T) {
		body := []byte("# Organize me\n\nPath move test.")
		req, _ := http.NewRequest("POST", server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/old/nested.md?wait=true&mime=text/markdown", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+userKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			t.Fatalf("write nested: http %d", resp.StatusCode)
		}

		// A pure move must not touch the index. Snapshot the version's indexing
		// state so we can prove it afterwards — asserting only on the
		// reindex_pending response field would pass even if a job were queued.
		var versionID string
		if err := st.Pool.QueryRow(ctx,
			`SELECT current_version_id FROM documents WHERE collection_id = $1 AND path = $2`,
			collectionID, "old/nested.md").Scan(&versionID); err != nil {
			t.Fatal(err)
		}
		var beforeStatus string
		var beforeIndexedAt *time.Time
		var beforeJobs int
		if err := st.Pool.QueryRow(ctx,
			`SELECT status, indexed_at FROM document_versions WHERE id = $1`,
			versionID).Scan(&beforeStatus, &beforeIndexedAt); err != nil {
			t.Fatal(err)
		}
		if err := st.Pool.QueryRow(ctx,
			`SELECT count(*) FROM index_jobs WHERE version_id = $1`, versionID).Scan(&beforeJobs); err != nil {
			t.Fatal(err)
		}

		moves := []map[string]string{{"from": "old/nested.md", "to": "new/flat.md"}}
		dry := c.json("POST", "/v1/tenants/"+tenantID+"/collections/"+collectionID+"/organize?dry_run=true", map[string]any{
			"moves": moves,
		})
		if dry["reindex_pending"].(float64) != 0 {
			t.Fatalf("dry run expected reindex_pending=0 for a pure move, got %v", dry)
		}

		org := c.json("POST", "/v1/tenants/"+tenantID+"/collections/"+collectionID+"/organize", map[string]any{
			"moves": moves,
		})
		if org["applied"].(float64) != 1 {
			t.Fatalf("expected applied=1, got %v", org)
		}
		if org["reindex_pending"].(float64) != 0 {
			t.Fatalf("expected reindex_pending=0 for a pure move, got %v", org)
		}
		appliedMoves, _ := org["moves"].([]any)
		if len(appliedMoves) != 1 {
			t.Fatalf("expected one applied move, got %v", org["moves"])
		}
		appliedMove, _ := appliedMoves[0].(map[string]any)
		if appliedMove["From"] != "old/nested.md" || appliedMove["To"] != "new/flat.md" || appliedMove["DocumentID"] == nil || appliedMove["VersionID"] == nil {
			t.Fatalf("legacy organize move shape changed: %v", appliedMove)
		}

		var afterStatus string
		var afterIndexedAt *time.Time
		var afterJobs int
		if err := st.Pool.QueryRow(ctx,
			`SELECT status, indexed_at FROM document_versions WHERE id = $1`,
			versionID).Scan(&afterStatus, &afterIndexedAt); err != nil {
			t.Fatal(err)
		}
		if err := st.Pool.QueryRow(ctx,
			`SELECT count(*) FROM index_jobs WHERE version_id = $1`, versionID).Scan(&afterJobs); err != nil {
			t.Fatal(err)
		}
		if afterStatus != beforeStatus {
			t.Fatalf("pure move changed status: %q → %q", beforeStatus, afterStatus)
		}
		if afterJobs != beforeJobs {
			t.Fatalf("pure move queued an index job: %d → %d", beforeJobs, afterJobs)
		}
		if (beforeIndexedAt == nil) != (afterIndexedAt == nil) ||
			(beforeIndexedAt != nil && !beforeIndexedAt.Equal(*afterIndexedAt)) {
			t.Fatalf("pure move reindexed: indexed_at %v → %v", beforeIndexedAt, afterIndexedAt)
		}

		list := c.json("GET", "/v1/tenants/"+tenantID+"/collections/"+collectionID+"/list", nil)
		docs, _ := list["documents"].([]any)
		found := false
		for _, d := range docs {
			doc, _ := d.(map[string]any)
			if doc["Path"] == "new/flat.md" {
				found = true
			}
			if doc["Path"] == "old/nested.md" {
				t.Fatalf("old path still present: %v", list)
			}
		}
		if !found {
			t.Fatalf("new path missing in list: %v", list)
		}

		// Search resolves documents.path by JOIN at query time, so the untouched
		// chunks still answer at the new path.
		sr := c.json("POST", "/v1/tenants/"+tenantID+"/search", map[string]any{
			"query":       "Path move test",
			"mode":        "grep",
			"k":           5,
			"collections": []string{"docs"},
		})
		hits, _ := sr["hits"].([]any)
		hitFound := false
		for _, h := range hits {
			hit, _ := h.(map[string]any)
			if hit["path"] == "new/flat.md" {
				hitFound = true
			}
			if hit["path"] == "old/nested.md" {
				t.Fatalf("search returned the stale path: %v", sr)
			}
		}
		if !hitFound {
			t.Fatalf("search missed the moved document at its new path: %v", sr)
		}
	})

	t.Run("rename_prefix_moves_complete_subtree", func(t *testing.T) {
		const sourcePrefix = `rename%_source`
		const destinationPrefix = `archive/rename%_source`
		if _, err := st.Pool.Exec(ctx, `
			INSERT INTO documents (tenant_id, collection_id, path)
			SELECT $1, $2, $3 || '/deep/' || lpad(i::text, 4, '0') || '.md'
			FROM generate_series(0, 1000) AS paths(i)
		`, tenantID, collectionID, sourcePrefix); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Pool.Exec(ctx, `
			INSERT INTO documents (tenant_id, collection_id, path)
			VALUES ($1, $2, $3), ($1, $2, $4)
		`, tenantID, collectionID, sourcePrefix+"/.keep", sourcePrefix+"2/control.md"); err != nil {
			t.Fatal(err)
		}

		var keepID string
		if err := st.Pool.QueryRow(ctx, `
			SELECT id FROM documents WHERE collection_id = $1 AND path = $2
		`, collectionID, sourcePrefix+"/.keep").Scan(&keepID); err != nil {
			t.Fatal(err)
		}

		result := c.json("POST", "/v1/tenants/"+tenantID+"/collections/"+collectionID+"/rename-prefix", map[string]any{
			"from_prefix": sourcePrefix,
			"to_prefix":   destinationPrefix,
		})
		if result["applied"].(float64) != 1002 {
			t.Fatalf("expected applied=1002, got %v", result["applied"])
		}
		moves, _ := result["moves"].([]any)
		if len(moves) != 1002 {
			t.Fatalf("expected 1002 returned moves, got %d", len(moves))
		}
		first, _ := moves[0].(map[string]any)
		if first["from"] != sourcePrefix+"/.keep" || first["to"] != destinationPrefix+"/.keep" {
			t.Fatalf("unexpected first move: %v", first)
		}
		if first["From"] != nil || first["DocumentID"] != nil {
			t.Fatalf("rename-prefix exposed internal move fields: %v", first)
		}

		var sourceCount, destinationCount, boundaryCount int
		if err := st.Pool.QueryRow(ctx, `
			SELECT
				count(*) FILTER (WHERE path = $2 OR left(path, length($2) + 1) = $2 || '/'),
				count(*) FILTER (WHERE path = $3 OR left(path, length($3) + 1) = $3 || '/'),
				count(*) FILTER (WHERE path = $4)
			FROM documents
			WHERE collection_id = $1 AND deleted_at IS NULL
		`, collectionID, sourcePrefix, destinationPrefix, sourcePrefix+"2/control.md").Scan(
			&sourceCount, &destinationCount, &boundaryCount,
		); err != nil {
			t.Fatal(err)
		}
		if sourceCount != 0 || destinationCount != 1002 || boundaryCount != 1 {
			t.Fatalf("unexpected path counts: source=%d destination=%d boundary=%d", sourceCount, destinationCount, boundaryCount)
		}

		var movedKeepID string
		if err := st.Pool.QueryRow(ctx, `
			SELECT id FROM documents WHERE collection_id = $1 AND path = $2
		`, collectionID, destinationPrefix+"/.keep").Scan(&movedKeepID); err != nil {
			t.Fatal(err)
		}
		if movedKeepID != keepID {
			t.Fatalf("rename replaced document row: %s -> %s", keepID, movedKeepID)
		}
	})

	t.Run("rename_prefix_conflict_is_atomic", func(t *testing.T) {
		if _, err := st.Pool.Exec(ctx, `
			INSERT INTO documents (tenant_id, collection_id, path)
			VALUES ($1, $2, 'rename-conflict/a.md'), ($1, $2, 'rename-target/existing.md')
		`, tenantID, collectionID); err != nil {
			t.Fatal(err)
		}

		body, _ := json.Marshal(map[string]any{
			"from_prefix": "rename-conflict",
			"to_prefix":   "rename-target",
		})
		req, _ := http.NewRequest("POST", server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/rename-prefix", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+userKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		responseBody, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("expected conflict, got http %d: %s", resp.StatusCode, responseBody)
		}
		var problem map[string]any
		if err := json.Unmarshal(responseBody, &problem); err != nil {
			t.Fatal(err)
		}
		conflicts, _ := problem["conflicts"].([]any)
		if len(conflicts) != 1 || conflicts[0].(map[string]any)["reason"] != "target_exists" {
			t.Fatalf("unexpected conflict response: %v", problem)
		}

		var sourceCount, destinationCount int
		if err := st.Pool.QueryRow(ctx, `
			SELECT
				count(*) FILTER (WHERE path = 'rename-conflict/a.md'),
				count(*) FILTER (WHERE path = 'rename-target/existing.md')
			FROM documents
			WHERE collection_id = $1 AND deleted_at IS NULL
		`, collectionID).Scan(&sourceCount, &destinationCount); err != nil {
			t.Fatal(err)
		}
		if sourceCount != 1 || destinationCount != 1 {
			t.Fatalf("conflicted rename changed rows: source=%d destination=%d", sourceCount, destinationCount)
		}
	})

	t.Run("rename_prefix_serializes_concurrent_old_prefix_upsert", func(t *testing.T) {
		tenantUUID := uuid.MustParse(tenantID)
		collectionUUID := uuid.MustParse(collectionID)
		userUUID := uuid.MustParse(userID)
		if _, err := st.Pool.Exec(ctx, `
			INSERT INTO documents (tenant_id, collection_id, path)
			VALUES ($1, $2, 'lock-race/a.md')
		`, tenantUUID, collectionUUID); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Pool.Exec(ctx, `
			CREATE TABLE test_rename_gate (id boolean PRIMARY KEY);
			INSERT INTO test_rename_gate VALUES (true);
			CREATE SEQUENCE test_rename_gate_seen START 1;
			CREATE FUNCTION test_block_rename_source_update()
			RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				PERFORM nextval('test_rename_gate_seen');
				PERFORM 1 FROM test_rename_gate WHERE id = true FOR UPDATE;
				RETURN NEW;
			END;
			$$;
			CREATE TRIGGER test_block_rename_source_update
			BEFORE UPDATE OF path ON documents
			FOR EACH ROW
			WHEN (OLD.path = 'lock-race/a.md')
			EXECUTE FUNCTION test_block_rename_source_update();
		`); err != nil {
			t.Fatal(err)
		}

		gateTx, err := st.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer gateTx.Rollback(ctx)
		if _, err := gateTx.Exec(ctx, `SELECT 1 FROM test_rename_gate WHERE id = true FOR UPDATE`); err != nil {
			t.Fatal(err)
		}

		type renameOutcome struct {
			result *store.OrganizeResult
			err    error
		}
		renameDone := make(chan renameOutcome, 1)
		go func() {
			result, err := st.RenameDocumentPathPrefix(
				ctx,
				tenantUUID,
				collectionUUID,
				"lock-race",
				"archive/lock-race",
			)
			renameDone <- renameOutcome{result: result, err: err}
		}()

		waitForCondition(t, 5*time.Second, func() (bool, error) {
			var isCalled bool
			err := st.Pool.QueryRow(ctx, `SELECT is_called FROM test_rename_gate_seen`).Scan(&isCalled)
			return isCalled, err
		})

		upsertDone := make(chan error, 1)
		go func() {
			_, err := st.UpsertDocumentVersion(ctx, store.CreateVersionInput{
				TenantID:      tenantUUID,
				CollectionID:  collectionUUID,
				Path:          "lock-race/late.md",
				ContentSHA256: "rename-lock-race-late-v1",
				SizeBytes:     1,
				MimeType:      "text/plain",
				ContentFormat: "plain",
				BlobPath:      "test/rename-lock-race-late-v1",
				CreatedBy:     userUUID,
				QuotaBytes:    1 << 30,
				IsEncrypted:   true,
			})
			upsertDone <- err
		}()

		waitForCondition(t, 5*time.Second, func() (bool, error) {
			var waiting int
			err := st.Pool.QueryRow(ctx, `
				SELECT count(*) FROM pg_locks
				WHERE locktype = 'advisory' AND NOT granted
			`).Scan(&waiting)
			return waiting == 1, err
		})
		select {
		case err := <-upsertDone:
			t.Fatalf("upsert completed before rename released the collection lock: %v", err)
		default:
		}

		if err := gateTx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		var renamed renameOutcome
		select {
		case renamed = <-renameDone:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for prefix rename")
		}
		if renamed.err != nil {
			t.Fatal(renamed.err)
		}
		if renamed.result.Applied != 1 || len(renamed.result.Moves) != 1 {
			t.Fatalf("unexpected rename result: %+v", renamed.result)
		}
		if move := renamed.result.Moves[0]; move.From != "lock-race/a.md" || move.To != "archive/lock-race/a.md" {
			t.Fatalf("unexpected rename move: %+v", move)
		}
		select {
		case err := <-upsertDone:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for concurrent upsert")
		}

		paths, err := st.ListActiveDocumentPaths(ctx, tenantUUID, collectionUUID)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"archive/lock-race/a.md", "lock-race/late.md"} {
			if _, ok := paths[path]; !ok {
				t.Errorf("missing expected path %q", path)
			}
		}
		if _, ok := paths["lock-race/a.md"]; ok {
			t.Error("source path still exists after rename")
		}
	})

	t.Run("organize_extension_format_change", func(t *testing.T) {
		body := []byte("# Format change\n\nExtension rename test.")
		req, _ := http.NewRequest("POST", server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/fmt/note.txt?wait=true&mime=text/plain", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+userKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			t.Fatalf("write fmt/note.txt: http %d", resp.StatusCode)
		}

		var versionID string
		if err := st.Pool.QueryRow(ctx,
			`SELECT current_version_id FROM documents WHERE collection_id = $1 AND path = $2`,
			collectionID, "fmt/note.txt").Scan(&versionID); err != nil {
			t.Fatal(err)
		}

		moves := []map[string]string{{"from": "fmt/note.txt", "to": "fmt/note.md"}}
		dry := c.json("POST", "/v1/tenants/"+tenantID+"/collections/"+collectionID+"/organize?dry_run=true", map[string]any{
			"moves": moves,
		})
		if dry["reindex_pending"].(float64) != 1 {
			t.Fatalf("dry run expected reindex_pending=1 for a format change, got %v", dry)
		}

		org := c.json("POST", "/v1/tenants/"+tenantID+"/collections/"+collectionID+"/organize", map[string]any{
			"moves": moves,
		})
		if org["applied"].(float64) != 1 || org["reindex_pending"].(float64) != 1 {
			t.Fatalf("expected applied=1 reindex_pending=1, got %v", org)
		}

		var status, contentFormat, mimeType string
		deadline := time.Now().Add(30 * time.Second)
		for {
			if err := st.Pool.QueryRow(ctx,
				`SELECT status, content_format, mime_type FROM document_versions WHERE id = $1`,
				versionID).Scan(&status, &contentFormat, &mimeType); err != nil {
				t.Fatal(err)
			}
			if status == "ready" || time.Now().After(deadline) {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if status != "ready" {
			t.Fatalf("version did not reindex to ready, status=%q", status)
		}
		if contentFormat != "markdown" || mimeType != "text/markdown" {
			t.Fatalf("expected (markdown, text/markdown), got (%q, %q)", contentFormat, mimeType)
		}
	})

	t.Run("organize_move_over_soft_deleted_target", func(t *testing.T) {
		write := func(path string, content []byte) {
			t.Helper()
			req, _ := http.NewRequest("POST",
				server.URL+"/v1/tenants/"+tenantID+"/collections/"+collectionID+"/paths/"+path+"?wait=true&mime=text/markdown",
				bytes.NewReader(content))
			req.Header.Set("Authorization", "Bearer "+userKey)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode/100 != 2 {
				t.Fatalf("write %s: http %d", path, resp.StatusCode)
			}
		}
		write("tombstone/target.md", []byte("# tomb\n"))
		tombID, err := pgUUID(t, dsn,
			"SELECT id FROM documents WHERE collection_id = $1 AND path = $2",
			collectionID, "tombstone/target.md")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Pool.Exec(ctx,
			`UPDATE documents SET deleted_at = now() WHERE id = $1`, tombID); err != nil {
			t.Fatal(err)
		}
		write("tombstone/source.md", []byte("# source\n"))

		org := c.json("POST", "/v1/tenants/"+tenantID+"/collections/"+collectionID+"/organize", map[string]any{
			"moves": []map[string]string{
				{"from": "tombstone/source.md", "to": "tombstone/target.md"},
			},
		})
		if org["applied"].(float64) != 1 {
			t.Fatalf("expected applied=1 over soft-deleted target, got %v", org)
		}

		var sourceCount, targetCount int
		if err := st.Pool.QueryRow(ctx, `
			SELECT
				count(*) FILTER (WHERE path = 'tombstone/source.md' AND deleted_at IS NULL),
				count(*) FILTER (WHERE path = 'tombstone/target.md' AND deleted_at IS NULL)
			FROM documents
			WHERE collection_id = $1
		`, collectionID).Scan(&sourceCount, &targetCount); err != nil {
			t.Fatal(err)
		}
		if sourceCount != 0 || targetCount != 1 {
			t.Fatalf("unexpected paths after organize over tombstone: source=%d target=%d", sourceCount, targetCount)
		}
	})

	t.Run("require_uuid_test_marker", func(t *testing.T) {
		_ = userID
	})

	t.Run("collection_forget_policy_ttl", func(t *testing.T) {
		// Create a TTL-bound collection.
		resp := c.json("POST", "/v1/tenants/"+tenantID+"/collections", map[string]any{
			"name":          "ephemera",
			"forget_policy": map[string]any{"kind": "ttl", "ttl_seconds": 86400},
		})
		ephID := resp["ID"].(string)

		// Write a document. expires_at should be set by the collection policy.
		body := []byte("# Hello\n\nThis is ephemeral.")
		req, _ := http.NewRequest("POST",
			server.URL+"/v1/tenants/"+tenantID+"/collections/"+ephID+"/paths/dialog/turn-0001.md?wait=true&mime=text/markdown",
			bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+userKey)
		httpResp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		bb, _ := io.ReadAll(httpResp.Body)
		httpResp.Body.Close()
		if httpResp.StatusCode/100 != 2 {
			t.Fatalf("write ephemeral: http %d: %s", httpResp.StatusCode, bb)
		}
		var wresp map[string]any
		_ = json.Unmarshal(bb, &wresp)
		doc, _ := wresp["document"].(map[string]any)
		if doc == nil || doc["ExpiresAt"] == nil {
			t.Fatalf("expected document.ExpiresAt to be set, got %v", wresp)
		}

		// Force-expire the document via SQL and run one forget tick.
		ephUUID, _ := pgUUID(t, dsn, "SELECT id FROM documents WHERE collection_id = $1 AND path = $2",
			ephID, "dialog/turn-0001.md")
		if _, err := st.Pool.Exec(ctx, `UPDATE documents SET expires_at = now() - interval '1 second' WHERE id = $1`, ephUUID); err != nil {
			t.Fatalf("force expire: %v", err)
		}

		forget := retention.NewForget(st, bs, config.RetentionConfig{ForgetTickInterval: time.Hour})
		// Direct, single-shot tick (Run loops forever).
		forget.ForceTick(ctx)

		// Read must 404; collection list must be empty.
		req, _ = http.NewRequest("GET",
			server.URL+"/v1/tenants/"+tenantID+"/collections/"+ephID+"/paths/dialog/turn-0001.md", nil)
		req.Header.Set("Authorization", "Bearer "+userKey)
		httpResp, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		httpResp.Body.Close()
		if httpResp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 after forget, got %d", httpResp.StatusCode)
		}

		list := c.json("GET", "/v1/tenants/"+tenantID+"/collections/"+ephID+"/list", nil)
		if docs, _ := list["documents"].([]any); len(docs) != 0 {
			t.Fatalf("expected empty list after forget, got %v", list)
		}
	})
}

// pgUUID returns the single uuid column from a one-row query. Test helper for
// the forget integration scenario.
func waitForCondition(t *testing.T, timeout time.Duration, predicate func() (bool, error)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		ok, err := predicate()
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for database synchronization point")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func pgUUID(t *testing.T, dsn, query string, args ...any) (string, error) {
	t.Helper()
	conn, err := sql.Open("pgx", dsn)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	var id string
	if err := conn.QueryRowContext(context.Background(), query, args...).Scan(&id); err != nil {
		return "", err
	}
	return id, nil
}

type client struct {
	base  string
	token string
	t     *testing.T
}

func (c *client) get(path string, _ any) string {
	req, _ := http.NewRequest("GET", c.base+path, nil)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return strings.TrimSpace(string(b))
}

func (c *client) json(method, path string, body any) map[string]any {
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rdr)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		c.t.Fatalf("%s %s: http %d: %s", method, path, resp.StatusCode, b)
	}
	if len(b) == 0 {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		c.t.Fatalf("decode %s: %v: %s", path, err, b)
	}
	return out
}

type fakeEmbedder struct{ dim int }

func (f *fakeEmbedder) Dim() int { return f.dim }
func (f *fakeEmbedder) Embed(_ context.Context, _ string, inputs []string) ([][]float32, error) {
	out := make([][]float32, len(inputs))
	for i, s := range inputs {
		v := make([]float32, f.dim)
		for j := 0; j < f.dim; j++ {
			v[j] = float32((len(s)+i+j)%17) / 17.0
		}
		out[i] = v
	}
	return out, nil
}

func migrate(ctx context.Context, dsn string) error {
	dbConn, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer dbConn.Close()
	goose.SetBaseFS(db.Migrations)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.UpContext(ctx, dbConn, "migrations")
}

// buildTestPDF returns a minimal single-page PDF with a Helvetica text layer.
// Generate in-test — never commit *.pdf fixtures (repo tracks them via Git LFS).
func buildTestPDF(t *testing.T, text string) []byte {
	t.Helper()
	if text == "" {
		t.Fatal("text must be non-empty")
	}
	escaped := strings.NewReplacer("\\", "\\\\", "(", "\\(", ")", "\\)").Replace(text)
	stream := fmt.Sprintf("BT /F1 24 Tf 50 80 Td (%s) Tj ET\n", escaped)

	var b strings.Builder
	writeObj := func(n int, body string) int {
		offset := b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, body)
		return offset
	}

	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, 6)
	offsets[1] = writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	offsets[2] = writeObj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	offsets[3] = writeObj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 144] /Contents 4 0 R /Resources<< /Font<< /F1 5 0 R >> >> >>")
	offsets[4] = writeObj(4, fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream))
	offsets[5] = writeObj(5, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")

	xrefStart := b.Len()
	fmt.Fprintf(&b, "xref\n0 6\n0000000000 65535 f \n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&b, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&b, "trailer<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefStart)
	return []byte(b.String())
}

var (
	_ = os.Getenv
	_ = time.Second
)
