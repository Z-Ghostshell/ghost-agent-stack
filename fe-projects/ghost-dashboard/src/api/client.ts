import { getApiBase, getGisAdminKey } from "../config";
import { clearCurrentAdminKey } from "../features/endpoint/endpointStore";

const TOKEN_KEY = "gis_dashboard_access_token";

/** Default timeout so the UI never spins forever when Ghost/Vite proxy is down or hung. */
const DEFAULT_FETCH_TIMEOUT_MS = 30_000;

function timeoutSignal(
  userSignal: AbortSignal | undefined | null,
): AbortSignal | undefined {
  if (userSignal) return userSignal;
  if (
    typeof AbortSignal !== "undefined" &&
    typeof AbortSignal.timeout === "function"
  ) {
    return AbortSignal.timeout(DEFAULT_FETCH_TIMEOUT_MS);
  }
  return undefined;
}

function fetchErrorMessage(err: unknown): string {
  if (!(err instanceof Error)) return "Network error";
  if (err.name === "AbortError") {
    return "Request timed out — is GitS (Ghost) running and reachable?";
  }
  return err.message;
}

export function getStoredAccessToken(): string | null {
  return localStorage.getItem(TOKEN_KEY);
}

export function setStoredAccessToken(token: string | null): void {
  if (token) localStorage.setItem(TOKEN_KEY, token);
  else localStorage.removeItem(TOKEN_KEY);
}

function buildUrl(path: string): string {
  if (path.startsWith("http://") || path.startsWith("https://")) return path;
  const base = getApiBase();
  if (!path.startsWith("/")) return `${base}/${path}`;
  return base ? `${base}${path}` : path;
}

/** Low-level fetch: `X-Admin-Key` when configured (Ghost direct); else optional Bearer (legacy). */
export async function apiFetch(
  path: string,
  init: RequestInit = {},
): Promise<Response> {
  const headers = new Headers(init.headers);
  if (
    !headers.has("Content-Type") &&
    init.body != null &&
    typeof init.body === "string"
  ) {
    headers.set("Content-Type", "application/json");
  }
  const adminKey = getGisAdminKey();
  if (adminKey) {
    headers.set("X-Admin-Key", adminKey);
  } else {
    const token = getStoredAccessToken();
    if (token && !headers.has("Authorization")) {
      headers.set("Authorization", `Bearer ${token}`);
    }
  }
  // #region agent log
  try {
    const w =
      typeof window !== "undefined"
        ? (window.__GIS_DASHBOARD__ as
            { adminKey?: string; endpoints?: unknown } | undefined)
        : undefined;
    fetch("http://127.0.0.1:7853/ingest/039ee43b-11f5-4a7e-8a4a-0804317d266d", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Debug-Session-Id": "61cb28",
      },
      body: JSON.stringify({
        sessionId: "61cb28",
        hypothesisId: "H1H2H3H5",
        location: "client.ts:apiFetch",
        message: "admin key decision before fetch",
        data: {
          path,
          apiBase: getApiBase(),
          hasAdminKey: !!adminKey,
          adminKeyLen: adminKey ? adminKey.length : 0,
          sentXAdminKey: headers.has("X-Admin-Key"),
          windowAdminKeyPresent: !!(w && w.adminKey),
          windowEndpoints: w
            ? Array.isArray(w.endpoints)
              ? w.endpoints.length
              : typeof w.endpoints
            : "no-window-config",
        },
        timestamp: Date.now(),
      }),
    }).catch(() => {});
  } catch {
    /* ignore */
  }
  // #endregion
  const signal = timeoutSignal(init.signal);
  const res = await fetch(buildUrl(path), { ...init, headers, signal });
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
        hypothesisId: "H1H2H3H5",
        location: "client.ts:apiFetch:response",
        message: "response status",
        data: {
          path,
          status: res.status,
          sentXAdminKey: headers.has("X-Admin-Key"),
        },
        timestamp: Date.now(),
      }),
    }).catch(() => {});
  } catch {
    /* ignore */
  }
  // #endregion
  // 401/403 from the current endpoint means the stored admin key is wrong/expired — drop it
  // so the picker reopens for re-entry. Only act when we actually sent X-Admin-Key (otherwise
  // a legitimate 401 from an unauth'd path would nuke the key).
  if (
    (res.status === 401 || res.status === 403) &&
    headers.has("X-Admin-Key")
  ) {
    clearCurrentAdminKey();
  }
  return res;
}

