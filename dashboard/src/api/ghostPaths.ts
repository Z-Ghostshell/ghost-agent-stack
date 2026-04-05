/** Ghost (Go) HTTP paths used by the dashboard — relative to `VITE_API_BASE_URL` or same-origin proxy (→ `LOCAL_GHOST_SERVER_URL` in dev). */

export const ghostPaths = {
  /** GitS session token for WebSocket chat (`POST` body `{ agent_id }`). */
  sessions: () => `/api/sessions`,

  tasks: (limit: number, offset: number) =>
    `/api/tasks?limit=${encodeURIComponent(String(limit))}&offset=${encodeURIComponent(String(offset))}`,
  taskTemplate: (name: string) => `/api/tasks/templates/${encodeURIComponent(name)}`,
  taskCancel: (id: string) => `/api/tasks/${encodeURIComponent(id)}`,

  agents: () => `/api/agents`,
  agentAction: (id: string, action: 'start' | 'stop' | 'idle') =>
    `/api/agents/${encodeURIComponent(id)}/${action}`,

  events: (limit: number) => `/api/events?limit=${encodeURIComponent(String(limit))}`,

  reportTokenUsage: () => `/api/report/token_usage`,
  reportTokenReset: () => `/api/report/token_usage/reset`,
  reportToolUsage: () => `/api/report/tool_usage`,
  reportToolReset: () => `/api/report/tool_usage/reset`,

  knowledge: (query?: { team_id?: string; world_id?: string }) => {
    const q = new URLSearchParams()
    if (query?.team_id) q.set('team_id', query.team_id)
    if (query?.world_id) q.set('world_id', query.world_id)
    const s = q.toString()
    return s ? `/api/knowledge?${s}` : `/api/knowledge`
  },
  knowledgeDetail: (id: string) => `/api/knowledge/${encodeURIComponent(id)}`,

  skillsCatalog: () => `/api/skills/catalog`,
  skillCatalogDetail: (name: string) => `/api/skills/catalog/${encodeURIComponent(name)}`,

  /** JSON array of `{ name, description }` for tools registered on the agent. */
  agentTools: (id: string) => `/api/agents/${encodeURIComponent(id)}/tools`,
  agentEnv: (id: string) => `/api/agents/${encodeURIComponent(id)}/env`,
  agentSecrets: (id: string) => `/api/agents/${encodeURIComponent(id)}/secrets`,

  /** Scoped devtools secrets (admin key + `SESSION_SECRET` / PG). */
  devtoolsSecrets: () => `/api/secrets`,
  devtoolsSecret: (id: string) => `/api/secrets/${encodeURIComponent(id)}`,
  agentWorkspaceRepos: (id: string) => `/api/agents/${encodeURIComponent(id)}/workspace/repos`,
  agentWorkspaceRepoAction: (id: string, name: string, action: string) =>
    `/api/agents/${encodeURIComponent(id)}/workspace/repos/${encodeURIComponent(name)}/${encodeURIComponent(action)}`,

  /** Plain-text briefing sections for the agent. */
  agentBriefing: (id: string) => `/api/agents/${encodeURIComponent(id)}/briefing`,
  /** Expanded config.md (markdown) for the agent. */
  agentConfig: (id: string) => `/api/agents/${encodeURIComponent(id)}/config`,
  toolsBrief: (id: string) => `/api/agents/${encodeURIComponent(id)}/tools/brief`,
  skillsBrief: (id: string) => `/api/skills/agent/${encodeURIComponent(id)}/brief`,
  knowledgeBrief: (id: string) => `/api/knowledge/brief/${encodeURIComponent(id)}`,
  tasksBrief: (id: string) => `/api/tasks/brief/${encodeURIComponent(id)}`,
  memoryBrief: (id: string) => `/api/memory/${encodeURIComponent(id)}/brief`,

  promptsList: (limit: number) => `/api/admin/prompts?limit=${encodeURIComponent(String(limit))}`,
  /** `relPath` uses `/` separators (as returned by the list API). */
  promptFile: (relPath: string) =>
    `/api/admin/prompts/${relPath
      .split('/')
      .filter(Boolean)
      .map((s) => encodeURIComponent(s))
      .join('/')}`,
  promptsTruncate: (keep: number) =>
    `/api/admin/prompts/truncate?keep=${encodeURIComponent(String(keep))}`,

  adminResetKnowledge: () => `/api/admin/reset/knowledge`,
  adminResetTasks: () => `/api/admin/reset/tasks`,
  adminResetAgents: () => `/api/admin/reset/agents`,
  adminResetMemory: () => `/api/admin/reset/memory`,

  worldsConfigs: () => `/api/admin/worlds/configs`,
  worldsStatus: () => `/api/admin/worlds/status`,
  worldsLoad: () => `/api/admin/worlds/load`,
  worldsUnload: () => `/api/admin/worlds/unload`,

  channels: () => `/api/channels`,
}

export function unwrapKnowledgeList(data: unknown): Record<string, unknown>[] {
  if (Array.isArray(data)) return data as Record<string, unknown>[]
  if (data && typeof data === 'object' && 'knowledge' in data) {
    const k = (data as { knowledge?: unknown }).knowledge
    if (Array.isArray(k)) return k as Record<string, unknown>[]
  }
  return []
}

export function unwrapAgentsList(data: unknown): Record<string, unknown>[] {
  if (Array.isArray(data)) return data as Record<string, unknown>[]
  if (data && typeof data === 'object' && 'agents' in data) {
    const a = (data as { agents?: unknown }).agents
    if (Array.isArray(a)) return a as Record<string, unknown>[]
  }
  return []
}

export function unwrapSkillsCatalog(data: unknown): { name: string; description: string }[] {
  if (Array.isArray(data)) return data as { name: string; description: string }[]
  if (data && typeof data === 'object' && 'skills' in data) {
    const s = (data as { skills?: unknown }).skills
    if (Array.isArray(s)) return s as { name: string; description: string }[]
  }
  return []
}
