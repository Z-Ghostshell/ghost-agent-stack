/** Ghost (Go) HTTP paths used by the dashboard — relative to `VITE_API_BASE_URL` or same-origin proxy (→ `LOCAL_GHOST_SERVER_URL` in dev). */

export const ghostPaths = {
  /** GitS session token for WebSocket chat (`POST` body `{ agent_id }`). */
  sessions: () => `/api/sessions`,

  tasks: (limit: number, offset: number) =>
    `/api/tasks?limit=${encodeURIComponent(String(limit))}&offset=${encodeURIComponent(String(offset))}`,
  taskTemplate: (name: string) =>
    `/api/tasks/templates/${encodeURIComponent(name)}`,
  taskCancel: (id: string) => `/api/tasks/${encodeURIComponent(id)}`,

  agents: () => `/api/agents`,
  agentAction: (id: string, action: "start" | "stop" | "idle") =>
    `/api/agents/${encodeURIComponent(id)}/${action}`,

  events: (limit: number) =>
    `/api/events?limit=${encodeURIComponent(String(limit))}`,

  reportTokenUsage: () => `/api/report/token_usage`,
  reportTokenReset: () => `/api/report/token_usage/reset`,
  reportToolUsage: () => `/api/report/tool_usage`,
  reportToolReset: () => `/api/report/tool_usage/reset`,

  knowledge: (query?: { team_id?: string; world_id?: string }) => {
    const q = new URLSearchParams();
    if (query?.team_id) q.set("team_id", query.team_id);
    if (query?.world_id) q.set("world_id", query.world_id);
    const s = q.toString();
    return s ? `/api/knowledge?${s}` : `/api/knowledge`;
  },
  knowledgeDetail: (id: string) => `/api/knowledge/${encodeURIComponent(id)}`,

  skillsCatalog: () => `/api/skills/catalog`,
  skillCatalogDetail: (name: string) =>
    `/api/skills/catalog/${encodeURIComponent(name)}`,

  /** JSON array of `{ name, description }` for tools registered on the agent. */
  agentTools: (id: string) => `/api/agents/${encodeURIComponent(id)}/tools`,
  agentEnv: (id: string) => `/api/agents/${encodeURIComponent(id)}/env`,
  agentSecrets: (id: string) => `/api/agents/${encodeURIComponent(id)}/secrets`,

  /** Scoped devtools secrets (admin key + `SESSION_SECRET` / PG). */
  devtoolsSecrets: () => `/api/secrets`,
  devtoolsSecret: (id: string) => `/api/secrets/${encodeURIComponent(id)}`,
  agentWorkspaceRepos: (id: string) =>
    `/api/agents/${encodeURIComponent(id)}/workspace/repos`,
  agentWorkspaceRepoAction: (id: string, name: string, action: string) =>
    `/api/agents/${encodeURIComponent(id)}/workspace/repos/${encodeURIComponent(name)}/${encodeURIComponent(action)}`,

  /** Plain-text briefing sections for the agent. */
  agentBriefing: (id: string) =>
    `/api/agents/${encodeURIComponent(id)}/briefing`,
  /** Expanded config.md (markdown) for the agent. */
  agentConfig: (id: string) => `/api/agents/${encodeURIComponent(id)}/config`,
  /** Per-agent deep action-env / runtime debug (GET/PUT JSON). */
  agentRuntimeDebug: (id: string) =>
    `/api/agents/${encodeURIComponent(id)}/runtime-debug`,
  /** Ephemeral LLM provider/model override (GET/PATCH/DELETE). */
  agentModel: (id: string) => `/api/agents/${encodeURIComponent(id)}/model`,
  /** In-memory global LLM patch for all agents (GET/PATCH/DELETE). Per-agent override wins. */
  globalModel: () => `/api/model/global`,
  toolsBrief: (id: string) =>
    `/api/agents/${encodeURIComponent(id)}/tools/brief`,
  skillsBrief: (id: string) =>
    `/api/skills/agent/${encodeURIComponent(id)}/brief`,
  knowledgeBrief: (id: string) =>
    `/api/knowledge/brief/${encodeURIComponent(id)}`,
  tasksBrief: (id: string) => `/api/tasks/brief/${encodeURIComponent(id)}`,
  memoryBrief: (id: string) => `/api/memory/${encodeURIComponent(id)}/brief`,

  promptsList: (
    limit: number,
    agentId?: string,
    llmKind?: string,
    llmOutcome?: string,
    date?: string,
    dateFrom?: string,
    dateTo?: string,
    category?: "llm" | "cursor-cli" | "",
    preciseTotal?: boolean,
  ) => {
    const q = new URLSearchParams();
    q.set("limit", String(limit));
    if (category === "cursor-cli") {
      q.set("category", "cursor-cli");
    }
    if (agentId != null && agentId !== "") {
      q.set("agent_id", agentId);
    }
    if (llmKind != null && llmKind !== "" && llmKind !== "all") {
      q.set("llm_kind", llmKind);
    }
    if (llmOutcome != null && llmOutcome !== "" && llmOutcome !== "all") {
      q.set("llm_outcome", llmOutcome);
    }
    if (date != null && date !== "") {
      q.set("date", date);
    }
    if (dateFrom != null && dateFrom !== "") {
      q.set("date_from", dateFrom);
    }
    if (dateTo != null && dateTo !== "") {
      q.set("date_to", dateTo);
    }
    if (preciseTotal) q.set("precise_total", "1");
    return `/api/admin/prompts?${q.toString()}`;
  },
  /** `relPath` uses `/` separators (as returned by the list API). */
  promptFile: (relPath: string) =>
    `/api/admin/prompts/${relPath
      .split("/")
      .filter(Boolean)
      .map((s) => encodeURIComponent(s))
      .join("/")}`,

  /** List action-env bundle metadata (on-disk, manifest-based). Admin API. */
  actionEnvList: (limit?: number, agentId?: string) => {
    const q = new URLSearchParams();
    if (limit != null && limit >= 1)
      q.set("limit", String(Math.min(500, limit)));
    if (agentId && agentId !== "") q.set("agent_id", agentId);
    const s = q.toString();
    return s ? `/api/admin/action-env?${s}` : "/api/admin/action-env";
  },
  /** Per-bundle file listing (relative paths and sizes; no file bodies). */
  actionEnvAssets: (agentId: string, runId: string) =>
    `/api/admin/action-env/${encodeURIComponent(agentId)}/${encodeURIComponent(runId)}/assets`,

  adminResetKnowledge: () => `/api/admin/reset/knowledge`,
  adminResetTasks: () => `/api/admin/reset/tasks`,
  adminResetAgents: () => `/api/admin/reset/agents`,
  adminResetMemory: () => `/api/admin/reset/memory`,

  adminSecretsReencrypt: () => `/api/admin/secrets/reencrypt`,

  worldsConfigs: () => `/api/admin/worlds/configs`,
  worldsStatus: () => `/api/admin/worlds/status`,
  worldsLoad: () => `/api/admin/worlds/load`,
  worldsUnload: () => `/api/admin/worlds/unload`,

  channels: () => `/api/channels`,
};

export function unwrapKnowledgeList(data: unknown): Record<string, unknown>[] {
  if (Array.isArray(data)) return data as Record<string, unknown>[];
  if (data && typeof data === "object" && "knowledge" in data) {
    const k = (data as { knowledge?: unknown }).knowledge;
    if (Array.isArray(k)) return k as Record<string, unknown>[];
  }
  return [];
}

export function unwrapAgentsList(data: unknown): Record<string, unknown>[] {
  if (Array.isArray(data)) return data as Record<string, unknown>[];
  if (data && typeof data === "object" && "agents" in data) {
    const a = (data as { agents?: unknown }).agents;
    if (Array.isArray(a)) return a as Record<string, unknown>[];
  }
  return [];
}

export function unwrapSkillsCatalog(
  data: unknown,
): { name: string; description: string }[] {
  if (Array.isArray(data))
    return data as { name: string; description: string }[];
  if (data && typeof data === "object" && "skills" in data) {
    const s = (data as { skills?: unknown }).skills;
    if (Array.isArray(s)) return s as { name: string; description: string }[];
  }
  return [];
}
