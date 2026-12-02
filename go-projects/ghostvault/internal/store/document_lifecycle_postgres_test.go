package store

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghostvault/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Opt-in and schema-isolated: never use an application DATABASE_URL.
func lifecycleStore(t *testing.T) (*Store, uuid.UUID, uuid.UUID, uuid.UUID) {
	t.Helper()
	dsn := os.Getenv("GHOST_VAULT_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set GHOST_VAULT_TEST_DATABASE_URL to a disposable PostgreSQL database")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "sharing_lifecycle_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		_ = admin.Close(ctx)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, err := admin.Exec(ctx, "DROP SCHEMA "+quoted+" CASCADE")
		if err != nil {
			t.Error(err)
		}
		_ = admin.Close(ctx)
	})
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	// Only the store's required tables; no extensions or objects in public.
	_, err = pool.Exec(ctx, `
CREATE TABLE tenants (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), name text UNIQUE NOT NULL,
 quota_bytes bigint NOT NULL, retention_keep_last_n int NOT NULL, created_at timestamptz DEFAULT now(), deleted_at timestamptz);
CREATE TABLE collections (id uuid PRIMARY KEY, tenant_id uuid NOT NULL REFERENCES tenants(id));
CREATE TABLE users (id uuid PRIMARY KEY, tenant_id uuid NOT NULL REFERENCES tenants(id));
CREATE TABLE quota_usage (tenant_id uuid PRIMARY KEY REFERENCES tenants(id), bytes_used bigint NOT NULL, updated_at timestamptz DEFAULT now());
CREATE TABLE documents (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), tenant_id uuid NOT NULL REFERENCES tenants(id),
 collection_id uuid NOT NULL REFERENCES collections(id), path text NOT NULL, current_version_id uuid,
 created_at timestamptz DEFAULT now(), deleted_at timestamptz, expires_at timestamptz, UNIQUE(collection_id,path));
CREATE TABLE document_versions (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), document_id uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
 tenant_id uuid NOT NULL, content_sha256 text NOT NULL, size_bytes bigint NOT NULL, mime_type text NOT NULL, content_format text NOT NULL,
 blob_path text NOT NULL, metadata jsonb DEFAULT '{}', is_encrypted boolean DEFAULT false, status text DEFAULT 'pending', error text,
 indexed_at timestamptz, created_by uuid NOT NULL REFERENCES users(id), created_at timestamptz DEFAULT now(), deleted_at timestamptz,
 UNIQUE(document_id,content_sha256));
ALTER TABLE documents ADD FOREIGN KEY(current_version_id) REFERENCES document_versions(id) ON DELETE SET NULL DEFERRABLE INITIALLY DEFERRED;
CREATE TABLE index_jobs (version_id uuid, tenant_id uuid);
`)
	if err != nil {
		t.Fatal(err)
	}
	migration, err := db.Migrations.ReadFile("migrations/00019_document_lifecycle.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := strings.Split(string(migration), "-- +goose Down")[0]
	if _, err := pool.Exec(ctx, up); err != nil {
		t.Fatal(err)
	}
	s := &Store{Pool: pool}
	tenant, err := s.CreateTenant(ctx, "test", 1<<30, 10)
	if err != nil {
		t.Fatal(err)
	}
	collection, user := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, "INSERT INTO collections VALUES ($1,$2)", collection, tenant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO users VALUES ($1,$2)", user, tenant.ID); err != nil {
		t.Fatal(err)
	}
	return s, tenant.ID, collection, user
}

