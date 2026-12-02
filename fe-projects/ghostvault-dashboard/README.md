# GhostVault dashboard

Admin UI for GhostVault (`gvsvd`), built with React + Vite.

## Auth

The dashboard uses the **admin API key** (`GV_ADMIN_KEY` on gvsvd), not vault unlock or session tokens.

| Env (Vite) | Maps to |
|------------|---------|
| `VITE_GV_ADMIN_KEY` | `GV_ADMIN_KEY` |
| `VITE_GV_TENANT_ID` | Optional default tenant UUID |

Document uploads need a **per-user** API key (the root admin cannot write documents). On the first upload for a user, the dashboard mints a write key via `POST …/users/{id}/keys` and caches it in the browser.

## Tabs

1. **Tenants**: create, list, update, delete tenants (`/v1/admin/tenants`); set the active tenant.
2. **Inject**: pick tenant, user, collection; upload a file or paste text (`POST …/paths/{path}`).
3. **Collections**: create collections with frozen indexing settings; index failure badges; stats; delete; **Reindex failed** / **Reindex all**.
4. **Retrieval**: hybrid search (`POST …/search`) and fetch by path (`GET …/paths/{path}?content=text|metadata|raw`).
5. **Config**: LLM router URL and key, embedding model, per-collection overrides (`GET/PATCH /v1/admin/config`).

## Local dev

```sh
npm ci
GHOSTVAULT_BASE_URL=http://127.0.0.1:8080 VITE_GV_ADMIN_KEY=<admin key> npm run dev
```

`GHOSTVAULT_BASE_URL` (or `GHOSTVAULT_PROXY_URL`) is the target of the Vite `/v1` proxy.

With Docker, `make up-vault` from the repository root serves the dashboard behind an edge on http://localhost:5180.

## Docker

- **Build context:** `fe-projects/ghostvault-dashboard`
- **Typical build args:** `VITE_DASHBOARD_BASE=/dashboard/`, `VITE_API_BASE_URL=/api`

Do not bake production admin keys into public images unless the dashboard is network-restricted.
