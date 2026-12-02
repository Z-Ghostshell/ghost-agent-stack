# Indexing and search

## Pipeline

```mermaid
sequenceDiagram
    participant C as Client
    participant API as REST handler
    participant DB as Postgres
    participant W as Worker pool
    participant E as Extractor + chunker + embedder

    C->>API: POST /paths/{path}  (bytes, mime)
    API->>API: hash bytes → sha256
    API->>DB: write blob, upsert document_versions, enqueue index_jobs (txn)
    alt ?wait=true
        API->>API: register version_id waiter
    end
    API-->>C: 202 {version_id, status: pending}

    loop every poll_period
        W->>DB: SELECT … FOR UPDATE SKIP LOCKED
        W->>E: extract → chunks → embeddings
        W->>DB: insert chunks + embeddings, mark version=ready
        W-->>API: signal waiter
    end

    Note over API,C: if ?wait=true the handler returns 200 once signaled
```

## Extractors

`internal/extract` is a tiny registry of pluggable `Extractor` implementations selected by mime type:

| Mime | Extractor | Notes |
|------|-----------|-------|
| `text/plain`, empty, `text` | plain | passthrough |
| `text/markdown`, `text/x-markdown` | markdown | passthrough, but tags `language=markdown` so the chunker uses heading-aware splits |
| `text/html`, `application/xhtml+xml` | html | strips `<script>`/`<style>` and HTML tags via three regexes; collapses whitespace |
| `text/x-*`, common `application/x-*` (json, yaml, toml, javascript, typescript, go, python, rust, shell), `application/json` | code | passthrough; tags language for chunker hint |
| `application/pdf` | pdf | per-page `pdftotext`; if text density is below `extract.min_chars_per_page`, `pdftoppm` + `tesseract` OCR for that page |
| `application/epub+zip` | epub | ZIP + OPF spine → XHTML stripped to plain text |
| anything else | — | `415 unsupported_mime` |

PDF ingest returns `503 extract_unavailable` when `pdftotext` / `pdfinfo` are missing on the host. Configure tools via `extract.*` in [`configs/gvsvd.yaml`](../configs/gvsvd.yaml) (Docker image installs poppler + tesseract).

### PDF OCR flow

```mermaid
flowchart TD
  upload[PDF bytes in blob]
  page[For each page up to pdf_max_pages]
  text[pdftotext -layout]
  check{chars >= min_chars_per_page?}
  ocr[pdftoppm PNG + tesseract]
  join[Join with --- Page N --- markers]
  chunk[chunker + embed]
  upload --> page --> text --> check
  check -->|yes| join
  check -->|no| ocr --> join
  join --> chunk
```

Successful PDF indexing merges `metadata.extract` (`engine`, `pages`, `ocr_pages`, `chars`) on the version row.

docx / xlsx remain future extractors (same registry pattern).

## Chunker

`internal/chunker` produces ordered `Piece` records:

- **Sliding** (default): `Size`-rune window with `Overlap`-rune step (`step = Size - Overlap`). Each piece is then capped at `MaxBytes` to keep embedding token counts bounded.
- **Markdown-aware**: enabled when `MarkdownAware: true` and the language is `markdown` or the text starts with a `#` / `##` / `###` line. The text is split on heading lines, each section becomes a chunk if it fits in `Size` runes, else falls back to sliding within the section. Heading lines stay attached to their following section.

Defaults: `size=1200`, `overlap=200`, `markdown_aware=true`, `max_chunk_bytes=32768`. Tunable globally via `chunker.*` in `configs/gvsvd.yaml`.

## Worker pool

`internal/index.RunWorkers` starts `worker.concurrency` goroutines per `gvsvd` process. Each worker:

```text
loop {
    sleep poll_period
    while job := ClaimJob(workerID) {
        IndexVersion(job.VersionID)
            -> read blob, extract, chunk, embed, replace chunks for this version, mark ready
        on error:
            attempts++
            backoff = attempts^2 * 5s
            if attempts >= max_attempts: status = failed
            else: status = pending, available_at = now() + backoff
        on success:
            status = done
        signal any ?wait=true waiter for the version
    }
}
```

