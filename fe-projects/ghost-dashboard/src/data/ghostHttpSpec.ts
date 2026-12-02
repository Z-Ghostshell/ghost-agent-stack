/**
 * Ghost (GitS engine) HTTP surface — mirrors `internal/api/server.go` route registration.
 * Update when routes change in the Go server.
 */

export type HttpMethod = "GET" | "POST" | "PUT" | "DELETE";

export type SpecRow = {
  method: HttpMethod | "WS" | "SSE";
  path: string;
  note?: string;
};

export type SpecSection = {
  title: string;
  description?: string;
  rows: SpecRow[];
};

export const ghostHttpSpecIntro = {
  title: "Authentication",
  body: [
    "When `LOCAL_GHOST_SERVER_ADMIN_KEY` or `GIS_ADMIN_API_KEY` is set on Ghost (Ghost prefers `LOCAL_GHOST_SERVER_ADMIN_KEY`; see `cmd/ghost/main.go`), all `/api/*` routes except `OPTIONS` and `POST /api/sessions` require `X-Admin-Key: <key>` or `Authorization: Bearer <key>` (`internal/api/middleware_admin.go`). `GET /healthz` is not admin-gated; paths outside `/api/*` (notably `/ws/*`) are not checked against this key.",
    "Browser dashboards: build-time `LOCAL_GHOST_SERVER_ADMIN_KEY` or `VITE_GIS_ADMIN_KEY`, or runtime `window.__GIS_DASHBOARD__.adminKey` (`dashboard/src/config.ts`).",
  ] as const,
};

