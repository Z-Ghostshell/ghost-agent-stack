/**
 * API origin without trailing slash. Empty = same origin (Vite dev proxy → Ghost at `LOCAL_GHOST_SERVER_URL`).
 * Set `VITE_API_BASE_URL` only when the browser must call Ghost on an absolute URL (e.g. static build without proxy).
 */
export function getApiBase(): string {
  const raw = import.meta.env.VITE_API_BASE_URL as string | undefined
  if (raw == null || raw === '') return ''
  return raw.replace(/\/$/, '')
}

declare global {
  interface Window {
    __GIS_DASHBOARD__?: { adminKey?: string }
  }
}

/**
 * Optional shared secret for Ghost `GIS_ADMIN_API_KEY` (header `X-Admin-Key`).
 * Build-time: `LOCAL_GHOST_SERVER_ADMIN_KEY` (same as ghostctl CLI); fallbacks `VITE_GIS_ADMIN_KEY`.
 * Runtime: `window.__GIS_DASHBOARD__.adminKey` (preferred for prod).
 */
export function getGisAdminKey(): string | undefined {
  const fromWindow = typeof window !== 'undefined' ? window.__GIS_DASHBOARD__?.adminKey : undefined
  if (fromWindow && String(fromWindow).trim() !== '') return String(fromWindow).trim()
  const fromEnv = (import.meta.env.LOCAL_GHOST_SERVER_ADMIN_KEY ||
    import.meta.env.VITE_GIS_ADMIN_KEY) as string | undefined
  if (fromEnv && fromEnv.trim() !== '') return fromEnv.trim()
  return undefined
}

export function getApiDisplayLabel(): string {
  const b = getApiBase()
  return b === '' ? 'same-origin (/api → proxy)' : b
}
