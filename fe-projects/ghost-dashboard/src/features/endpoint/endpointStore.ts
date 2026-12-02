/**
 * Module-level store for the selected endpoint + per-endpoint admin keys.
 *
 * Lives outside React so non-component callers (`src/api/client.ts`, `wsUrl.ts`,
 * `src/config.ts`) can read the current selection synchronously without prop drilling
 * a context through every fetch helper. Persists to `localStorage`.
 *
 * State shape:
 *   { selectedId, adminKeys: { [endpointId]: key }, endpoints }
 *
 * Subscribe / snapshot are React-19 / `useSyncExternalStore`-friendly.
 */

import {
  getLegacyAdminKey,
  loadEndpoints,
  type EndpointDef,
} from "./endpointConfig";

const LS_SELECTED = "gis.endpointSelected";
const LS_KEYS = "gis.adminKeys";

export interface EndpointState {
  endpoints: EndpointDef[];
  selectedId: string | null;
  adminKeys: Record<string, string>;
}

type Listener = () => void;

const listeners = new Set<Listener>();

function readSelectedFromLs(): string | null {
  try {
    const v = localStorage.getItem(LS_SELECTED);
    return v && v.trim() ? v : null;
  } catch {
    return null;
  }
}

function readKeysFromLs(): Record<string, string> {
  try {
    const raw = localStorage.getItem(LS_KEYS);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object") return {};
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (typeof v === "string" && v.trim()) out[k] = v;
    }
    return out;
  } catch {
    return {};
  }
}

function writeSelected(id: string | null): void {
  try {
    if (id) localStorage.setItem(LS_SELECTED, id);
    else localStorage.removeItem(LS_SELECTED);
  } catch {
    /* localStorage may be unavailable; in-memory state still updates. */
  }
}

function writeKeys(keys: Record<string, string>): void {
  try {
    localStorage.setItem(LS_KEYS, JSON.stringify(keys));
  } catch {
    /* ignore */
  }
}

/**
 * Read `?env=<id>` from the current URL. Lets us deep-link straight into a specific
 * endpoint (e.g. `https://ghost-dashboard.example.com/?env=staging`). When the
 * id is in the catalog the URL wins over the localStorage selection; after consumption
 * we persist it so subsequent loads without the query param still go to the same place
 * (and we strip the param from the address bar so refresh doesn't pin it forever).
 */
function readEnvFromQuery(): string | null {
  if (typeof window === "undefined") return null;
  try {
    const v = new URLSearchParams(window.location.search).get("env");
    return v && v.trim() ? v.trim() : null;
  } catch {
    return null;
  }
}

function stripEnvFromQuery(): void {
  if (typeof window === "undefined") return;
  try {
    const url = new URL(window.location.href);
    if (!url.searchParams.has("env")) return;
    url.searchParams.delete("env");
    const next = url.pathname + (url.search ? url.search : "") + url.hash;
    window.history.replaceState({}, "", next);
  } catch {
    /* history API unavailable; not fatal */
  }
}

function pickInitialSelection(
  endpoints: EndpointDef[],
  fromLs: string | null,
): string | null {
  const fromQuery = readEnvFromQuery();
  if (fromQuery && endpoints.some((e) => e.id === fromQuery)) {
    stripEnvFromQuery();
    if (fromQuery !== fromLs) writeSelected(fromQuery);
    return fromQuery;
  }
  return fromLs;
}

const initialEndpoints = loadEndpoints();
let state: EndpointState = {
  endpoints: initialEndpoints,
  selectedId: pickInitialSelection(initialEndpoints, readSelectedFromLs()),
  adminKeys: readKeysFromLs(),
};

function emit(): void {
  for (const l of listeners) l();
}

function setState(next: EndpointState): void {
  state = next;
  emit();
}

export function subscribe(listener: Listener): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function getSnapshot(): EndpointState {
  return state;
}

/** Selected endpoint def, or `null` when nothing is selected / id no longer in catalog. */
export function getSelectedEndpoint(): EndpointDef | null {
  if (!state.selectedId) return null;
  return state.endpoints.find((e) => e.id === state.selectedId) ?? null;
}

/**
 * Returns the api base URL string used by `getApiBase()`:
 * - `""` for same-origin endpoints
 * - the absolute URL for cross-origin endpoints
 * - `""` (safe default) when nothing is selected yet
 */
export function getSelectedApiBase(): string {
  return getSelectedEndpoint()?.apiBaseUrl ?? "";
}

/** Admin key for a specific endpoint id (or for the current selection if no id given). */
export function getAdminKey(id?: string): string | undefined {
  const key = id ?? state.selectedId;
  // #region agent log
  try {
    fetch("http://127.0.0.1:7853/ingest/039ee43b-11f5-4a7e-8a4a-0804317d266d", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Debug-Session-Id": "61cb28",
      },
      body: JSON.stringify({
        sessionId: "61cb28",
        hypothesisId: "H1H2",
        location: "endpointStore.ts:getAdminKey",
        message: "resolve admin key",
        data: {
          requestedId: id ?? null,
          selectedId: state.selectedId,
          resolvedKey: key ?? null,
          catalogLen: state.endpoints.length,
          storedPresent: !!(key && state.adminKeys[key]),
          legacyPresent: !!getLegacyAdminKey(),
          willReturnEarly: !key,
        },
        timestamp: Date.now(),
      }),
    }).catch(() => {});
  } catch {
    /* ignore */
  }
  // #endregion
  if (key) {
    const stored = state.adminKeys[key];
    if (stored && stored.trim()) return stored;
  }
  // Legacy single-endpoint deployments inject one key on window; use it as a fallback so the
  // user doesn't have to retype on the first session after the multi-endpoint upgrade. This
  // also covers the empty-catalog case (no endpoint is ever selected) where `key` is null.
  return getLegacyAdminKey();
}

export function setSelectedId(id: string | null): void {
  if (id === state.selectedId) return;
  writeSelected(id);
  setState({ ...state, selectedId: id });
}

export function setAdminKey(id: string, key: string | null): void {
  const next = { ...state.adminKeys };
  if (key && key.trim()) next[id] = key.trim();
  else delete next[id];
  writeKeys(next);
  setState({ ...state, adminKeys: next });
}

/** True when an endpoint is selected AND we have a key for it (or there's a legacy key). */
export function isReady(): boolean {
  const ep = getSelectedEndpoint();
  if (!ep) return false;
  return !!getAdminKey(ep.id);
}

/**
 * Called by `apiFetch` on a 401/403 from the current endpoint: clear the stored key
 * (forces the picker to reopen) but keep `selectedId` so the user lands back on the
 * key-entry step for the same endpoint.
 */
export function clearCurrentAdminKey(): void {
  if (!state.selectedId) return;
  if (!state.adminKeys[state.selectedId]) return;
  setAdminKey(state.selectedId, null);
}

/**
 * Re-read the endpoint catalog (e.g. after a hot reload or runtime config change).
 * If the previously selected id is no longer present, clear the selection.
 */
export function reloadEndpoints(): void {
  const endpoints = loadEndpoints();
  const stillExists = state.selectedId
    ? endpoints.some((e) => e.id === state.selectedId)
    : false;
  setState({
    endpoints,
    selectedId: stillExists ? state.selectedId : null,
    adminKeys: state.adminKeys,
  });
}
