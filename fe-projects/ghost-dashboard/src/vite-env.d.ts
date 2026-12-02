/// <reference types="vite/client" />

// gis/.env (envPrefix `LOCAL_` + `VITE_` in vite.config.ts); align with ghostctl `LOCAL_GHOST_*`.
interface ImportMetaEnv {
  readonly LOCAL_GHOST_SERVER_URL?: string;
  readonly LOCAL_GHOST_SERVER_ADMIN_KEY?: string;
  readonly VITE_API_BASE_URL?: string;
  readonly VITE_DASHBOARD_BASE?: string;
  readonly VITE_DEV_PROXY_TARGET?: string;
  readonly VITE_GIS_ADMIN_KEY?: string;
  // JSON array of `{id,label,apiBaseUrl,wsBaseUrl?}` — see configs/dashboard/print_ghost_dashboard_env.rb.
  // Build-time default for the in-UI endpoint picker; runtime `window.__GIS_DASHBOARD__.endpoints` overrides per id.
  readonly VITE_GIS_DASHBOARD_ENDPOINTS?: string;
}
