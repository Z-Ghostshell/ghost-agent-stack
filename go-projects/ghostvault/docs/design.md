# Design

GhostVault v2 is a stateless-ish HTTP service that owns:

- a **multi-tenant Postgres database** (metadata, ACL, versions, chunks, embeddings, jobs, audit),
- a **mount-backed blob store** for original document bytes (PVC or GCS-fuse — opaque to callers),
- a **hybrid search engine** (pgvector + tsvector + pg_trgm),
- a **per-tenant write API** with versioning and asynchronous indexing.

It is consumed by **Ghost** via `syscall.vault.*` tools and by **Cursor / Claude** via an MCP bridge.

## Architecture

```mermaid
flowchart TB
  subgraph callers [Callers]
    GhostAgent[Ghost agent goroutine]
    CursorClaude[Cursor / Claude via MCP]
    Admin[gvctl admin CLI]
  end

  subgraph gvsvd [gvsvd binary]
    REST[REST /v1 API]
    Auth[Tenant + user auth + ACL]
    Ingest[Ingest service]
    Search[Search service]
    Worker[Indexing worker goroutine pool]
    Quota[Quota enforcement]
    GC[Retention GC ticker]
  end

  subgraph mcp [gvmcp binary]
    MCP[MCP bridge]
  end

  subgraph storage [Storage]
    PG[(Postgres + pgvector + pg_trgm)]
    Mount[/mnt/vault — PVC or gcsfuse/]
  end

  subgraph providers [Providers]
    Embed[Embedding model — OpenAI compatible]
    Extract[Pluggable text extractor]
  end

  GhostAgent -->|HTTPS Bearer per-user key| REST
  CursorClaude --> MCP --> REST
  Admin --> REST
  REST --> Auth --> Ingest
  REST --> Search
  Ingest --> Quota --> Mount
  Ingest --> PG
  Worker --> PG
  Worker --> Embed
  Worker --> Extract
  Worker --> Mount
  Search --> PG
  GC --> PG
  GC --> Mount
```

## Identity, ACL, scoping

| Concept | Description |
|---------|-------------|
| **Tenant** | Opaque `tenant_id` UUID minted by Vault. No knowledge of Ghost's `world_id` / `team_id` / `owner_id`. Tenant metadata: name, `quota_bytes`, `retention_keep_last_n`, timestamps. |
| **User** | Named principal within a tenant (humans, services, Ghost agents). `(user_id, handle)`. |
| **API key** | Random per-user token `gvk_<prefix12>_<secret48hex>`. Stored as sha256 of the secret + plaintext prefix index. Multiple keys per user; rotate by minting a new one and revoking the old. |
| **Grant** | `(tenant_id, user_id, capability)`, capability ∈ `{read, write, admin}`. v1: tenant-wide grants only — collections are not ACL boundaries. |
| **Collection** | Hierarchical grouping under a tenant with a **frozen indexing snapshot** at create (embedding model, chunk size/overlap, markdown-aware). ACL is tenant-wide; collections namespace docs and let agents bind to subsets. Settings cannot be changed after create. |
| **Document path** | `(tenant_id, collection_id, path)` where `path` is POSIX-style slash-delimited (e.g. `notes/2026/q1.md`). |
| **Version** | Each write produces a new version row keyed by content sha256. Same path can have many versions. Reads default to latest. Re-uploading identical bytes is a no-op (unique on `(document_id, content_sha256)`). |

### Search hits must name their collection

A path alone is **not** a document address. The durable key is
`(collection, path)` (or `collection_id` + path). Hybrid search fans out across
many collections in one request; every hit in the response therefore includes:

- `collection` — human-readable name (what agents pass to `read` / `canvas.push`)
- `collection_id` — UUID

Without these fields, agents (especially smaller models) invent a default such
as `notes`, and click-through surfaces (memory-recall canvas cards) open the
wrong place or 404. Ghost and ghost-agent-app treat a card without a correct
collection as a dead card. Keep this invariant when changing the search API.

The cluster **root key** (env `GV_ADMIN_KEY`) is a single string with `IsRoot: true` that bypasses tenant ACLs. It is intended for operators (creating tenants, patching quota) — not for application traffic. See [auth.md](auth.md).

## Process model

`gvsvd` is one Go binary, three concurrent subsystems:

1. **HTTP server** (`internal/api`) — Chi router, problem+json errors, slog request log. All `/v1/*` routes pass through bearer auth and capability checks.
2. **Indexing workers** (`internal/index`) — N goroutines (configurable `worker.concurrency`) consuming `index_jobs` via `SELECT … FOR UPDATE SKIP LOCKED`. Each job: read blob → extract → chunk → embed → insert chunks/embeddings → mark version `ready`.
3. **Retention GC** (`internal/retention`) — single ticker. Per-tenant `keep_last_n` enforcement, hard-delete tombstoned versions older than `gc_grace`, requeue stuck-running jobs older than `stuck_job_timeout`.
4. **Forget worker** *(planned)* — calendar TTL on documents per collection `forget_policy`. Used by Ghost `user_dialog` collection. See [retention-forget-policy.md](retention-forget-policy.md).

`gvmcp` is a separate small binary that exposes the same operations as MCP tools.

## Out of scope for v1

- Editing collection indexing settings after create (immutable snapshot).
- Per-collection ACL.
- docx / xlsx parsing (pluggable later; PDF and EPUB ship in v2).
- Encryption at rest (dropped from current design).
- Sessions / action tokens / OAuth on REST.
- Per-user blast-radius isolation via JWT exchange.
- Cost-based quota (token spend cap).
- Multi-region or sharded Postgres.
- Replacing Ghost's `knowledge` table.
