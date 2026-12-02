# Ghost dashboard

Admin UI for Ghost (React + Vite). One build can talk to **many** Ghost engines through the in-UI endpoint picker.

## Endpoint picker

On first load a modal asks for:

1. **Endpoint**: one entry from the catalog (for example `Local`).
2. **Admin key**: the engine's `LOCAL_GHOST_SERVER_ADMIN_KEY`.

The dashboard probes `GET /api/admin/worlds/status` with `X-Admin-Key`. On success the selection and key are kept in `localStorage` (`gis.endpointSelected`, `gis.adminKeys`). The sidebar footer has **Change** (reopen the picker) and **Sign out** (clear the stored key). Any later 401/403 clears the key and reopens the picker.

The catalog merges two sources by `id`, runtime winning:

- **Build time:** `VITE_GIS_DASHBOARD_ENDPOINTS`, a JSON array of `{id,label,apiBaseUrl,wsBaseUrl?}`.
- **Runtime:** `GIS_DASHBOARD_ENDPOINTS_JSON` on the container, written to `window.__GIS_DASHBOARD__.endpoints` by [`docker-entrypoint-dashboard.sh`](docker-entrypoint-dashboard.sh). Each deployment can expose its own endpoints without a rebuild.

Single-endpoint deployments (empty catalog plus `LOCAL_GHOST_SERVER_ADMIN_KEY` on the container) skip the picker.

Append `?env=<id>` to the URL to pre-select an endpoint, e.g. `https://ghost-dashboard.example.com/?env=staging`.

## Local dev

```sh
npm ci
VITE_DEV_PROXY_TARGET=http://127.0.0.1:2368 npm run dev
```

Vite proxies `/api` and `/ws` to the Ghost engine. For cross-origin endpoints, the engine must list the dev origin in `GIS_ADMIN_CORS_ORIGINS`.

With Docker, `make up-ghost` from the repository root serves the dashboard on http://localhost:5173.

## Docker

- **Build context:** `fe-projects/ghost-dashboard`
- **Build args:** `VITE_DASHBOARD_BASE` (default `/`), `VITE_API_BASE_URL` (empty means nginx proxies `/api` and `/ws`), `VITE_GIS_DASHBOARD_ENDPOINTS`.

## Resetting stored selection

```js
localStorage.removeItem('gis.endpointSelected');
localStorage.removeItem('gis.adminKeys');
location.reload();
```

## VAD assets

`npm run sync-vad-assets` copies Silero VAD and ONNX Runtime WASM into `.vad-assets/` before dev/build (see `vite-plugin-vad-assets.ts`).