export const ghostHttpSpecSections: SpecSection[] = [
  {
    title: "Health",
    rows: [
      {
        method: "GET",
        path: "/healthz",
        note: "Liveness; not admin-gated when admin key is set.",
      },
    ],
  },
  {
    title: "Sessions",
    rows: [
      {
        method: "POST",
        path: "/api/sessions",
        note: "Session token; exempt from admin key when used for auth bootstrap.",
      },
    ],
  },
  {
    title: "Agents",
    rows: [
      { method: "POST", path: "/api/agents", note: "Create agent." },
      { method: "GET", path: "/api/agents", note: "List agents." },
      { method: "GET", path: "/api/agents/{id}", note: "Get agent." },
      { method: "POST", path: "/api/agents/{id}/start" },
      { method: "POST", path: "/api/agents/{id}/stop" },
      { method: "POST", path: "/api/agents/{id}/idle" },
      { method: "POST", path: "/api/agents/{id}/clean" },
      { method: "DELETE", path: "/api/agents/{id}" },
      {
        method: "GET",
        path: "/api/agents/{id}/briefing",
        note: "Plain-text briefing.",
      },
      { method: "GET", path: "/api/agents/{id}/tools" },
      {
        method: "GET",
        path: "/api/agents/{id}/tools/brief",
        note: "Plain-text tools summary.",
      },
      { method: "POST", path: "/api/agents/{id}/message" },
      {
        method: "WS",
        path: "/ws/agents/{id}",
        note: "WebSocket agent channel.",
      },
    ],
  },
  {
    title: "Events",
    rows: [
      {
        method: "GET",
        path: "/api/events",
        note: "Query; supports `limit` and other filters as implemented.",
      },
      {
        method: "SSE",
        path: "/api/events/stream",
        note: "Server-sent events stream.",
      },
      { method: "WS", path: "/ws/events", note: "WebSocket event stream." },
    ],
  },
  {
    title: "Knowledge",
    rows: [
      {
        method: "GET",
        path: "/api/knowledge/brief/{agent_id}",
        note: "Briefing text for agent.",
      },
      { method: "POST", path: "/api/knowledge", note: "Create row." },
      {
        method: "GET",
        path: "/api/knowledge",
        note: "List; optional `team_id`, `world_id` query params.",
      },
      { method: "GET", path: "/api/knowledge/{id}" },
      { method: "PUT", path: "/api/knowledge/{id}" },
      { method: "DELETE", path: "/api/knowledge/{id}" },
      {
        method: "DELETE",
        path: "/api/knowledge",
        note: "Delete by team (query/body per handler).",
      },
      { method: "PUT", path: "/api/knowledge/{id}/access" },
      { method: "POST", path: "/api/knowledge/{id}/access" },
      { method: "DELETE", path: "/api/knowledge/{id}/access/{agent_id}" },
      { method: "POST", path: "/api/knowledge/{id}/transfer" },
    ],
  },
  {
    title: "Memory",
    rows: [
      { method: "GET", path: "/api/memory/{agent_id}" },
      {
        method: "GET",
        path: "/api/memory/{agent_id}/brief",
        note: "Plain-text.",
      },
      { method: "GET", path: "/api/memory/{agent_id}/stats" },
      { method: "DELETE", path: "/api/memory/{agent_id}" },
      { method: "POST", path: "/api/memory/{agent_id}/prune" },
    ],
  },
  {
    title: "Skills",
    rows: [
      { method: "GET", path: "/api/skills/catalog" },
      { method: "GET", path: "/api/skills/catalog/{name}" },
      { method: "GET", path: "/api/skills/agent/{agent_id}" },
      {
        method: "GET",
        path: "/api/skills/agent/{agent_id}/brief",
        note: "Plain-text.",
      },
      {
        method: "POST",
        path: "/api/skills/agent/{agent_id}",
        note: "Acquire skill.",
      },
      { method: "DELETE", path: "/api/skills/agent/{agent_id}/{skill_name}" },
    ],
  },
  {
    title: "Tasks",
    rows: [
      {
        method: "GET",
        path: "/api/tasks/brief/{agent_id}",
        note: "Plain-text.",
      },
      { method: "GET", path: "/api/tasks/templates/{name}" },
      { method: "POST", path: "/api/tasks", note: "Create task." },
      {
        method: "GET",
        path: "/api/tasks",
        note: "`limit`, `offset` query params.",
      },
      { method: "GET", path: "/api/tasks/{id}" },
      { method: "PUT", path: "/api/tasks/{id}" },
      { method: "DELETE", path: "/api/tasks/{id}" },
      { method: "POST", path: "/api/tasks/{id}/intake" },
    ],
  },
  {
    title: "Report",
    rows: [
      { method: "GET", path: "/api/report/token_usage" },
      { method: "POST", path: "/api/report/token_usage/reset" },
      { method: "GET", path: "/api/report/tool_usage" },
      { method: "POST", path: "/api/report/tool_usage/reset" },
    ],
  },
  {
    title: "Admin — world",
    description:
      "Config discovery uses `GHOST_CONFIG_DIR` (default `config`; `/app/config` in Docker).",
    rows: [
      {
        method: "GET",
        path: "/api/admin/worlds/configs",
        note: "List `*.yaml` / `*.yml` in config dir.",
      },
      {
        method: "GET",
        path: "/api/admin/worlds/status",
        note: "`loaded`, `config_file`, `world_name`.",
      },
      {
        method: "POST",
        path: "/api/admin/worlds/load",
        note: 'Body `{ "config": "file.yaml" }` under config dir.',
      },
      { method: "POST", path: "/api/admin/worlds/unload" },
    ],
  },
  {
    title: "Admin — prompt debug",
    description: "Backed by `GHOST_PROMPT_DEBUG_DIR` on the Ghost process.",
    rows: [
      {
        method: "GET",
        path: "/api/admin/prompts",
        note: "Structured day-folder listing (`precise_total=1` = full-tree walk; `truncated_recent_window`, `total_complete`, `full_scan`). action-env lists with two-level ReadDir + Stat; partial_manifest_read+caps when bundles > max(limit×48,512).",
      },
      {
        method: "GET",
        path: "/api/admin/prompts/{path...}",
        note: "`agent_id/YYYYMMDD/file.json`.",
      },
    ],
  },
  {
    title: "Admin — data reset",
    description:
      "Dashboard destructive actions; require PostgreSQL-backed stores where applicable.",
    rows: [
      {
        method: "POST",
        path: "/api/admin/reset/knowledge",
        note: "Delete all knowledge rows (cascades access).",
      },
      {
        method: "POST",
        path: "/api/admin/reset/tasks",
        note: "Hard-delete all task rows.",
      },
      {
        method: "POST",
        path: "/api/admin/reset/agents",
        note: "Delete dynamic agents and any id not in current world YAML; manifest agents kept.",
      },
      {
        method: "POST",
        path: "/api/admin/reset/memory",
        note: "Delete all memory rows for every agent (agent records and skills unchanged).",
      },
    ],
  },
];
