/// <reference types="vite/client" />

interface ImportMetaEnv {
  readonly VITE_API_BASE_URL?: string;
  readonly VITE_DASHBOARD_BASE?: string;
  readonly VITE_GHOSTVAULT_PROXY_URL?: string;
  /** Cluster admin key (GV_ADMIN_KEY). Dev-only when inlined in bundle. */
  readonly VITE_GV_ADMIN_KEY?: string;
  /** Default tenant UUID when only one tenant or for local dev. */
  readonly VITE_GV_TENANT_ID?: string;
  /** @deprecated Use VITE_GV_ADMIN_KEY — kept for older .env files. */
  readonly VITE_GHOSTVAULT_BEARER_TOKEN?: string;
  /**
   * JSON array of `{id,label,apiBaseUrl,wsBaseUrl?}` for the endpoint picker.
   * Emitted by `configs/dashboard/print_ghostvault_dashboard_env.rb` in dev and baked at build
   * time in CI. Runtime override: `window.__GHOSTVAULT_DASHBOARD__.endpoints`.
   */
  readonly VITE_GHOSTVAULT_DASHBOARD_ENDPOINTS?: string;
}
