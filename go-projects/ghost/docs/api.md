# GitS HTTP API

The Ghost engine exposes a REST + WebSocket + SSE API for managing agents, sending messages, querying events, and pulling reports. All endpoints are unauthenticated — access control is handled by the surrounding environment (network, reverse proxy, or a calling application like BizApp).

**Implementation:** `internal/api/`

---

## Agents

### Create Agent

`POST /api/agents`

Instantiate an agent from an archetype and start its tick loop.

**Request body:**

```json
{
  "id": "player",
  "name": "Player",
  "archetype": "sarah-secretary"
}
```

`id` and `name` are auto-generated if omitted.

**Response:** `201 Created`

```json
{
  "id": "player",
  "name": "Player",
  "archetype": "sarah-secretary",
  "kind": "persistent",
  "status": "running",
  "uptime": "0s"
}
```

### List Agents

`GET /api/agents`

**Response:** `200 OK` — array of agent objects (same shape as create response).

### Get Agent

`GET /api/agents/{id}`

**Response:** `200 OK` — single agent object, or `404` if not found.

### Stop Agent

`DELETE /api/agents/{id}`

Logs the agent out of the world. Goroutine and executors stop, data directory is preserved. The same ID can be re-created later to resume.

**Response:** `200 OK`

```json
{ "status": "logged_out", "agent_id": "player" }
```

---

## Sessions

Session tokens provide scoped, time-limited authentication for WebSocket connections. When `SESSION_SECRET` is set, the session API is active and WebSocket endpoints require a valid token.

### Create Session

`POST /api/sessions`

Create a short-lived token scoped to a single agent.

**Request body:**

```json
{ "agent_id": "engineer-acme" }
```

**Response:** `201 Created`

```json
{
  "token": "eyJhZ2VudF9pZCI6...",
  "agent_id": "engineer-acme",
  "expires_at": "2026-03-08T13:30:00Z",
  "ttl_seconds": 1800
}
```

**Errors:**
- `400` — missing `agent_id`
- `404` — agent not found
- `503` — `SESSION_SECRET` not configured

**Environment variables:**

| Variable | Default | Description |
|----------|---------|-------------|
| `SESSION_SECRET` | *(empty — sessions disabled)* | HMAC signing key. When set, enables session auth on WebSocket endpoints. |
| `SESSION_TTL_SECONDS` | `1800` | Token lifetime in seconds. |

---

## Devtools secrets (PostgreSQL)

Scoped environment values merged into each agent’s **devtools** sidecar (`tool.cli`, toolbox CLI, etc.). Values are encrypted at rest with the same AES-GCM key as per-agent `agent-secrets/*.enc` files (`SESSION_SECRET` / secrets master key). Requires `DATABASE_URL` and migration `018_devtools_secrets`.

**Authorization:** `GET/POST /api/secrets` and `DELETE /api/secrets/{id}` return **`503`** if `GIS_ADMIN_API_KEY` is **not** set on the server, so these routes are never accidentally exposed on deployments that rely on “open” `/api/*`. When the admin key **is** set, callers must send `X-Admin-Key` or `Authorization: Bearer` like other protected `/api/*` routes.

**Precedence** (later wins): global → team (agent’s `team_id`) → legacy per-agent `.enc` file → agent-scoped PG rows → `PATCH /api/agents/{id}/env`. Reserved keys `AGENT_ID` and `AGENT_WORKSPACE` cannot be set via secrets. After merge, `GITHUB_TOKEN` / `GH_TOKEN` are aliased like today.

**Multi-instance:** there is no cross-instance notification; other Ghost processes refresh only when an affected agent is recreated or when a secret change triggers a refresh on that instance.

### List secrets (masked values)

`GET /api/secrets`

**Response:** `200 OK`

```json
{
  "secrets": [
    {
      "id": "uuid",
      "scope": "global",
      "secret_key": "EXAMPLE_KEY",
      "masked_value": "abcd****wxyz",
      "created_at": "...",
      "updated_at": "..."
    }
  ]
}
```

`team_id` / `agent_id` are present when `scope` is `team` / `agent`.

### Upsert secret

`POST /api/secrets`

**Request body:**

```json
{
  "scope": "global",
  "key": "EXAMPLE_KEY",
  "value": "secret-plaintext"
}
```

For `scope: "team"`, include `"team_id": "<opaque string>"`. For `scope: "agent"`, include `"agent_id": "<agent id>"`.

**Response:** `200 OK` — `{ "status": "ok", "id": "<uuid>" }`

**Errors:** `400` validation, `503` if admin key unset, secrets master key unset, or PG store unavailable.

### Delete secret

`DELETE /api/secrets/{id}`

**Response:** `200 OK` — `{ "status": "ok" }`

### Agent sidebar compatibility

`POST /api/agents/{id}/secrets` still merges JSON `secrets` into storage; with PostgreSQL enabled it upserts **agent**-scoped rows (and does not write `agent-secrets/{id}.enc`).

---

## Messaging

### Send Message (SSE)

`POST /api/agents/{id}/message`

Send a user message to an agent and stream the response as Server-Sent Events.

**Request body:**