func TestDocumentLifecyclePostgres(t *testing.T) {
	s, tenant, collection, user := lifecycleStore(t)
	ctx := context.Background()
	put := func(path, hash string, encrypted bool) *CreateVersionResult {
		t.Helper()
		result, err := s.UpsertDocumentVersion(ctx, CreateVersionInput{
			TenantID: tenant, CollectionID: collection, CreatedBy: user, Path: path,
			ContentSHA256: hash, SizeBytes: 20, MimeType: "application/json", ContentFormat: "json",
			BlobPath: hash, QuotaBytes: 1 << 30, IsEncrypted: encrypted,
		})
		if err != nil {
			t.Fatal(err)
		}
		fresh, err := s.GetDocumentByPath(ctx, tenant, collection, path)
		if err != nil || fresh.RevisionSeq != result.Document.RevisionSeq || fresh.IncarnationID != result.Document.IncarnationID || *fresh.CurrentVersionID != *result.Document.CurrentVersionID {
			t.Fatalf("upsert did not expose final tokens: %+v / %+v: %v", result.Document, fresh, err)
		}
		return result
	}
	a := put("entries/test", "a", false)
	if a.Document.IncarnationID == uuid.Nil || a.Document.RevisionSeq < 2 {
		t.Fatal("missing initial tokens")
	}
	duplicate := put("entries/test", "a", false)
	if duplicate.Document.RevisionSeq != a.Document.RevisionSeq {
		t.Fatal("no-op put changed revision")
	}
	b := put("entries/test", "b", false)
	restored := put("entries/test", "a", false)
	if restored.Version.ID != a.Version.ID || restored.Document.RevisionSeq <= b.Document.RevisionSeq || restored.Document.IncarnationID != a.Document.IncarnationID {
		t.Fatal("A-B-A rollback not distinguished")
	}
	if err := s.SoftDeleteDocument(ctx, tenant, a.Document.ID); err != nil {
		t.Fatal(err)
	}
	recreated := put("entries/test", "a", false)
	if recreated.Document.ID != a.Document.ID || recreated.Version.ID != a.Version.ID || recreated.Document.IncarnationID == a.Document.IncarnationID || recreated.Document.RevisionSeq <= restored.Document.RevisionSeq {
		t.Fatal("identical resurrection reused lifecycle")
	}
	before := recreated.Document.RevisionSeq
	if err := s.UpdateVersionStatus(ctx, a.Version.ID, VersionReady, nil); err != nil {
		t.Fatal(err)
	}
	fresh, _ := s.GetDocumentByPath(ctx, tenant, collection, "entries/test")
	if fresh.RevisionSeq != before {
		t.Fatal("indexing changed source revision")
	}
	if err := s.MergeVersionMetadata(ctx, a.Version.ID, map[string]any{"encryption": "changed"}); err != nil {
		t.Fatal(err)
	}
	fresh, _ = s.GetDocumentByPath(ctx, tenant, collection, "entries/test")
	if fresh.RevisionSeq <= before {
		t.Fatal("current metadata mutation not captured")
	}
	before = fresh.RevisionSeq
	if err := s.MergeVersionMetadata(ctx, b.Version.ID, map[string]any{"old": true}); err != nil {
		t.Fatal(err)
	}
	fresh, _ = s.GetDocumentByPath(ctx, tenant, collection, "entries/test")
	if fresh.RevisionSeq != before {
		t.Fatal("historical metadata changed current source")
	}
	future := time.Now().Add(time.Hour)
	if _, err := s.UpdateDocumentExpiryByPrefix(ctx, tenant, collection, "entries/", future); err != nil {
		t.Fatal(err)
	}
	fresh, _ = s.GetDocumentByPath(ctx, tenant, collection, "entries/test")
	if fresh.RevisionSeq <= before {
		t.Fatal("expiry mutation not captured")
	}
	before = fresh.RevisionSeq
	if _, err := s.Pool.Exec(ctx, "UPDATE documents SET path='entries/renamed' WHERE id=$1", a.Document.ID); err != nil {
		t.Fatal(err)
	}
	fresh, _ = s.GetDocumentByPath(ctx, tenant, collection, "entries/renamed")
	if fresh.RevisionSeq <= before {
		t.Fatal("direct rename not captured")
	}
	if err := s.SoftDeleteVersion(ctx, tenant, a.Version.ID); err != nil {
		t.Fatal(err)
	}
	deleted, _ := s.GetDocumentByPath(ctx, tenant, collection, "entries/renamed")
	if deleted.RevisionSeq <= fresh.RevisionSeq {
		t.Fatal("current version delete not captured")
	}
	if _, err := s.Pool.Exec(ctx, "UPDATE document_versions SET deleted_at=NULL WHERE id=$1", a.Version.ID); err != nil {
		t.Fatal(err)
	}
	fresh, _ = s.GetDocumentByPath(ctx, tenant, collection, "entries/renamed")
	if fresh.RevisionSeq <= deleted.RevisionSeq {
		t.Fatal("version restore not captured")
	}
	keyring := put(".keyring", "wrap-a", true)
	rewrap := put(".keyring", "wrap-b", true)
	if rewrap.Document.IncarnationID != keyring.Document.IncarnationID {
		t.Fatal("ordinary keyring rewrap changed book lifecycle")
	}
	if err := s.SoftDeleteDocument(ctx, tenant, keyring.Document.ID); err != nil {
		t.Fatal(err)
	}
	reset := put(".keyring", "wrap-a", true)
	if reset.Document.IncarnationID == keyring.Document.IncarnationID {
		t.Fatal("keyring resurrection retained old book lifecycle")
	}
	rows, err := s.ListDocuments(ctx, tenant, collection, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.IncarnationID == uuid.Nil || row.RevisionSeq < 1 {
			t.Fatal("list omitted tokens")
		}
	}
	originalTenant, err := s.GetTenant(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SoftDeleteTenant(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreTenant(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	newTenant, err := s.GetTenantByName(ctx, "test")
	if err != nil || newTenant.IncarnationID == originalTenant.IncarnationID {
		t.Fatal("tenant restore retained lifecycle")
	}
}
