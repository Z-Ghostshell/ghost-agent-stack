# GhostVault v2

Multi-tenant document indexing and retrieval service. Backs Ghost Server's documentation, memories, and knowledge needs alongside Cursor and Claude (via MCP).

> **v2 is a clean redesign.** There is no migration path from v1.

## What it does

- **Multi-tenant** — opaque `tenant_id` UUIDs. Per-tenant users with `read`/`write`/`admin` grants and per-user API keys.
- **Path-addressed documents with version history** — `(tenant, collection, path)` resolves to a chain of versions, each keyed by sha256 and stored on a configurable mount.
- **Hybrid search** — pgvector cosine + Postgres tsvector + pg_trgm. Modes: `hybrid` (default RRF fusion), `dense`, `lexical`, `grep`, `exact`.
- **Async indexing** — write returns 202; an internal worker pool extracts → chunks → embeds. Optional `?wait=true` blocks until ready.
- **Per-tenant quota** (raw bytes), retention (keep last N versions per path), retention GC, audit log.
- **Filesystem-agnostic blob store** — PVC, GCS-fuse, or local. Just set `GV_BLOB_ROOT`.

## Documentation

| Doc | Topic |
|-----|-------|
| [docs/design.md](docs/design.md) | Architecture diagram, identity model, process model |
| [docs/api.md](docs/api.md) | Full REST surface (`/v1`, problem+json errors) |
| [docs/storage.md](docs/storage.md) | Postgres schema, blob layout, quota, retention, audit |
| [docs/indexing.md](docs/indexing.md) | Extract → chunk → embed pipeline, worker pool, search modes |
| [docs/auth.md](docs/auth.md) | Bearer keys, capabilities, principal resolution |
| [docs/ghost-integration.md](docs/ghost-integration.md) | World YAML binding, `syscall.vault.*` tools |
| [docs/mcp.md](docs/mcp.md) | `gvmcp` bridge for Cursor / Claude |
| [docs/operations.md](docs/operations.md) | Config, deploy, observability, failure modes |

## Code layout

```
cmd/gvsvd     HTTP server (REST + worker pool + GC ticker)
cmd/gvmcp     MCP bridge (vault_search/read/write/list/delete)
cmd/gvctl     Operator CLI

internal/api          Chi router and handlers
internal/auth         Bearer key parsing, capability resolution
internal/blob         Filesystem blob store (PVC/gcsfuse-agnostic)
internal/chunker      Text → chunks (sliding + markdown-heading-aware)
internal/embed        OpenAI-compatible embedding client
internal/extract      Pluggable text extractors (text/md/html/code/pdf/epub + OCR)
internal/index        Indexer + worker pool + ?wait=true wait loop
internal/search       Dense / lexical / grep / hybrid (RRF) fusion
internal/store        pgx data access (one file per resource)
internal/retention    Retention GC ticker
internal/mcpbridge    MCP bridge implementation
internal/vaultclient  Reusable Go HTTP client (used by mcpbridge)

db/migrations         goose migrations (one v2 init)
configs               gvsvd.yaml defaults
integration           end-to-end tests against pgvector via testcontainers
```

## Quick start

```sh
make setup                    # cp .env.example .env
# edit .env: GV_ADMIN_KEY (required), GV_OPENAI_API_KEY
make compose-up

# bootstrap a tenant + admin user + first API key
GV_TOKEN=$GV_ADMIN_KEY bin/gvctl tenant-create -name local-dev
# → save admin_api_key from the response

ADMIN=gvk_xxx_yyy
GV_TOKEN=$ADMIN bin/gvctl collection-create <tenant_id> docs
GV_TOKEN=$ADMIN bin/gvctl doc-write <tenant_id> docs notes/hello.md ./README.md -wait
GV_TOKEN=$ADMIN bin/gvctl doc-write <tenant_id> docs papers/slide.pdf ./deck.pdf -mime application/pdf -wait
GV_TOKEN=$ADMIN bin/gvctl search <tenant_id> "memory consolidation"
```

Full bootstrap walkthrough: [docs/operations.md § Bootstrapping a tenant](docs/operations.md#bootstrapping-a-tenant).

## Testing

```sh
make test            # unit
make integration     # spins pgvector via testcontainers; covers Phase 1+2+3+4 end-to-end
```

Integration covers tenant create → admin key mint → collection → document write with `?wait=true` → indexed `ready` → read with `content=text` → hybrid search hits → stats reflect bytes/chunks/embeddings.

## Roadmap (v2+)

- docx / xlsx extractors (pluggable)
- Per-collection embedding models / per-collection ACL
- Encryption at rest (per-tenant)
- JWT exchange for per-user blast-radius isolation
- Cost-based quota (token spend)
- Replace Ghost's `knowledge` table
- Multi-region / sharded Postgres
