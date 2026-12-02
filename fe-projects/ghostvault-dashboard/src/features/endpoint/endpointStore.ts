/**
 * Module-level store for the selected gvsvd endpoint.
 *
 * Lives outside React so non-component callers (`src/api/client.ts`, `src/config.ts`) can read
 * the current selection synchronously without prop drilling. Persists to `localStorage`.
 *
 * Bearer / vault_id are still stored globally in `api/client.ts` because each ghostvault session
 * is single-vault; switching endpoint invalidates the bearer, which the SessionGateModal then
 * surfaces as a re-unlock prompt.
 */

import { loadEndpoints, type EndpointDef } from "./endpointConfig";

const LS_SELECTED = "ghostvault.endpointSelected";

export interface EndpointState {
  endpoints: EndpointDef[];
  selectedId: string | null;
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

function writeSelected(id: string | null): void {
  try {
    if (id) localStorage.setItem(LS_SELECTED, id);
    else localStorage.removeItem(LS_SELECTED);
  } catch {
    /* in-memory state still updates */
  }
}

/**
 * Read `?env=<id>` from the URL. Lets us deep-link straight into a specific endpoint
 * (e.g. `https://ghostvault-dashboard.internal/?env=prod`). When the id is in the
 * catalog the URL wins over `localStorage`; afterwards we persist it and strip the param
 * so refresh doesn't pin it forever.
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
  // Auto-select when there's exactly one endpoint and no prior choice — no picker UI needed.
  if (!fromLs && endpoints.length === 1) {
    writeSelected(endpoints[0].id);
    return endpoints[0].id;
  }
  if (fromLs && endpoints.some((e) => e.id === fromLs)) return fromLs;
  return null;
}

const initialEndpoints = loadEndpoints();
let state: EndpointState = {
  endpoints: initialEndpoints,
  selectedId: pickInitialSelection(initialEndpoints, readSelectedFromLs()),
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

export function setSelectedId(id: string | null): void {
  if (id === state.selectedId) return;
  writeSelected(id);
  setState({ ...state, selectedId: id });
}

/** True when the catalog has at least one entry and one is selected. */
export function hasReadyEndpoint(): boolean {
  if (state.endpoints.length === 0) return true; // legacy single-endpoint deploy, no picker needed
  return getSelectedEndpoint() != null;
}
