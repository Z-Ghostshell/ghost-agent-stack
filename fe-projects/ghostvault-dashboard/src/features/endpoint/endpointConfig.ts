/**
 * Endpoint catalog: which gvsvd instance the dashboard should talk to.
 *
 * Two sources are merged at boot:
 *   1. Build-time: `VITE_GHOSTVAULT_DASHBOARD_ENDPOINTS` JSON array baked into the bundle by
 *      `configs/dashboard/print_ghostvault_dashboard_env.rb` (dev) or by the docker build
 *      (CI passes the same env as a build-arg).
 *   2. Runtime: `window.__GHOSTVAULT_DASHBOARD__.endpoints` written by the deployment entrypoint
 *      from `GHOSTVAULT_DASHBOARD_ENDPOINTS_JSON`. Runtime wins on `id` collision so operators
 *      can override one image per cluster.
 */

export interface EndpointDef {
  /** Stable identifier used as the localStorage key and the runtime override key. */
  id: string;
  /** Human label rendered in the picker dropdown. */
  label: string;
  /**
   * API base prefix without trailing slash. `""` means same-origin (Vite proxy / nginx).
   * Absolute URLs (`https://app.example.com/ghostvault`) make the dashboard cross-origin and
   * require gvsvd CORS to permit this dashboard origin.
   */
  apiBaseUrl: string;
  /** Optional WS origin override; defaults to `apiBaseUrl` (or `window.location.origin` if empty). */
  wsBaseUrl?: string;
}

declare global {
  interface Window {
    __GHOSTVAULT_DASHBOARD__?: {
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

function buildTimeEndpoints(): EndpointDef[] {
  return parseEndpointsJson(
    import.meta.env.VITE_GHOSTVAULT_DASHBOARD_ENDPOINTS,
  );
}

function runtimeEndpoints(): EndpointDef[] {
  if (typeof window === "undefined") return [];
  return parseEndpointsJson(window.__GHOSTVAULT_DASHBOARD__?.endpoints);
}

/** Merge build-time defaults with runtime overrides; runtime wins on id collision. */
export function loadEndpoints(): EndpointDef[] {
  const byId = new Map<string, EndpointDef>();
  for (const ep of buildTimeEndpoints()) byId.set(ep.id, ep);
  for (const ep of runtimeEndpoints()) byId.set(ep.id, ep);
  return Array.from(byId.values());
}
