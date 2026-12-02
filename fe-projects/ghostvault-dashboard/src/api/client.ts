import { getApiBase } from "../config";

const TOKEN_KEY = "ghostvault_dashboard_bearer";
const TENANT_KEY = "ghostvault_dashboard_tenant_id";
const USER_KEY = "ghostvault_dashboard_user_id";
const USER_KEYS_KEY = "ghostvault_dashboard_user_write_keys";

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

export function fetchErrorMessage(err: unknown): string {
  if (!(err instanceof Error)) return "Network error";
  if (err.name === "AbortError") {
    return "Request timed out — is gvsvd running and reachable?";
  }
  return err.message;
}

export function getStoredBearer(): string | null {
  return localStorage.getItem(TOKEN_KEY);
}

export function setStoredBearer(token: string | null): void {
  if (token) localStorage.setItem(TOKEN_KEY, token.trim());
  else localStorage.removeItem(TOKEN_KEY);
  if (typeof window !== "undefined") {
    window.dispatchEvent(new Event("ghostvault-bearer-changed"));
  }
}

export function getStoredTenantId(): string | null {
  return localStorage.getItem(TENANT_KEY);
}

export function setStoredTenantId(id: string | null): void {
  if (id?.trim()) localStorage.setItem(TENANT_KEY, id.trim());
  else localStorage.removeItem(TENANT_KEY);
  if (typeof window !== "undefined") {
    window.dispatchEvent(new Event("ghostvault-tenant-changed"));
  }
}

export function getStoredUserId(): string | null {
  return localStorage.getItem(USER_KEY);
}

export function setStoredUserId(id: string | null): void {
  if (id?.trim()) localStorage.setItem(USER_KEY, id.trim());
  else localStorage.removeItem(USER_KEY);
  if (typeof window !== "undefined") {
    window.dispatchEvent(new Event("ghostvault-user-changed"));
  }
}

type UserKeyCache = Record<string, string>;

export function getCachedUserWriteKey(userId: string): string | null {
  try {
    const raw = localStorage.getItem(USER_KEYS_KEY);
    if (!raw) return null;
    const map = JSON.parse(raw) as UserKeyCache;
    return map[userId] ?? null;
  } catch {
    return null;
  }
}

export function setCachedUserWriteKey(userId: string, apiKey: string): void {
  let map: UserKeyCache = {};
  try {
    const raw = localStorage.getItem(USER_KEYS_KEY);
    if (raw) map = JSON.parse(raw) as UserKeyCache;
  } catch {
    map = {};
  }
  map[userId] = apiKey;
  localStorage.setItem(USER_KEYS_KEY, JSON.stringify(map));
}

function seedFromEnv(): void {
  if (typeof window === "undefined") return;
  if (!localStorage.getItem(TOKEN_KEY)) {
    const admin =
      import.meta.env.VITE_GV_ADMIN_KEY ??
      import.meta.env.VITE_GHOSTVAULT_BEARER_TOKEN;
    if (admin && String(admin).trim() !== "") {
      setStoredBearer(String(admin).trim());
    }
  }
  if (!localStorage.getItem(TENANT_KEY)) {
    const tid = import.meta.env.VITE_GV_TENANT_ID;
    if (tid && String(tid).trim() !== "") {
      setStoredTenantId(String(tid).trim());
    }
  }
}
seedFromEnv();

function buildUrl(path: string): string {
  if (path.startsWith("http://") || path.startsWith("https://")) return path;
  const base = getApiBase();
  if (!path.startsWith("/")) return `${base}/${path}`;
  return base ? `${base}${path}` : path;
}

export async function readProblemDetail(res: Response): Promise<string> {
  const text = await res.text();
  try {
    const j = JSON.parse(text) as { detail?: string; title?: string };
    if (typeof j.detail === "string" && j.detail !== "") return j.detail;
    if (typeof j.title === "string") return j.title;
  } catch {
    // ignore
  }
  return text ? text.slice(0, 300) : res.statusText;
}

/** Fetch with Bearer from localStorage (unless Authorization already set). */
export async function apiFetch(
  path: string,
  init: RequestInit = {},
): Promise<Response> {
  const token = getStoredBearer();
  return apiFetchWithBearer(path, init, token ?? undefined);
}

/** Fetch with an explicit Bearer (admin or per-user write key). */
export async function apiFetchWithBearer(
  path: string,
  init: RequestInit = {},
  bearer?: string,
): Promise<Response> {
  const headers = new Headers(init.headers);
  if (
    !headers.has("Content-Type") &&
    init.body != null &&
    typeof init.body === "string"
  ) {
    headers.set("Content-Type", "application/json");
  }
  if (bearer && !headers.has("Authorization")) {
    headers.set("Authorization", `Bearer ${bearer}`);
  }
  const signal = timeoutSignal(init.signal);
  return fetch(buildUrl(path), { ...init, headers, signal });
}

export async function apiGetJson<T>(path: string): Promise<T> {
  const res = await apiFetch(path, { method: "GET" });
  if (!res.ok) {
    throw new Error(await readProblemDetail(res));
  }
  return res.json() as Promise<T>;
}
