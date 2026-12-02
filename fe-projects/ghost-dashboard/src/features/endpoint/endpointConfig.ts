/**
 * Endpoint catalog: where to point the dashboard at.
 *
 * Two sources are merged at boot:
 *   1. Build-time: `VITE_GIS_DASHBOARD_ENDPOINTS` JSON array baked into the bundle. Populated by
 *      `configs/dashboard/print_ghost_dashboard_env.rb` for local `make frontend-dev`. The CI
 *      image build passes this EMPTY, so deployed images have no build-time defaults.
 *   2. Runtime: `window.__GIS_DASHBOARD__.endpoints` written by `docker-entrypoint-dashboard.sh`
 *      from `GIS_DASHBOARD_ENDPOINTS_JSON` on the deployment. Runtime wins on `id` collision and,
 *      since the deployed build-time set is empty, is the authoritative catalog per cluster.
 */

export interface EndpointDef {
  /** Stable identifier used as the localStorage key and the runtime override key. */
  id: string;
  /** Human label rendered in the picker dropdown. */
  label: string;
  /**
   * API base prefix without trailing slash. `""` means same-origin (Vite proxy / nginx).
   * Absolute URLs (`https://app.example.com/ghost`) make the dashboard cross-origin.
   */
  apiBaseUrl: string;
  /** Optional WS origin override; defaults to `apiBaseUrl` (or `window.location.origin` if empty). */
  wsBaseUrl?: string;
}

declare global {
  interface Window {
    __GIS_DASHBOARD__?: {
      adminKey?: string;
      endpoints?: unknown;
    };
  }
}

function parseEndpointsJson(raw: unknown): EndpointDef[] {
  let parsed: unknown = raw;
  if (typeof raw === "string") {
    const trimmed = raw.trim();
    if (!trimmed) return [];
    try {
      parsed = JSON.parse(trimmed);
    } catch {
      return [];
    }
  }
  if (!Array.isArray(parsed)) return [];
  const out: EndpointDef[] = [];
  for (const item of parsed) {
    if (!item || typeof item !== "object") continue;
    const o = item as Record<string, unknown>;
    const id = typeof o.id === "string" ? o.id.trim() : "";
    const label = typeof o.label === "string" ? o.label.trim() : "";
    const apiBaseUrl =
      typeof o.apiBaseUrl === "string" ? o.apiBaseUrl.replace(/\/$/, "") : null;
    if (!id || !label || apiBaseUrl == null) continue;
    const ws =
      typeof o.wsBaseUrl === "string" && o.wsBaseUrl.trim()
        ? o.wsBaseUrl.replace(/\/$/, "")
        : undefined;
    out.push({ id, label, apiBaseUrl, ...(ws ? { wsBaseUrl: ws } : {}) });
  }
  return out;
}

/** Build-time defaults (frozen at bundle time). */
function buildTimeEndpoints(): EndpointDef[] {
  return parseEndpointsJson(import.meta.env.VITE_GIS_DASHBOARD_ENDPOINTS);
}

/** Runtime overrides injected by docker-entrypoint-dashboard.sh. */
function runtimeEndpoints(): EndpointDef[] {
  if (typeof window === "undefined") return [];
  return parseEndpointsJson(window.__GIS_DASHBOARD__?.endpoints);
}

/** Merge build-time defaults with runtime overrides; runtime wins on id collision. */
export function loadEndpoints(): EndpointDef[] {
  const byId = new Map<string, EndpointDef>();
  for (const ep of buildTimeEndpoints()) byId.set(ep.id, ep);
  for (const ep of runtimeEndpoints()) byId.set(ep.id, ep);
  return Array.from(byId.values());
}

/**
 * Legacy single-endpoint deployments still inject `window.__GIS_DASHBOARD__.adminKey`
 * (one key shared with an embedded sidecar dashboard). When set and the catalog has
 * exactly one endpoint, the picker auto-selects it and uses this key without prompting.
 */
export function getLegacyAdminKey(): string | undefined {
  if (typeof window === "undefined") return undefined;
  const k = window.__GIS_DASHBOARD__?.adminKey;
  if (typeof k === "string" && k.trim() !== "") return k.trim();
  return undefined;
}