export async function apiGetJson<T>(path: string): Promise<T> {
  const res = await apiFetch(path, { method: "GET" });
  if (!res.ok) {
    const text = await res.text();
    throw new Error(
      `${res.status} ${res.statusText}${text ? `: ${text.slice(0, 200)}` : ""}`,
    );
  }
  return res.json() as Promise<T>;
}

export async function apiPostJson<T>(path: string, body?: unknown): Promise<T> {
  const res = await apiFetch(path, {
    method: "POST",
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  if (!res.ok) {
    const text = await res.text();
    throw new Error(
      `${res.status} ${res.statusText}${text ? `: ${text.slice(0, 200)}` : ""}`,
    );
  }
  return res.json() as Promise<T>;
}

/** Envelope for admin JSON responses (`success`, optional `data` / `error`). */
export interface ApiResponse<T> {
  success: boolean;
  data?: T;
  error?: string;
}

function errorDetail(data: unknown): string {
  if (data && typeof data === "object") {
    const d = data as { detail?: unknown; error?: unknown };
    if (typeof d.detail === "string") return d.detail;
    if (typeof d.error === "string") return d.error;
  }
  return "Request failed";
}

async function parseBody(res: Response): Promise<unknown> {
  const text = await res.text();
  if (!text) return null;
  try {
    return JSON.parse(text) as unknown;
  } catch {
    return null;
  }
}

export async function apiGetText(
  endpoint: string,
): Promise<ApiResponse<string>> {
  try {
    const res = await apiFetch(endpoint, { method: "GET" });
    const text = await res.text();
    if (!res.ok) {
      let parsed: unknown = null;
      try {
        parsed = text ? (JSON.parse(text) as unknown) : null;
      } catch {
        parsed = null;
      }
      return {
        success: false,
        error: errorDetail(parsed ?? { error: text.slice(0, 200) }),
      };
    }
    return { success: true, data: text };
  } catch (err) {
    return {
      success: false,
      error: fetchErrorMessage(err),
    };
  }
}

export async function apiPost<T>(
  endpoint: string,
  body?: unknown,
): Promise<ApiResponse<T>> {
  try {
    const res = await apiFetch(endpoint, {
      method: "POST",
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
    const data = await parseBody(res);
    if (!res.ok) {
      return { success: false, error: errorDetail(data) };
    }
    return { success: true, data: data as T };
  } catch (err) {
    return {
      success: false,
      error: fetchErrorMessage(err),
    };
  }
}

export async function apiPatch<T>(
  endpoint: string,
  body?: unknown,
): Promise<ApiResponse<T>> {
  try {
    const res = await apiFetch(endpoint, {
      method: "PATCH",
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
    const data = await parseBody(res);
    if (!res.ok) {
      return { success: false, error: errorDetail(data) };
    }
    return { success: true, data: data as T };
  } catch (err) {
    return {
      success: false,
      error: fetchErrorMessage(err),
    };
  }
}

export async function apiPut<T>(
  endpoint: string,
  body?: unknown,
): Promise<ApiResponse<T>> {
  try {
    const res = await apiFetch(endpoint, {
      method: "PUT",
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
    const data = await parseBody(res);
    if (!res.ok) {
      return { success: false, error: errorDetail(data) };
    }
    return { success: true, data: data as T };
  } catch (err) {
    return {
      success: false,
      error: fetchErrorMessage(err),
    };
  }
}

export async function apiGet<T>(endpoint: string): Promise<ApiResponse<T>> {
  try {
    const res = await apiFetch(endpoint, { method: "GET" });
    const data = await parseBody(res);
    if (!res.ok) {
      return { success: false, error: errorDetail(data) };
    }
    return { success: true, data: data as T };
  } catch (err) {
    return {
      success: false,
      error: fetchErrorMessage(err),
    };
  }
}

export async function apiDelete<T>(endpoint: string): Promise<ApiResponse<T>> {
  try {
    const res = await apiFetch(endpoint, { method: "DELETE" });
    const data = await parseBody(res);
    if (!res.ok) {
      return { success: false, error: errorDetail(data) };
    }
    return { success: true, data: (data ?? undefined) as T | undefined };
  } catch (err) {
    return {
      success: false,
      error: fetchErrorMessage(err),
    };
  }
}

/** Convenience object for admin screens (`get`, `post`, `patch`, `delete`). */
export const api = {
  get: apiGet,
  delete: apiDelete,
  post: apiPost,
  patch: apiPatch,
  put: apiPut,
};
