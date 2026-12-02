# Operations

## Configuration

`gvsvd` config layers, lowest precedence first:

1. Defaults baked into `internal/config.Defaults()`.
2. YAML file — path from `GV_CONFIG_FILE` or `-config`. The Docker image ships `/etc/ghostvault/gvsvd.yaml`.
3. Env vars (highest precedence).

### Required env

| Var | Notes |
|-----|-------|
| `GV_DATABASE_URL` (or `DATABASE_URL`) | Postgres DSN, e.g. `postgres://gv:gv@db/ghostvault?sslmode=disable` |
| `GV_BLOB_ROOT` | Filesystem path for original document bytes. PVC, gcsfuse, or local. Created if missing. |
| `GV_ADMIN_KEY` | Cluster root bearer. Generate with `openssl rand -hex 32`. Treat as a secret. |
| `GV_OPENAI_API_KEY` (or `OPENAI_API_KEY`) | Embedding provider key |
| `GV_OPENAI_BASE_URL` (or `OPENAI_BASE_URL`) | OpenAI-compatible base URL, must include `/v1` for `api.openai.com` |

### Optional env

| Var | Default |
|-----|---------|
| `GV_LISTEN_ADDR` | `:8080` |
| `GV_CONFIG_FILE` | unset |
| `GV_EMBEDDING_MODEL` | from yaml or `text-embedding-3-small` |
| `GV_EMBEDDING_DIM` | from yaml or `1536` |
| `GV_EXTRACT_ENABLED` | `0` or `false` disables PDF extraction |

### YAML knobs (`configs/gvsvd.yaml`)

```yaml
embedding:   {model, dim}
chunker:     {size, overlap, markdown_aware, max_chunk_bytes}
worker:      {concurrency, max_attempts, poll_period, wait_timeout}
search:      {hybrid_weights:{dense, lexical}, default_k, max_k}
quota:       {default_bytes}
retention:   {keep_last_n_default, gc_interval, gc_grace, stuck_job_timeout}
extract:     {enabled, pdftotext, pdftoppm, pdfinfo, tesseract, ocr_langs, pdf_max_pages, min_chars_per_page, timeout}
blob:        {root}
```

### PDF / EPUB host dependencies

The Docker image installs **poppler-utils** (`pdftotext`, `pdftoppm`, `pdfinfo`) and **tesseract-ocr** (+ `tesseract-ocr-data-eng`). On bare metal:

```sh
# macOS
brew install poppler tesseract

# Debian/Ubuntu
apt install poppler-utils tesseract-ocr tesseract-ocr-eng
```

When PDF tools are detected at startup, `worker.wait_timeout` is bumped to at least **120s** so `?wait=true` can finish small OCR jobs. Large PDFs should use `wait=false` and poll `GET /v1/tenants/{t}/versions/{id}`.

