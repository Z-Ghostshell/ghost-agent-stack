# Retention and forget policy

**Status:** Spec (not yet implemented)
**Consumers:** Ghost **dialog** bodies in the `user_dialog` collection ([Ghost dialog ADR](../../ghost/docs/dialog.md)).

Today GhostVault has **version-count retention** (`retention_keep_last_n` per document path) and a **GC grace** window before hard-deleting old versions. It does **not** support calendar TTL on documents or per-collection forget policies. Dialog requires both.

## Goals

1. Let operators define a **forget policy** on a collection (e.g. `user_dialog` → 30 days).
2. Automatically **hard-delete** expired documents (and cascade chunks/embeddings via existing FKs).
3. Keep Ghost engine and agents **out of delete loops** — Vault owns expiry.

## Non-goals (v1)

- Per-tenant default TTL (collection-level only).
- Legal hold / pause expiry on individual documents (future).
- Replacing version-count retention for normal user collections (`notes`, etc.).

## Model

### Collection `forget_policy`

Stored on `collections` (JSONB), immutable after create (same rule as indexing snapshot) **or** patchable via admin API only — **decision: patchable via `PATCH /v1/admin/tenants/{t}/collections/{name}`** for operators; agent-facing create stays frozen for indexing fields only.

```json
{
  "kind": "ttl",
  "ttl_seconds": 2592000
}
```

| Field | Type | Description |
|-------|------|-------------|
| `kind` | string | `ttl` (v1 only). Future: `none`, `ttl_after_last_read`. |
| `ttl_seconds` | int | Seconds from document `expires_at` anchor (see below). Required when `kind=ttl`. |

`kind` omitted or `null` → no calendar forget (existing behavior).

**`user_dialog` default at provision:** ghost-agent init creates collection with `forget_policy: { "kind": "ttl", "ttl_seconds": 2592000 }` (30 days).

### Document `expires_at`

New nullable column on `documents`:

| Column | Type | Purpose |
|--------|------|---------|
| `expires_at` | TIMESTAMPTZ NULL | When this document becomes eligible for hard delete |

**Set on write:**

1. If the writer supplies `expires_at` in the upsert body → use it (must be ≤ now + collection max TTL if capped).
2. Else if collection has `forget_policy.kind = ttl` → `expires_at = now() + ttl_seconds`.
3. Else → `NULL` (never calendar-expires).

Each dialog turn upsert under `user_dialog/{dialog_id}/turn-NN.md` inherits the collection policy unless Ghost passes an explicit `expires_at` aligned with dialog metadata.

### Forget worker

New goroutine in `gvsvd` (alongside existing retention GC ticker in [design.md](design.md)):

```
every ForgetTickInterval (default 1h):
  SELECT documents WHERE expires_at IS NOT NULL AND expires_at < now()
  FOR EACH doc:
    hard_delete document (+ versions, chunks, embeddings, blobs)  // reuse retention hard-delete path
    audit log forget.document
```

**Ordering:** Run forget **after** soft-delete checks; hard delete uses same blob unlink and `quota_usage` decrement as [storage.md](storage.md) retention GC.

**Metrics:** `vault_forget_documents_total`, `vault_forget_errors_total`.

## API changes

### Create collection

`POST /v1/tenants/{tenant_id}/collections`

```json
{
  "name": "user_dialog",
  "forget_policy": { "kind": "ttl", "ttl_seconds": 2592000 },
  "indexing": { ... }
}
```

### Upsert document

`POST /v1/tenants/{tenant_id}/collections/{collection}/paths/{path}`

Optional body field:

```json
{
  "content": "...",
  "expires_at": "2026-07-04T12:00:00Z"
}
```

If omitted, server applies collection `forget_policy`.

### Bulk expiry by path prefix

Used by Ghost dialog sliding TTL so older turns under a dialog stay in sync
with last-activity expiry:

```
POST /v1/tenants/{tid}/collections/{cid}/expiry
Authorization: Bearer <user key with write>
Content-Type: application/json

{
  "prefix": "__user_dialog/{dialog_id}/",
  "expires_at": "2026-08-01T12:00:00Z"
}
```

**Response 200:** `{ "updated": <rows> }`

Updates `documents.expires_at` for all non-deleted rows whose `path` starts
with the literal `prefix` (LIKE metacharacters in the prefix are escaped).
Requires write capability. Soft-deleted documents are skipped.

### List / read / search

No change to response shape. **Expired documents:** excluded from list, read, and search (`expires_at IS NULL OR expires_at > now()`). After hard delete, path 404 as today.

### Admin patch (optional v1)

`PATCH` collection `forget_policy` for migrations without recreating collection.

## Auth

Forget worker runs **inside Vault** — no API key. Application traffic does not call delete for TTL.

Ghost **backend Vault writer** writes with computed `expires_at` and may call
the prefix-expiry endpoint to slide older dialog turns; it never deletes on a
schedule (the forget worker owns hard deletes).

## Migration

1. `ALTER TABLE collections ADD COLUMN forget_policy JSONB`.
2. `ALTER TABLE documents ADD COLUMN expires_at TIMESTAMPTZ`.
3. Index: `CREATE INDEX idx_documents_expires_at ON documents (expires_at) WHERE expires_at IS NOT NULL`.
4. Backfill: existing collections → `forget_policy` NULL; existing documents → `expires_at` NULL.

## Interaction with version retention

For `user_dialog`, recommend **`retention_keep_last_n = 1`** per path (one version per turn file). Calendar TTL removes whole documents; version GC is a safety net for rewrite churn.

## Testing

- Document created with TTL collection → `expires_at` set.
- Worker deletes doc after `expires_at`; search returns empty; quota decremented.
- Collection without policy → `expires_at` null; worker skips.
- Explicit writer `expires_at` honored when within policy max.

## References

- Existing retention GC: `internal/retention/retention.go`, [storage.md](storage.md)
- Ghost dialog storage: [dialog-schema.md](../../ghost/docs/dialog-schema.md)
