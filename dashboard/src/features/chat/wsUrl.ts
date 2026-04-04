import { getApiBase } from '../../config'

/** HTTP origin for Ghost (Vite dev = current origin when env base is empty). */
export function getHttpBaseForWs(): string {
  const b = getApiBase()
  if (b) return b
  if (typeof window !== 'undefined') return window.location.origin
  return ''
}

/** Build `ws://` / `wss://` URL for `GET /ws/agents/{id}` (optional `token` query). */
export function buildAgentWsUrl(httpBase: string, agentId: string, token: string | null): string {
  const base = httpBase.replace(/\/$/, '')
  const u = new URL(`${base}/ws/agents/${encodeURIComponent(agentId)}`)
  u.protocol = u.protocol === 'https:' ? 'wss:' : 'ws:'
  if (token) u.searchParams.set('token', token)
  return u.toString()
}

/** Build `ws://` / `wss://` URL for `GET /ws/channels/{name}` (read-only channel stream). */
export function buildChannelWsUrl(httpBase: string, channelName: string): string {
  const base = httpBase.replace(/\/$/, '')
  const u = new URL(`${base}/ws/channels/${encodeURIComponent(channelName)}`)
  u.protocol = u.protocol === 'https:' ? 'wss:' : 'ws:'
  return u.toString()
}