`embedding.dim` is enforced via `ALTER TABLE chunk_embeddings ALTER COLUMN embedding TYPE vector(N)` at startup. Safe on an empty table; **changing the dim after data exists requires a clean reseed** ([storage.md](storage.md#embedding-dimension)).

## Local development

```sh
make setup                    # cp .env.example .env if missing
# edit .env: GV_ADMIN_KEY (required), GV_OPENAI_API_KEY
make compose-up               # Postgres (pgvector) + gvsvd
make compose-down             # stop, keep volumes
make reset-db                 # nuke pg + blob volumes, restart fresh

make build                    # → bin/gvsvd, bin/gvmcp, bin/gvctl
make test                     # unit
make integration              # end-to-end via testcontainers (Docker required)
```

`docker-compose.yml` mounts `./configs/gvsvd.yaml` into `/etc/ghostvault/gvsvd.yaml`, persists Postgres in the `gv_pg` named volume, and persists blobs in the `gv_blobs` named volume mounted at `/mnt/vault`.

## Bootstrapping a tenant

```sh
# 1) cluster root mints the tenant + admin user + first key
GV_TOKEN=$GV_ADMIN_KEY bin/gvctl tenant-create -name local-dev
# → save admin_api_key

# 2) create a collection (using the admin api key now, not the root key)
ADMIN=gvk_xxx_yyy
GV_TOKEN=$ADMIN bin/gvctl collection-create <tenant_id> docs

# 3) write + search
GV_TOKEN=$ADMIN bin/gvctl doc-write <tenant_id> docs notes/hello.md ./README.md -wait
GV_TOKEN=$ADMIN bin/gvctl search <tenant_id> "memory consolidation"

# 4) (optional) mint a per-app user
GV_TOKEN=$ADMIN bin/gvctl user-create <tenant_id> ghost-prod
GV_TOKEN=$ADMIN bin/gvctl user-grants <tenant_id> <user_id> read,write
GV_TOKEN=$ADMIN bin/gvctl user-key    <tenant_id> <user_id>
```

`gvctl help` lists all commands.

## Reconciling a managed directory

Use `sync-dir` to make a local directory the Git-owned source for one non-root path prefix in a collection:

```sh
GV_TOKEN=$SYNC_KEY bin/gvctl sync-dir <tenant_id> product-faq ./knowledge/product-faq \
  -prefix managed/product-faq \
  -create-collection \
  -prune \
  -wait
```

The command resolves `<collection>` by exact ID or exact name. A missing collection is created only with `-create-collection`; if concurrent creation returns HTTP 409, the command re-lists once and uses the exact match. The sync credential therefore needs collection list/create, document list/write, and, when `-prune` is enabled, document delete capabilities.

The source is walked recursively in lexical relative-path order. Only regular files are accepted: symlinks and special files fail the run. Each relative POSIX path maps to `<prefix>/<relative-path>`. The prefix is mandatory, relative, clean, and non-root so the command can never claim the collection root. GhostVault infers each document's MIME type from its remote path using the server's canonical format rules.

All desired files are uploaded through the normal path-addressed document API. GhostVault's content-hash deduplication makes unchanged reruns idempotent. With `-wait`, every upload must return `status=ready`; pending, failed, or malformed results fail the run. Pruning starts only after every write succeeds and deletes only stale paths returned under the managed prefix.

Document listing requests `limit=1000`, the current API maximum. When pruning is requested, a result of 1,000 documents fails closed because the unpaginated response may be truncated. Split larger corpora across managed prefixes or add API pagination before pruning them.

Use `-dry-run` to resolve and inspect remote state and print `upload_planned` and deletion counts without creating a collection, uploading, or deleting. Because document listings do not expose content digests, dry-run conservatively plans every local file for upload; GhostVault deduplicates unchanged content during a real run. If the collection is missing and `-create-collection` is also specified, dry-run reports the planned collection and uploads without issuing any mutation. The final JSON summary contains only collection/prefix identifiers and counts; it never prints the bearer token or document contents.

A managed prefix must have one writer. Do not let agents or another deployment job write beneath it: the next successful `-prune` reconciliation will delete paths absent from the source directory. Documents elsewhere in the collection are outside the command's ownership and are never pruned.

## Observability

- **Stdout: structured JSON via `log/slog`.** Boot log records `addr`, `blob_root`, `embedding_model`, `embedding_dim`, `worker_concurrency`. Per-request log records `method, path, status, bytes, dur_ms, req_id` for `/v1/*` and `/healthz`/`/readyz`.
- **Worker errors** print `[worker N] job <id> failed (attempt N): <err>` with the full error chain.
- **Retention errors** print `[retention] …` with context.
- `chi/middleware.RequestID` injects an `X-Request-Id` header so callers can correlate.

There is no Prometheus exporter in v1. Counts live in Postgres (`/v1/tenants/{t}/stats`) and `index_jobs` table.

## Health & readiness

- `GET /healthz` returns `200 ok` whenever the process is up. Use for liveness probes.
- `GET /readyz` pings Postgres before returning. Use for readiness gates and post-deploy smoke checks.

Workers and the GC ticker do not start until after the migration runs successfully, so a `502` from `/readyz` indicates the database is not reachable.

## Failure modes

| Symptom | Cause | Recovery |
|---------|-------|----------|
| `version.status=failed` after a write | Extractor error (OCR timeout, corrupt PDF), embedding provider error, blob unreadable | `GET /v1/tenants/{t}/versions/{id}` shows `error`. Fix the cause, then `POST /v1/tenants/{t}/reindex` (`{"scope":"failed"}`) from the GhostVault dashboard Collections page, or re-upload / insert a fresh `index_jobs` row. |
| HTTP `503 extract_unavailable` on PDF upload | `pdftotext` / `pdfinfo` not on PATH | Install poppler-utils (see § PDF / EPUB host dependencies) or set `extract.enabled: false` and avoid PDF mime. |
| `quota_exceeded` (HTTP 507) | Tenant `quota_bytes` would be exceeded by this write | `PATCH /v1/admin/tenants/{id}` to raise quota, or wait for retention GC, or `DELETE` old documents. |
| Jobs stuck in `running` | Worker crashed mid-job | Retention GC requeues after `retention.stuck_job_timeout` (default 2h). |
| Hybrid search returns lexical-only | Embedding provider unreachable | Logs show `embed: …`. Hybrid degrades gracefully; lexical hits are still served. |
| Re-uploading the same bytes does nothing | Idempotent path: `unique(document_id, content_sha256)` matched | Expected — the existing version is reused, no quota cost. |
| Embedding dim mismatch on startup | `cfg.Embedding.Dim` differs from the column type and the table has rows | Drop and reseed the database; the dim is a deploy-time choice. |

## Deployment

The shipped Dockerfile builds all three binaries with `CGO_ENABLED=0` and runs as the unprivileged `ghostvault` user. Mount:

- `/etc/ghostvault/gvsvd.yaml` — read-only config.
- `/mnt/vault` — RW PVC or gcsfuse mount.

In Kubernetes, run `gvsvd` as a `Deployment` (multiple replicas are supported because the worker uses `SELECT … FOR UPDATE SKIP LOCKED` and the blob store is content-addressed). Run `gvmcp` as a separate `Deployment` per tenant binding.
