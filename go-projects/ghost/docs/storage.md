# Storage Design

Ghost uses several storage backends:

- **PostgreSQL** for structured agent state (memories, knowledge, tasks, agents, channels).
- **GCS-backed data directory** (`/mnt/data`) for internal runtime state (events WAL, world `state.json`).
- **GCS-backed workspace directory** (`/mnt/workspace`) for per-agent working files via the toolbox sidecar.
- **Bare Git artifact repos** under `/mnt/repos/` — see [artifact-system.md](artifact-system.md).
- **GhostVault tenant** (optional, via HTTPS) — multi-tenant document indexing and retrieval. Agents granted `syscall.vault.*` tools talk to a configured tenant. See [Ghost Vault binding](#ghost-vault-binding) below.

When GCS is unavailable, both `/mnt/data` and `/mnt/workspace` fall back to the local `data/` directory.

## PostgreSQL

Connection is via `DATABASE_URL`, which is **required**. If it is unset, or the server cannot connect, or migrations fail, Ghost **exits** at startup (no file-only fallback).

Migrations are embedded in `internal/store/pgstore/migrations/` and run automatically on startup.

### Tables

**agents** — one row per agent instance. Static config (soul, goal, tools, agent) lives in the archetype markdown; this table holds runtime/dynamic state.

| Column           | Type        | Purpose                              |
|------------------|-------------|--------------------------------------|
| id               | TEXT PK     | Agent instance ID                    |
| archetype        | TEXT        | Archetype name                       |
| name             | TEXT        | Display name                         |
| owner_id         | TEXT        | Owner (empty string if unowned)      |
| world_id         | TEXT        | World this agent belongs to          |
| kind             | TEXT        | `persistent` or `dynamic`            |
| status           | TEXT        | `running` or `stopped`               |
| config_overrides | JSONB       | Per-instance config overrides        |
| metadata         | JSONB       | Arbitrary metadata                   |
| created_at       | TIMESTAMPTZ | Creation time                        |
| updated_at       | TIMESTAMPTZ | Last update                          |
| last_active_at   | TIMESTAMPTZ | Last activity (nullable)             |

Indexes on `world_id`, `archetype`, and `owner_id` (partial).

**LLM model overrides (PostgreSQL)** — when Ghost uses Postgres, dashboard/API LLM overrides are persisted:

- **`config_overrides.llm_model_override`** (JSON object on `agents`): optional `provider`, `model`, and `whisper_model` for a per-agent override. Other keys in `config_overrides` are preserved when updating. Agent memory clean (`CleanData`) does **not** remove this field.
- **`world_llm_global`**: one row per `world_id` (primary key). Use **`world_id = ''`** when no world is configured. Column **`patch`** stores the merged global override JSON. Reloaded at process start and when the runtime world config changes (`LoadWorld` / `UnloadWorld`).

If `DATABASE_URL` is unset (local tests), overrides stay in-memory only.

**memories** — dialogue summaries used for long-term agent memory. Distinct from **dialog** (full user thread transcripts in GhostVault + volume index). See [dialog.md](dialog.md).

| Column         | Type        | Purpose                                 |
|----------------|-------------|-----------------------------------------|
| id             | BIGSERIAL PK| Auto-increment ID                       |
| agent_id       | TEXT FK     | → agents(id) ON DELETE CASCADE          |
| content        | TEXT        | Dialogue summary text                   |
| turn_number    | INT         | Conversation turn                       |
| token_estimate | INT         | Estimated tokens (for budget trimming)  |
| created_at     | TIMESTAMPTZ | Creation time                           |
| source         | TEXT        | *(planned)* `turn` or `dialog_archive` — see [dialog-syscall.md](dialog-syscall.md) |

Indexes on `(agent_id, created_at DESC)` and `(agent_id, turn_number DESC)`.

**agent_skills** — tracks which skills each agent has acquired and whether they are active.

| Column      | Type        | Purpose                              |
|-------------|-------------|--------------------------------------|
| agent_id    | TEXT FK     | → agents(id) ON DELETE CASCADE       |
| skill_name  | TEXT        | Skill identifier                     |
| active      | BOOLEAN     | Whether the skill is currently active|
| acquired_at | TIMESTAMPTZ | When the agent acquired the skill    |

Primary key: `(agent_id, skill_name)`.

**tasks** — work items assigned to agents. Created by orchestrator agents, executed by worker agents.

| Column      | Type        | Purpose                              |
|-------------|-------------|--------------------------------------|
| id          | TEXT PK     | Auto-generated UUID                  |
| world_id    | TEXT        | World this task belongs to           |
| owner_id    | TEXT FK     | → agents(id), assigned agent         |
| created_by  | TEXT FK     | → agents(id), agent that created it  |
| title       | TEXT        | Short task title                     |
| description | TEXT        | Detailed task description            |
| status      | TEXT        | `todo`, `wip`, `cancelled`, or `finished` |
| priority    | INT         | Higher = more important (default 0)  |
| metadata    | JSONB       | Arbitrary metadata                   |
| created_at  | TIMESTAMPTZ | Creation time                        |
| updated_at  | TIMESTAMPTZ | Last update                          |

Indexes on `(owner_id, status)` and `world_id`.

**knowledge** — world-level shared knowledge entries accessible to agents via permissions. See [knowledge.md](knowledge.md) for the full design.

| Column     | Type        | Purpose                              |
|------------|-------------|--------------------------------------|
| id         | TEXT PK     | Human-readable slug (e.g. `company-handbook`) |
| world_id   | TEXT        | World this entry belongs to          |
| title      | TEXT        | Display name                         |
| content    | TEXT        | Knowledge body (markdown)            |
| created_at | TIMESTAMPTZ | Creation time                        |
| updated_at | TIMESTAMPTZ | Last modification                    |

Index on `world_id`.

**knowledge_access** — per-agent permission grants on knowledge entries.

| Column       | Type        | Purpose                              |
|--------------|-------------|--------------------------------------|
| knowledge_id | TEXT FK     | → knowledge(id) ON DELETE CASCADE    |
| agent_id     | TEXT        | Agent granted access                 |
| permission   | TEXT        | `read` or `write`                    |
| granted_at   | TIMESTAMPTZ | When access was granted              |

Primary key: `(knowledge_id, agent_id, permission)`. Index on `agent_id`.

**token_usage_daily** — pre-aggregated daily token usage buckets, one row per (agent, provider, model, day).

| Column        | Type   | Purpose                                      |
|---------------|--------|----------------------------------------------|
| agent_id      | TEXT   | Agent that made the LLM calls                |
| provider      | TEXT   | LLM provider (e.g. `anthropic`)              |
| model         | TEXT   | Model name (e.g. `claude-sonnet-4-20250514`) |
| day           | DATE   | Calendar day (UTC)                            |
| input_tokens  | BIGINT | Sum of input tokens for the day              |
| output_tokens | BIGINT | Sum of output tokens for the day             |
| calls         | BIGINT | Number of LLM calls for the day              |

Primary key: `(agent_id, provider, model, day)`. Index on `day`.

### Structured state (PostgreSQL)

Agent records, memories, skills, knowledge, tasks, schedules, token usage, and related features use the tables above. There is no DB-less mode.

Events, world state, and workspace files still use the filesystem under `/mnt/data` and the workspace root.

## Data Directory — `/mnt/data`

When **`world_id`** is set in the world YAML (e.g. `world0`), Ghost sets `DataDir` and workspace roots to `/mnt/data/{world_id}` and `/mnt/workspace/{world_id}` unless **`GHOST_DATA_DIR`** or **`WORKSPACE_DIR`** are already set in the environment. Prompt capture is **disabled by default** and is never enabled by `world_id`: explicitly set **`paths.prompt_debug`** or **`GHOST_PROMPT_DEBUG_DIR`** to opt into a private, bounded session. See [prompt-debug-log.md](prompt-debug-log.md) for permissions, limits, sensitive-body suppression, and the no-historical-deletion policy. **Bare artifact repos are not world-scoped:** the default base is **`/mnt/repos`** (one directory per business `repo_id`), shared with the Artifact System and devtools `repo-git`. Override only with **`ARTIFACT_REPOS_DIR`** if needed. Local Docker mounts the repo `config/` tree at `/app/config`. Optionally set **`GHOST_CONFIG=/app/config/<file>.yaml`** in the environment for boot-time world, or load a world at runtime via the admin API / dashboard.

**Migration:** If an older deployment stored repos under `/mnt/repos/{world_id}/`, move or merge them to `/mnt/repos/{repo_id}/`, or set **`ARTIFACT_REPOS_DIR=/mnt/repos/{world_id}`** until migration completes.

The data directory (default `data/`, or an explicit path from env / `world_id` above) holds Ghost internal runtime state.

```
/mnt/data/
├── events/
│   └── events.jsonl          # Event WAL (append-only JSONL)
└── world/
    └── state.json            # Shared world state (JSON key-value map)
```

Agent memory, skills, tasks, and related state live in **PostgreSQL** only. `agents/{id}/` may still contain legacy files from older runs; they are not written in normal operation when Ghost starts with a database.

| Path | Purpose | Writer |
|------|---------|--------|
| `events/events.jsonl` | Append-only event WAL, replayed on startup | `internal/events/memory.go` (WithWAL) |
| `world/state.json` | Shared world state (JSON key-value map) | `internal/world/state.go` |

## Agent Workspace — `/mnt/workspace`

With **`world_id`** set, the per-world root is `/mnt/workspace/{world_id}/`; each agent then uses `/mnt/workspace/{world_id}/{agent_id}/`. Without **`world_id`**, the legacy layout `/mnt/workspace/{agent_id}/` applies when the workspace root is `/mnt/workspace`.

Each agent gets an isolated workspace directory under that root. This is the working directory for the agent's sandbox and for toolbox commands. Cross-agent access is supported.

Shared read-only directories (e.g. sites templates) are exposed to all agents via the `WORKSPACE_SHARED_DIRS` config. Agents access them through `workspace.read("sites-template/...")`. See [agent-workspace.md](agent-workspace.md) for the full workspace design: layout, GCS mounts, shared directories, per-agent isolation, toolbox integration, and security.

## Event Publishing

Ghost can optionally publish events to an external message bus. The event store is always in-memory (backed by the WAL on disk); these publishers send a copy externally.

| Publisher | Env vars | Code |
|-----------|----------|------|
| **Google Pub/Sub** | `GIS_EVENT_PUBLISHER=pubsub`, `GIS_PUBSUB_PROJECT`, `GIS_PUBSUB_TOPIC` | `internal/events/pubsub.go` |
| **NATS** | `GIS_EVENT_PUBLISHER=nats`, `GIS_NATS_URL`, `GIS_NATS_STREAM` | `internal/events/nats.go` |

## Static Content (read-only)

These directories are read at startup and never written to at runtime:

| Directory | Content | Baked into image |
|-----------|---------|------------------|
| `architect/worlds/{world}/` | World definitions (`world.md`, `laws.md`, `ghost-whisper.md`, archetypes) | No — Ghost uses `/app/architect` from gcsfuse in Kubernetes (`<shared-resource bucket>/ghost/architect`) or a read-only bind mount of the config assets' `architect/` directory in local Docker Compose |
| `architect/skills/` | Skill definitions (`SKILL.md` + optional config) | No — same as worlds |
| `architect/templates/` | Business artifact templates (used by the Artifact System) | No — Artifact System uses `TEMPLATES_DIR` (bind mount or gcsfuse `architect/templates`), not the Ghost image |
| `config/` | World config YAML (`world-config.yaml`, etc.) | No (mounted) |
| `toolbox/` | Toolbox manifests, binaries, and Dockerfiles | No (mounted) |

## GCS Mounts

In production, containers use a mix of PVCs and gcsfuse mounts. Agent workspaces and bare repos are on PVCs. gcsfuse is used for Ghost internal data and shared read-only resources. Additional gcsfuse mounts use the numbered pattern `GCS_BUCKET_2` / `GCS_BUCKET_MOUNT_PATH_2` / `GCSFUSE_OPTIONS_2`, and optionally `_3`, `_4`, … up to `_9`.

| Mount point              | Container        | Backend | Purpose                          |
|--------------------------|------------------|---------|----------------------------------|
| `/mnt/workspace`         | Toolbox-Devtools | PVC     | Per-agent workspace (read-write) |
| `/mnt/repos`             | Toolbox-Devtools + Artifact System | PVC | Bare git repos |
| `/mnt/shared-readonly`   | Toolbox-Devtools | gcsfuse | Shared read-only resources (site templates, cursor config) |
| `/mnt/data` (Ghost)      | Ghost            | gcsfuse | Ghost internal data              |
| `/mnt/prompt_debug`      | Ghost            | gcsfuse | Optional; prompt debug logs      |
| `/app/architect`         | Ghost            | gcsfuse | Full architect tree (Kubernetes); prefix `ghost/architect/` on the shared-resource bucket (read-only) |

**Local Docker Compose:** Ghost bind-mounts the repo’s `architect/` directory to `/app/architect` (`:ro`) instead of using a second gcsfuse mount.

## Local Dev Fallback

When GCS is not configured (`GCS_BUCKET` env var is empty), `entrypoint.sh` skips gcsfuse. The Go engine uses `DataDir` (default `./data`) for everything, and `WorkspaceDir` falls back to `DataDir`. This preserves backward compatibility for local development without GCS.

## Ghost Vault binding

Ghost Vault (`go-projects/ghostvault`) is a separate multi-tenant document indexing service: per-tenant users + ACLs, path-addressed documents with version history, hybrid search (pgvector + tsvector + pg_trgm). Ghost integrates via HTTP using a per-world tenant binding.

### World YAML

```yaml
vault:
  endpoint: https://vault.internal/v1
  tenant_id: 5f9d...           # optional; per-agent metadata wins
  api_key_env: GHOST_VAULT_KEY
  default_collections: [notes] # operator hint; per-agent metadata overrides
```

Only `endpoint` is required; `tenant_id`, `default_collections`, and the
shared API key are fallbacks used when an agent has no per-agent vault
metadata. ghost-agent's standalone stack leaves `tenant_id` empty so each
agent has its own tenant binding.

### Per-agent binding

`buildVaultContext` builds the agent's vault context in this order:

1. **Endpoint** comes from `WorldCfg.Vault.Endpoint` (required).
2. **TenantID** comes from `store.Agent.Metadata["vault_tenant_id"]`,
   falling back to `WorldCfg.Vault.TenantID`.
3. **APIKey** comes from the agent-scoped encrypted secret named by
   `api_key_env` (default `GHOST_VAULT_KEY`), decrypted via the same
   path as `POST /api/agents/{id}/secrets`. Process env is the last
   resort for legacy single-key deployments.
4. **DefaultCollections** comes from
   `store.Agent.Metadata["vault_default_collections"]`, falling back to
   `WorldCfg.Vault.DefaultCollections`.
5. **Grants** comes from `store.Agent.Metadata["vault_grants"]` and
   surface in `syscall.vault.discover` output.

`MergeAgentSecrets` rebuilds the per-agent tool registry when the merged
set contains the configured vault key name, so vault tools become live
without an agent restart after `ghost-agent init` posts the key.

### Tools

| Tool | Purpose |
|------|---------|
| `syscall.vault.discover` | List the bound tenant, the agent's grants, and writable collections. Always call this once before the first vault operation in a session. |
| `syscall.vault.search` | Hybrid / dense / lexical / grep / exact search across bound collections. Each hit includes `collection` + `collection_id` (paths are not unique across collections). `return=full` returns full chunk text in hits. |
| `syscall.vault.read` | Read a document by path; `content=text` returns extracted text, `content=metadata` returns the version row. |
| `syscall.vault.write` | Write a document body (text/markdown/html/code). `wait=true` (default) blocks until indexed. Supports `content_format` (immutable per version). |
| `syscall.vault.list` | List documents in a collection by path prefix. |
| `syscall.vault.delete` | Soft-delete a document; the vault GC removes blobs after the retention grace window. Intentionally **not** granted in the ghost-agent v1 world. |

### Auth

`ghost-agent init` provisions one GhostVault tenant per user and uses the
tenant's bootstrap admin user as the agent identity (1 agent = 1 tenant).
The minted API key is pushed into Ghost via `POST /api/agents/{id}/secrets`
and stored encrypted; agents never see the cluster `GV_ADMIN_KEY`.
Collection creation happens via `GV_ADMIN_KEY` during init and is out of
scope for the agent runtime.

### Why a separate service

The existing `knowledge` table covers small, prose-style facts shared across agents with explicit ACLs. The vault is for **larger artifacts**: PDFs (v2), HTML, code, source materials, design docs — anything that benefits from chunked embedding + tsvector + grep search. The two systems coexist; v2 may route `syscall.knowledge.*` through the vault.
