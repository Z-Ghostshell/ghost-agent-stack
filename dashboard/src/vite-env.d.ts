/// <reference types="vite/client" />

// gis/.env (envPrefix `LOCAL_` + `VITE_` in vite.config.ts); align with ghostctl `LOCAL_GHOST_*`.
interface ImportMetaEnv {
  readonly LOCAL_GHOST_SERVER_URL?: string
  readonly LOCAL_GHOST_SERVER_ADMIN_KEY?: string
  readonly VITE_API_BASE_URL?: string
  readonly VITE_DEV_PROXY_TARGET?: string
  readonly VITE_GIS_ADMIN_KEY?: string
}