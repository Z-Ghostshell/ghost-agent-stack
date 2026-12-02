import {
  getAdminKey,
  getSelectedApiBase,
  getSelectedEndpoint,
} from "./features/endpoint/endpointStore";

/**
 * API path prefix without trailing slash. Empty = same-origin `/api` (Vite proxy or dashboard nginx → Ghost).
 *
 * In the multi-endpoint world the base comes from the user-selected endpoint stored in
 * `endpointStore`. Build-time `VITE_API_BASE_URL` is still honoured as a fallback so
 * the legacy single-endpoint deployments (where the dashboard ships embedded in the same
 * pod as Ghost) keep working without a picker.
 */
export function getApiBase(): string {
  const selected = getSelectedApiBase();
  if (selected !== "") return selected;
  // Selected endpoint is same-origin OR nothing selected yet → fall back to the build-time hint.
  const raw = import.meta.env.VITE_API_BASE_URL as string | undefined;
  if (raw == null || raw === "") return "";
  return raw.replace(/\/$/, "");
}

/**
 * Shared secret for Ghost `GIS_ADMIN_API_KEY` (header `X-Admin-Key`).
 * Read order:
 *   1. Per-endpoint key entered through the picker and stored in `localStorage`
 *      (or the legacy `window.__GIS_DASHBOARD__.adminKey` fallback when no per-endpoint
 *      key is set — see `endpointStore.getAdminKey`).
 *   2. Build-time `LOCAL_GHOST_SERVER_ADMIN_KEY` / `VITE_GIS_ADMIN_KEY` for dev.
 */
export function getGisAdminKey(): string | undefined {
  const stored = getAdminKey();
  if (stored) return stored;
  const fromEnv = (import.meta.env.LOCAL_GHOST_SERVER_ADMIN_KEY ||
    import.meta.env.VITE_GIS_ADMIN_KEY) as string | undefined;
  if (fromEnv && fromEnv.trim() !== "") return fromEnv.trim();
  return undefined;
}

/** Human label for the active endpoint shown in the sidebar switcher. */
export function getApiDisplayLabel(): string {
  const ep = getSelectedEndpoint();
  if (ep) return ep.label;
  const b = getApiBase();
  return b === "" ? "same-origin (/api → proxy)" : b;
}
