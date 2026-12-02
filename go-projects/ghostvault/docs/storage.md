# Storage

GhostVault has two storage backends:

- **Postgres** (with `pgvector`, `pg_trgm`, `pgcrypto`) — all metadata, ACL, chunks, embeddings, jobs, audit, quota.
- **Mount-backed blob store** — original document bytes only. PVC, gcsfuse, or local filesystem.

## Postgres schema

Tenant isolation is enforced **in-app**: every query carries `tenant_id`, and the store layer rejects queries without one. RLS is not used in v1.

The single migration `db/migrations/00001_init.sql` ships the full v2 schema. v2 runs against a fresh database; existing v1 deployments wipe and reseed.

### Tables

| Table | Purpose |
|-------|---------|
| `tenants` | id, name (unique), `quota_bytes`, `retention_keep_last_n`, `created_at`, `deleted_at` |
| `users` | id, `tenant_id`, handle (unique per tenant) |
| `api_keys` | id, `tenant_id`, `user_id`, `prefix` (unique), `key_hash` (sha256 of secret), `last_used_at`, `revoked_at` |
| `grants` | composite PK `(tenant_id, user_id, capability)`, capability ∈ `{read, write, admin}` |
| `collections` | id, `tenant_id`, name (unique per tenant) |
| `documents` | id, `tenant_id`, `collection_id`, path, `current_version_id`, `deleted_at`. Unique `(collection_id, path)`. |
| `document_versions` | id, `document_id`, `tenant_id`, `content_sha256`, `size_bytes`, `mime_type`, `content_format` (`plain|markdown|html|code|data`, immutable at ingest), `blob_path`, `metadata jsonb`, `status enum[pending,ready,failed]`, `error`, `indexed_at`, `created_by`, `created_at`, `deleted_at`. Unique `(document_id, content_sha256)` so re-uploading identical bytes is a no-op. |
| `chunks` | id, `version_id`, `tenant_id`, `collection_id`, `ord`, `text`, `search_tsv tsvector`. GIN on `search_tsv` and trigram GIN on `text`. Unique `(version_id, ord)`. |
| `chunk_embeddings` | `chunk_id` PK, `tenant_id`, `model`, `embedding vector(1536)`. HNSW cosine index. |
| `index_jobs` | id, `version_id`, `tenant_id`, `status enum[pending,running,done,failed]`, `attempts`, `error`, `locked_by`, `locked_at`, `available_at`. Picked via `SELECT … FOR UPDATE SKIP LOCKED`. |
| `audit_events` | bigserial, `tenant_id?`, `user_id?`, `action`, `target`, `payload jsonb`, `created_at`. |
| `quota_usage` | `tenant_id` PK, `bytes_used`, updated transactionally on every version create / hard-delete. |

`documents.current_version_id` is a deferrable FK so the version row can be inserted before being pointed at by the document row, all in one transaction.

### Embedding dimension

The schema declares `vector(1536)` (OpenAI `text-embedding-3-small` default). On startup, `gvsvd` issues:

```sql
ALTER TABLE chunk_embeddings ALTER COLUMN embedding TYPE vector(N)
```

if `cfg.Embedding.Dim` differs. This is fine on an empty table; **changing the dim after data exists requires a clean reseed** (the column type rewrite would discard or break existing vectors).

## Blob store layout

Configured by `GV_BLOB_ROOT` (e.g. `/mnt/vault`). Path format:

```
{GV_BLOB_ROOT}/{tenant_id}/{sha[0:2]}/{sha[2:4]}/{sha}
```

Two-level sharding by sha prefix keeps directory entry counts sane. Original bytes only — no chunked or transformed copies live on disk.

Writes are atomic via temp file + rename (`os.CreateTemp` next to the destination, `os.Rename` after `Close`). Identical content sha256 → idempotent: the existing file is reused and no work is done. Removal is best-effort `os.Remove` (idempotent).

Tenant deletion does not eagerly clear blobs; retention GC unlinks them after the grace window.

## Quotas

`quota_usage` tracks `bytes_used` per tenant. `UpsertDocumentVersion` runs the version insert + quota update + job enqueue inside a single transaction with `SELECT ... FOR UPDATE` on the quota row:

1. Look up or create the tenant's `quota_usage` row.
2. If `bytes_used + size_bytes > tenant.quota_bytes`, return `ErrQuotaExceeded` (HTTP 507) and roll back. The blob may have been written but is harmless — re-uploads are idempotent and orphaned blobs get reclaimed by GC eventually.
3. Otherwise insert the version, increment `bytes_used`, update `documents.current_version_id`, and enqueue an `index_jobs` row.

Hard-deletion (retention GC) decrements `bytes_used` by the version's `size_bytes` in the same transaction as the row delete.

Re-uploads of identical bytes (`unique(document_id, content_sha256)` hit) **do not** consume additional quota; the existing version is reused and only the document's `current_version_id` is advanced.

## Retention and GC

Background ticker in `gvsvd` (`internal/retention`). Every `retention.gc_interval`:

1. **Per-tenant:** find versions whose row number per `document_id` (newest-first) exceeds `retention_keep_last_n`. Soft-delete them (`document_versions.deleted_at = now()`).
2. **Cluster-wide:** find soft-deleted versions older than `retention.gc_grace`. Hard-delete the row (cascades to chunks and embeddings), decrement `quota_usage`, unlink the blob.
3. **Stuck jobs:** any `index_jobs` row in `status='running'` with `locked_at < now() - stuck_job_timeout` is moved back to `pending` and immediately available.

Defaults (`configs/gvsvd.yaml`):

- `retention.keep_last_n_default: 10` (per path)
- `retention.gc_interval: 15m`
- `retention.gc_grace: 24h`
- `retention.stuck_job_timeout: 2h`

Per-tenant overrides live in `tenants.retention_keep_last_n` and are set at create time or via `PATCH /v1/admin/tenants/{id}`.

## Audit log

`audit_events` records `action` strings (`tenant.create`, `document.write`, `document.delete`, …) with `target` (document path / tenant id) and a free-form `payload jsonb`. Inserts are best-effort — the calling handler does not fail if the audit insert errors. Consumed today by humans via psql; future versions may surface this through an admin endpoint.