Job claim is `SELECT id, … FROM index_jobs WHERE status IN ('pending','failed') AND available_at <= now() ORDER BY available_at LIMIT 1 FOR UPDATE SKIP LOCKED`, then `UPDATE` to `running`. This makes the pool horizontally safe — multiple `gvsvd` replicas can run against the same database.

Defaults: `concurrency=4`, `max_attempts=5`, `poll_period=2s`, `wait_timeout=30s`.

## Wait semantics (`?wait=true`)

The HTTP handler registers a per-`version_id` channel before returning. Workers `signal` all waiters when they complete (success or failure). The handler returns:

- `200 OK` with `status=ready` if indexing completed within `wait_timeout`.
- `202 Accepted` with `status=pending|failed` otherwise (use `GET /v1/tenants/{t}/versions/{id}` to follow up).

The wait does not block other requests; channels are bookkept in an `sync.Mutex`-guarded map. If the worker finishes before the handler registers, a status pre-check at the top of `Wait` short-circuits.

## Search modes

All modes filter by `tenant_id`, optional `collection_id IN (…)`, optional `path_prefix LIKE 'foo/%'`, and exclude soft-deleted documents/versions.

| Mode | Index used | Ranking |
|------|------------|---------|
| `dense` | `chunk_embeddings` HNSW cosine | `1 - (embedding <=> query)` |
| `lexical` | GIN on `chunks.search_tsv` | `ts_rank_cd(search_tsv, plainto_tsquery('english', q))` |
| `grep` | trigram GIN on `chunks.text` | `similarity(text, q)`, `text % q` filter |
| `exact` | trigram-accelerated `ILIKE '%q%'` | unranked, ordered by path/ord |
| `hybrid` | `dense` + `lexical` fused | reciprocal-rank fusion (RRF), `1 / (k + rank)` weighted by `search.hybrid_weights` (dense 0.6, lexical 0.4 default) |

Hybrid pulls 2× the requested `k` from each underlying mode (min 20), fuses, then trims back to `k`. If embedding fails (e.g. provider outage), hybrid degrades to lexical-only without erroring.

**Non-embeddable formats** (`css`, `code`, `binary`): still extract and insert text chunks (so `grep` / `exact` work), but skip vector embeddings and are filtered out of dense / lexical / hybrid. Filename/@-mention discovery still works via the vault document list. See `format.Embeddable` / `NonEmbeddableFormatStrings`.

`exact` is intentionally simple: trigram contains forces use of the GIN index, then `ILIKE` filters to literal substring matches. Use it for things like quoted phrases, function names, or short identifiers where ranking is meaningless.

## Re-indexing

Workers always run `DELETE FROM chunks WHERE version_id = $1` before re-inserting, so a re-tried job produces clean state even if a previous attempt partially succeeded. `chunk_embeddings` cascades on chunk delete.

**Renames and moves do not re-index.** `chunks` and `chunk_embeddings` key off `version_id` and carry no path; the indexer reads only the blob bytes plus `mime_type`/`content_format`; and search resolves `documents.path` by JOIN at query time. So changing a path can never invalidate the index — a moved document keeps its chunks and answers searches at its new path immediately. `POST .../organize` enqueues a job only when the new extension implies a different `(content_format, mime_type)` — that pair drives `SelectSplitMode`, `ChunkLanguage`, `Embeddable`, and extractor selection — and its `reindex_pending` counts exactly those. Note `a.md` → `a.markdown` maps to the same pair and so does not re-index.

To force re-index of an already-`ready` version (e.g. after a chunker config change), insert a fresh `index_jobs` row pointing at the version, or call `POST /v1/tenants/{t}/reindex` with `{"scope":"all"}` (optionally scoped by `collection_id`). The dashboard Collections page exposes a **Reindex failed** control for the common recovery path after embedding outages. The retention GC will also re-enqueue versions that look stuck in `running` longer than `stuck_job_timeout`.
