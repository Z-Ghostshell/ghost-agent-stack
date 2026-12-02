# REST API

All routes are mounted under `/v1`. Errors use [`application/problem+json`](https://www.rfc-editor.org/rfc/rfc7807).

Auth: `Authorization: Bearer gvk_<prefix>_<secret>` (per-user) or the cluster `GV_ADMIN_KEY` (root). See [auth.md](auth.md).

## Health

```
GET /healthz   liveness — always 200 if process is up
GET /readyz    readiness — pings Postgres
```

## Admin (root key only)

```
POST   /v1/admin/tenants
GET    /v1/admin/tenants
PATCH  /v1/admin/tenants/{tenant_id}
DELETE /v1/admin/tenants/{tenant_id}

GET    /v1/admin/config
PATCH  /v1/admin/config
```

`PATCH /v1/admin/config` body (all optional):

```json
{
  "embedding_base_url": "https://llm-router.example.com/v1",
  "embedding_api_key": "…",
  "embedding_model": "text-embedding-3-small",
  "embedding_dim": 1536
}
```

`GET /v1/admin/config` omits the API key; returns `embedding.api_key_set` and `embedding.configured`.

`POST /v1/admin/tenants` body:

```json
{
  "name": "local-dev",
  "quota_bytes": 5368709120,
  "retention_keep_last_n": 10,
  "admin_user_handle": "admin"
}
```

Response also creates the first user with `read+write+admin` grants and mints **one API key returned in plaintext exactly once**:

```json
{
  "tenant": { "ID": "...", "Name": "local-dev", ... },
  "admin_user": { "ID": "...", "Handle": "admin", ... },
  "admin_api_key": "gvk_4f9a2c81b3d5_b7c1...",
  "admin_api_key_id": "..."
}
```

`PATCH /v1/admin/tenants/{id}` accepts any subset of `{quota_bytes, retention_keep_last_n}`.

## Tenant management (admin grant within tenant, or root key)

### Users + grants + keys

```
POST   /v1/tenants/{t}/users                {"handle": "..."}
GET    /v1/tenants/{t}/users
DELETE /v1/tenants/{t}/users/{user_id}

PUT    /v1/tenants/{t}/users/{user_id}/grants
       {"capabilities": ["read", "write"]}     // valid: read | write | admin

POST   /v1/tenants/{t}/users/{user_id}/keys   // returns plaintext once
GET    /v1/tenants/{t}/users/{user_id}/keys   // metadata only (prefix, last_used_at)
DELETE /v1/tenants/{t}/users/{user_id}/keys/{key_id}
```

### Collections

```
POST   /v1/tenants/{t}/collections
GET    /v1/tenants/{t}/collections
DELETE /v1/tenants/{t}/collections/{collection_id}
GET    /v1/tenants/{t}/collections/{collection_id}/stats
GET    /v1/tenants/{t}/collections/{collection_id}/list?prefix=notes/
```

`POST /v1/tenants/{t}/collections` body (indexing settings are **immutable** after create; omitted fields copy cluster defaults at create time):

```json
{
  "name": "docs",
  "embedding_model": "text-embedding-3-small",
  "chunk_size": 1200,
  "chunk_overlap": 200,
  "markdown_aware": true
}
```

`embedding_dim` and `max_chunk_bytes` are set server-side from cluster config (not in create body). Hybrid/dense search uses the collection's `embedding_model` when exactly one collection is named in the search request.

## Documents (write grant)

The path is captured by chi's `/*` wildcard, so `notes/2026/q1.md` is a valid path. POSIX-style, no leading slash, no `..`.

```
POST   /v1/tenants/{t}/collections/{c}/paths/{*path}
       Body: raw bytes
       Query:
         ?mime=text/markdown        // overrides Content-Type
         ?content_format=markdown   // optional; plain|markdown|html|code|data (immutable on version)
         ?wait=true                 // block until indexed
         ?encrypt=true              // encrypt body with per-note password (see encryption.md)
         ?metadata=<json>           // attached to the version row
```

When `?encrypt=true`, require header `X-Vault-Encryption-Password` (min 6 chars). Encrypted versions skip indexing and return `status=ready` immediately.

Response (synchronous indexing complete):

```json
{
  "document": { "ID": "...", "Path": "notes/test.md", ... },
  "version":  { "ID": "...", "ContentSHA256": "...", "ContentFormat": "markdown", "MimeType": "text/markdown", "Status": "ready", ... },
  "created":  true,
  "status":   "ready"
}
```

If `?wait=true` is omitted (or the wait times out), `status` will be `pending` and the response code is `202 Accepted`. Poll `GET /v1/tenants/{t}/versions/{id}` to follow status.

```
GET    /v1/tenants/{t}/collections/{c}/paths/{*path}
       Query:
         ?content=metadata          // (default) returns {document, version}
         ?content=text              // extracted plaintext (encrypted: requires password header)
         ?content=raw               // original bytes (encrypted: ciphertext as octet-stream)

Encrypted reads with `?content=text` require `X-Vault-Encryption-Password`. Errors: `401 unlock_required`, `401 wrong_password`.

DELETE /v1/tenants/{t}/collections/{c}/paths/{*path}
       // soft-delete; GC hard-deletes after retention.gc_grace

GET    /v1/tenants/{t}/collections/{c}/paths/_versions/{*path}
       // version history for one path

GET    /v1/tenants/{t}/collections/{c}/list?prefix=notes/

POST   /v1/tenants/{t}/collections/{c}/organize
       Body: {"moves": [{"from": "a/x.md", "to": "xyz/a/x.md"}]}
       Query: ?dry_run=true — validate only; no DB writes
       // bulk path rename/move. A pure move does NOT reindex — path is not an
       // index input — so reindex_pending is 0. A job is enqueued only when the
       // new extension implies a different content_format/mime_type.

POST   /v1/tenants/{t}/collections/{c}/rename-prefix
       Body: {"from_prefix": "notes", "to_prefix": "archive/notes"}
       // atomically renames every active document below the exact folder prefix,
       // including .keep markers, and returns the complete applied moves list.
       // Existing destination folders and destinations inside the source reject
       // the request with 409 rather than merging folder trees.

GET    /v1/tenants/{t}/versions/{version_id}
DELETE /v1/tenants/{t}/versions/{version_id}
```

## Search (read grant)

```
POST   /v1/tenants/{t}/search
{
  "query":       "memory consolidation",
  "mode":        "hybrid",                // hybrid | dense | lexical | grep | exact
  "k":           20,
  "collections": ["docs", "kb"],          // names; resolved per request
  "path_prefix": "notes/",
  "return":      "metadata"               // metadata (snippet only) | full (snippet + chunk text)
}
```

Response:

```json
{
  "hits": [
    {
      "chunk_id":      "...",
      "version_id":    "...",
      "document_id":   "...",
      "collection_id": "...",
      "collection":    "docs",
      "path":          "notes/test.md",
      "ord":           3,
      "score":         0.71,
      "snippet":       "…memory consolidation in agents…",
      "mime_type":     "text/markdown"
    }
  ]
}
```

**Design note — collection on every hit:** Paths are not unique across
collections. Multi-collection search (Ghostline recall, memory-recall assist)
must return both `collection` (name) and `collection_id` so callers can open or
`canvas.push` the right document without guessing. Never omit these fields;
agents and UIs must not default to `notes` when the hit lived elsewhere.

See [indexing.md](indexing.md#search-modes) for mode semantics.

## Agent edit proposals (staged drafts)

Staged edits for Ghost Agent App: agents call `propose`; the user commits in
the app. Drafts are **not** indexed until commit.

```
POST   /v1/tenants/{t}/dialogs/{dialog_id}/proposals
       {"collection_id": "...", "agent_id": "...", "ops": [
         {"op": "create|update|delete|rename", "path": "...", "to_path": "...", "content": "...", "mime": "...", "content_format": "..."}
       ]}
       // rename: path → to_path (reindexes only on a content_format change).
       // Optional content writes new body at to_path after move.

GET    /v1/tenants/{t}/dialogs/{dialog_id}/proposals?status=open

GET    /v1/tenants/{t}/proposals/{proposal_id}
GET    /v1/tenants/{t}/proposals/{proposal_id}/paths/{*path}?content=metadata|text|raw

POST   /v1/tenants/{t}/proposals/{proposal_id}/paths/{*path}/commit?wait=true
POST   /v1/tenants/{t}/proposals/{proposal_id}/commit_all
POST   /v1/tenants/{t}/proposals/{proposal_id}/paths/{*path}/discard
POST   /v1/tenants/{t}/proposals/{proposal_id}/discard

GET    /v1/tenants/{t}/dialogs/{dialog_id}/collections/{c}/paths/{*path}?content=text|raw
       // active staged draft for path (agent read_draft)
```

Limits: max **50** active draft ops per dialog; proposals expire after **7 days**.
Manual document `POST` on a path marks matching drafts **stale** (commit blocked).

## Stats / jobs

```
GET    /v1/tenants/{t}/stats
       // {tenant: {...}, usage: {BytesUsed, DocumentCount, VersionCount, ChunkCount, EmbeddingCount, PendingJobs, FailedJobs}}

GET    /v1/tenants/{t}/collections/{c}/stats
GET    /v1/tenants/{t}/collections/{c}/failed
       // current versions with status=failed: {failed:[{document_id,version_id,path,status,error,created_at}]}

GET    /v1/tenants/{t}/jobs?status=pending|running|done|failed
       // index_jobs rows (latest 100)

POST   /v1/tenants/{t}/reindex
       // admin only — enqueue index_jobs for current document versions
       // body (all optional):
       //   {"scope": "failed"|"all", "collection_id": "<uuid>"}
       // scope defaults to "failed". Skips versions that already have pending/running jobs.
       // response: {"enqueued": N, "scope": "...", "collection_id": "..."}
```

## Errors

All errors are `application/problem+json` with `{type, title, status, detail}`:

| HTTP | `title`             | When |
|-----:|---------------------|------|
| 400  | `bad_request`       | Body parse / missing required field |
| 400  | `bad_path`          | Path violates POSIX rules |
| 401  | `unauthorized`      | Missing or invalid bearer |
| 403  | `forbidden`         | Capability missing, or tenant mismatch |
| 404  | `not_found`         | Unknown ID, soft-deleted, or wrong tenant |
| 409  | `already_exists`    | Unique constraint conflict |
| 413  | `too_large`         | Body exceeds the 64 MiB ingest limit |
| 415  | `unsupported_mime`  | Mime type has no extractor |
| 503  | `extract_unavailable` | PDF requested but `pdftotext` / `pdfinfo` not installed |
| 507  | `quota_exceeded`    | Tenant quota would be exceeded by this write |