```json
{ "content": "What's the weather like?" }
```

**Response:** `text/event-stream` — each event is a JSON envelope. The final event has `"done": true`.

### WebSocket Chat

`GET /ws/agents/{id}` or `GET /ws/agents/{id}?token=<session_token>`

Upgrade to WebSocket for bidirectional agent chat. Send JSON messages, receive JSON envelopes.

When `SESSION_SECRET` is set, the `token` query parameter is required. The token must be obtained from `POST /api/sessions` and must be scoped to the same agent `{id}`. Expired or mismatched tokens return `401`.

---

## Events

Events are structured records emitted by agents during their lifecycle (messages, tool calls, errors, health reports). They are stored in an in-memory ring buffer with optional WAL persistence.

### Query Events

`GET /api/events`

Historical event query with filtering and cursor-based pagination.

**Query parameters:**

| Param | Type | Description |
|-------|------|-------------|
| `agent_id` | string (repeatable) | Filter by agent(s) |
| `kind` | string (repeatable) | Filter by event kind |
| `importance` | int | Minimum importance level |
| `parent_id` | string | Filter by parent event ID |
| `since` | RFC3339 timestamp | Events after this time |
| `until` | RFC3339 timestamp | Events before this time |
| `cursor` | string | Pagination cursor from previous response |
| `limit` | int | Max events to return |

**Response:** `200 OK`

```json
{
  "events": [ ... ],
  "next_cursor": "abc123"
}
```

### Stream Events (SSE)

`GET /api/events/stream`

Real-time event stream as Server-Sent Events. Accepts the same filter query parameters as the query endpoint.

### Stream Events (WebSocket)

`GET /ws/events`

Real-time event stream over WebSocket. Accepts the same filter query parameters.

---

## Reports

Reports expose aggregate operational data. Each report type has its own endpoint under `/api/report/`. Reports are read-only and query internal server state directly — no agent interaction required.

See [report.md](report.md) for the full report API reference.

| Report | Endpoint | Description |
|--------|----------|-------------|
| Token Usage | `GET /api/report/token_usage` | Per-agent LLM token consumption |

---

## Tasks

Tasks are work items assigned to agents. Orchestrator agents create tasks for worker agents, who claim and complete them. Requires PostgreSQL.

### Create Task

`POST /api/tasks`

**Request body:**

```json
{
  "title": "Build landing page",
  "description": "Create a responsive landing page for acme.com",
  "owner_id": "worker-a",
  "created_by": "orchestrator",
  "world_id": "world0-Standalone-Complex",
  "priority": 5
}
```

Only `title` is required. `id` is auto-generated if omitted. `status` defaults to `todo`.

**Response:** `201 Created` — the created task object.

### List Tasks

`GET /api/tasks`

**Query parameters:**

| Param | Type | Description |
|-------|------|-------------|
| `owner_id` | string | Filter by assigned agent |
| `status` | string | Comma-separated statuses (todo, wip, cancelled, finished) |

**Response:** `200 OK` — array of task objects.

### Get Task

`GET /api/tasks/{id}`

**Response:** `200 OK` — single task object, or `404` if not found.

### Update Task

`PUT /api/tasks/{id}`

Partial update — only provided fields are changed.

**Request body:**

```json
{
  "status": "wip",
  "owner_id": "worker-b",
  "priority": 10
}
```

**Response:** `200 OK` — the updated task object.

### Cancel Task

`DELETE /api/tasks/{id}`

Sets the task status to `cancelled`.

**Response:** `200 OK`

```json
{ "status": "cancelled", "id": "task-abc123" }
```

---

## Schedules

Time-based wake-ups for agents (Schedule Registry). Available only when the ghost process is backed by PostgreSQL and migrations include the `schedules` table. If the store is not configured, schedule endpoints return `503`.

### Create Schedule

`POST /api/schedules`

**Request body (one-shot):**

```json
{
  "agent_id": "player",
  "kind": "once",
  "label": "remind-build",
  "message": "Ship the build.",
  "at": "30m"
}
```

`at` accepts a Go duration string (e.g. `30s`, `2h`) or a parseable datetime.

**Request body (recurring):**

```json
{
  "agent_id": "player",
  "kind": "cron",
  "label": "standup",
  "message": "Daily standup reminder.",
  "cron_expr": "0 9 * * MON"
}
```

**Response:** `201 Created` — schedule object including `id`, `fire_at`, `status` (`armed`).

### List Schedules

`GET /api/schedules`

Query parameters:

- `agent_id` — filter to one agent (optional)
- `status` — comma-separated: `armed`, `fired`, `cancelled` (optional)

**Response:** `200 OK` — array of schedule objects.

### Get Schedule

`GET /api/schedules/{id}`

**Response:** `200 OK` — single schedule, or `404`.

### Cancel Schedule

`DELETE /api/schedules/{id}`

Cancels an **armed** schedule. Already fired or cancelled rows are not changed.

**Response:** `200 OK`

For architecture, tools, and event kinds, see [scheduler.md](scheduler.md).

---

## Health

### Health Check

`GET /healthz`

**Response:** `200 OK`

```json
{ "status": "ok" }
```
