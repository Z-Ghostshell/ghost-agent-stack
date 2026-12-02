# Ghost integration

Ghost talks to GhostVault over HTTPS using a per-world tenant binding. When configured, Ghost agents granted `syscall.vault.*` tools call into the Vault REST API for indexing and retrieval. The MCP bridge (`gvmcp`) provides the same surface to Cursor / Claude.

## World YAML binding

Add a `vault:` block to `world-config.yaml` (loaded via `internal/config/worldcfg.go`):

```yaml
vault:
  endpoint: https://vault.internal/v1
  tenant_id: 5f9d8e7a-...                    # opaque, minted by Vault
  api_key_env: GHOST_VAULT_KEY               # env var holding the bearer
  default_collections: [memories, kb]        # used when an agent omits "collection"
```

`internal/control/world_config.go` propagates `cfg.Vault` into `control.Config.Vault`. At agent registration (`buildToolRegistry`), the control plane calls `buildVaultContext(agentID)`:

- If `Vault` is unset, missing `endpoint`, or missing `tenant_id`, return `nil`.
- Read the API key from `os.Getenv(api_key_env || "GHOST_VAULT_KEY")`. If empty, log a warning and return `nil`.
- Otherwise return a `tools.VaultContext` with the endpoint, tenant id, key, default collections, and agent id.

When the context is `nil`, `syscall.vault.*` entries in `tools.md` are skipped with a warning. This makes the binding a no-op locally without breaking world bootstrap.

## Tools

All six live in `ghost/internal/tools/syscall_vault.go`. Each calls `tools.VaultContext.doJSON` / `doBytes` against the configured endpoint.

| Tool | Params | Returns |
|------|--------|---------|
| `syscall.vault.discover` | _none_ | JSON `{tenant_id, grants, default_collection, collections: [{name, id, capabilities}]}`. Caches collection name→UUID; call this once before the first read/write in a session. |
| `syscall.vault.search` | `query` (req), `mode`, `k`, `collections`, `path_prefix`, `return` (`metadata`\|`full`) | JSON of `{hits: [...]}`. Each hit includes `collection` (name) and `collection_id` so multi-collection search does not force the agent to guess. Defaults `collections` to the bound `default_collections`. `return=full` returns chunk text in hits. |
| `syscall.vault.read` | `path` (req), `collection`, `content` (`text`\|`metadata`) | JSON `{document, version, text?, language?}`. `collection` defaults to the first bound collection. |
| `syscall.vault.write` | `path` (req), `content` (req), `collection`, `mime`, `content_format`, `wait` | JSON `{document, version, status}`. `mime` defaults to `text/markdown`; `wait` defaults to **true** for agents. |
| `syscall.vault.list` | `collection`, `prefix` | JSON `{documents: [...]}`. |
| `syscall.vault.delete` | `path` (req), `collection` | Plain "vault: <path> deleted" output on success. |

`collection` accepts either a collection name (resolved through a per-context cache against `GET /v1/tenants/{t}/collections`) or a UUID. Document paths are URL-escaped per segment before they hit gvsvd, so paths like `inbox/2026-06-01-q3 plan.md` survive intact.

## Privilege grouping

Add the tool names to the agent's `tools.md` privilege groups (or world-level `tool_privileges`). They are also part of `allKnownBuiltinTools` in `internal/control/control.go`, so unknown-name warnings are correctly distinguished from privilege denials.

## Auth model

`ghost-agent` v1 provisions one tenant per user and reuses the tenant's bootstrap admin user as the per-agent identity (1 agent = 1 tenant). The minted API key flows through `POST /api/agents/{id}/secrets` so the Ghost server stores it encrypted at rest; agents never see the cluster `GV_ADMIN_KEY`. `buildVaultContext` reads the per-agent decrypted secret first, falling back to `os.Getenv(api_key_env)` for legacy single-key deployments. `MergeAgentSecrets` triggers a per-agent tool registry rebuild when the merged secret matches `api_key_env`, so the next vault syscall sees the new key without an agent restart.

Larger-scale deployments that want shared tenants can leave per-agent metadata empty and fall back to the world-level `vault.tenant_id` + a shared `GHOST_VAULT_KEY`.

## Coexistence with `syscall.knowledge.*`

The legacy `knowledge` tools remain as-is (Postgres-backed inside Ghost). They are tuned for small, prose-style facts with explicit per-agent / per-team ACLs. Vault is for **larger artifacts** that benefit from chunked embedding + tsvector + grep search: PDFs, EPUBs, HTML, code, source materials, design docs.

Both systems run in parallel. v2 may route `syscall.knowledge.*` through Vault behind the scenes, but v1 keeps them independent.

## End-to-end snapshot

```mermaid
sequenceDiagram
    participant A as Ghost agent
    participant V as VaultContext (in agent goroutine)
    participant H as gvsvd /v1
    participant W as gvsvd worker
    participant E as embedding model

    A->>V: syscall.vault.write {path: notes/x.md, content, wait: true}
    V->>V: resolveCollection("kb") → uuid (cached)
    V->>H: POST /v1/tenants/{t}/collections/{c}/paths/notes/x.md?wait=true
    H->>H: hash, blob write, document_versions, index_jobs (txn)
    H-->>V: 202 status=pending (waiter registered)
    W->>H: claim job, extract, chunk
    W->>E: embed chunks
    W->>H: insert chunks + embeddings, status=ready, signal waiter
    H-->>V: 200 status=ready
    V-->>A: {document, version, status: ready}
```
