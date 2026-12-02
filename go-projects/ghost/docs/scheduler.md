# Schedule Registry (Agent Scheduler)

This document describes the **Schedule Registry**: a persistent, PostgreSQL-backed subsystem that lets agents (and external callers) register time-based wake-ups. It replaces the old `util.timer` / `util.cron` stubs with real behavior and a clear path for future extensions.

For a short overview in the system architecture narrative, see [design.md](design.md#schedule-registry-summary).

---

## Goals

- **Wake later**: Agents can schedule themselves to receive a synthetic user message at a future time or on a recurring cron pattern (e.g. “remind me in 30 seconds to email Alex”).
- **Survive restarts**: Schedules are rows in Postgres, not in-memory timers only.
- **Extensible**: New trigger kinds can follow the same pattern (store row + evaluator loop) without rewriting the agent `Run()` select loop.
- **Observable**: Create, fire, and cancel emit typed events for dashboards and downstream consumers.

Non-goals in this version: file watches (`util.watch` remains a stub), metric thresholds, and inbox-idle detection.

---

## Architecture

```mermaid
flowchart LR
  subgraph write [Registration]
    tools["schedule.at / schedule.cron"]
    api["POST /api/schedules"]
  end
  subgraph store [PostgreSQL]
    tbl["schedules"]
  end
  subgraph run [Runtime]
    sched["Scheduler goroutine\n5s tick"]
    agent["Agent inbox"]
    loop["think-act-observe"]
  end
  tools --> tbl
  api --> tbl
  sched --> tbl
  sched -->|"SendMessage"| agent
  agent --> loop
```

- **Registration** writes armed rows with `fire_at` (and optional `cron_expr` for recurring).
- **Scheduler** (`internal/scheduler`) runs in the ghost process when migrations have created `schedules` (PostgreSQL is required for Ghost).
- **Delivery** uses the control plane’s `SendMessage(agentID, "schedule", content)` so the message enters the same inbox path as a human WebSocket message.

---

## Data model

Table: `schedules` (migration `017_create_schedules`).

| Column      | Purpose |
|------------|---------|
| `id`       | Primary key (UUID text) |
| `agent_id` | Target agent; FK to `agents(id)` ON DELETE CASCADE |
| `kind`     | `once` or `cron` |
| `label`    | Human-readable name |
| `message`  | Optional; if set, appended as `: {message}` after `[schedule] {label}` |
| `fire_at`  | Next fire time (timestamptz) |
| `cron_expr`| Cron string when `kind=cron` |
| `status`   | `armed`, `fired`, or `cancelled` |
| `metadata` | JSONB for future extensions |
| `created_at` / `fired_at` | Audit |

Indexes:

- Partial index on `(status, fire_at)` where `status = 'armed'` for cheap due queries.
- Index on `(agent_id, status)` for per-agent listing.

---

## Lifecycle

1. **Create** — Tool or API inserts a row with `status=armed` and `fire_at` set (for `once`, explicit time or duration; for `cron`, first occurrence from `robfig/cron/v3`).
2. **Poll** — Every **5 seconds**, `ListDue(now)` returns rows with `armed` and `fire_at <= now`.
3. **Fire** — For each due row:
   - Send user message: `[schedule] {label}` or `[schedule] {label}: {message}` when message is non-empty; sender id `"schedule"`.
   - Emit `schedule_fire` on the event emitter.
   - **once**: `MarkFired` → `status=fired`, set `fired_at`.
   - **cron**: `UpdateFireAt` to the cron’s next instant after “now”; row stays `armed`.
4. **Cancel** — `schedule.cancel` tool or `DELETE /api/schedules/{id}` sets `cancelled` on armed rows only; emits `schedule_cancel`.

If the target agent is not running in memory, `SendMessage` logs and skips; the row may still transition (once fired / cron advanced) — operators should ensure agents are up for meaningful delivery, or add a future “pending delivery” queue if needed.

---

## Store interface

Defined in `internal/store/store.go` as `ScheduleStore`:

- `Create`, `Get`, `ListByAgent(agentID, statuses)`, `ListDue(now)`
- `MarkFired`, `UpdateFireAt`, `Cancel`

PostgreSQL implementation: `internal/store/pgstore/schedule.go`, wired on `pgstore.Store` as `Schedules`.

---

## Agent tools

Registered only when Postgres is configured (`PGStore.Schedules` non-nil). World YAML must allow-list the tool names.

| Tool | Parameters (summary) | Behavior |
|------|----------------------|----------|
| `schedule.at` | `label` (required), `at` (required: ISO datetime or Go duration), `message` (optional) | One-shot schedule |
| `schedule.cron` | `label`, `schedule` (cron expr), `message` (optional) | Recurring schedule |
| `schedule.list` | optional `status` filter | Markdown table of schedules |
| `schedule.cancel` | `id` | Cancel own schedule |

Tool context: `ScheduleContext` — store, `AgentID`, optional `Emitter` (emits `schedule_create` / `schedule_cancel` where applicable).

`util.watch` remains separate and unimplemented for file watching.

---

## HTTP API

Handlers: `internal/api/schedule.go`. Routes registered in `internal/api/server.go`.

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/api/schedules` | Create schedule |
| `GET` | `/api/schedules` | List (`?agent_id=`, `?status=armed,fired`) |
| `GET` | `/api/schedules/{id}` | Get one |
| `DELETE` | `/api/schedules/{id}` | Cancel (armed only) |

**Create body (`POST /api/schedules`):**

- `agent_id` (required), `label` (required), `message` (optional)
- `kind`: `"once"` requires `at` (duration string or parseable datetime); `"cron"` requires `cron_expr`

If the schedule store is unavailable (no DB), responses are `503`.

See [api.md](api.md#schedules) for copy-paste examples.

---

## Events

Kinds in `pkg/types/event.go`:

| Kind | When |
|------|------|
| `schedule_create` | Row created (API or tool) |
| `schedule_fire` | Scheduler delivered a due schedule |
| `schedule_cancel` | Cancelled via tool or API |

Subscribe via existing event APIs (`/api/events`, SSE, WS) like other kinds.

---

## Process wiring

- **`cmd/ghost/main.go`**: After `BootFromStore`, if `ScheduleStore()` is non-nil, starts `scheduler.New(...).Run(ctx)` in a goroutine with default **5s** interval.
- **`internal/control/control.go`**: `SendMessage` implements `scheduler.AgentSender`; `ScheduleStore()` exposes the store; tool registry registers schedule tools when `PGStore.Schedules` is set.

---

## Configuration

- Enable by running ghost with `DATABASE_URL` and applied migrations (includes `017_create_schedules`).
- Per-world tool allow-lists: include `schedule.at`, `schedule.cron`, `schedule.list`, `schedule.cancel`; remove deprecated `util.timer` / `util.cron` if present.

---

## Implementation map

| Concern | Location |
|---------|----------|
| Schema | `internal/store/pgstore/migrations/017_create_schedules.*.sql` |
| Store | `internal/store/store.go`, `internal/store/pgstore/schedule.go` |
| Tick + fire | `internal/scheduler/scheduler.go` |
| Tools | `internal/tools/schedule_*.go` |
| API | `internal/api/schedule.go`, `internal/api/server.go` |
| Control plane | `internal/control/control.go` (`SendMessage`, `ScheduleStore`, registry) |
| Boot | `cmd/ghost/main.go` |

Cron parsing: `github.com/robfig/cron/v3` (standard 5-field minute–hour–dom–month–dow).

---

## Built on this

- **[Reminders](reminders.md)** — user-facing wake-ups that produce a report.
  The first consumer of the `metadata` discriminator below: a reminder is a
  `schedules` row with a `reminder` key, delivered with sender id `reminder`
  instead of `schedule`.

---

## Future extensions

- **New kinds**: Add columns or `metadata` discriminator + branch in scheduler evaluate path.
- **util.watch**: Separate store or unified “condition” table with type column.
- **Stricter delivery**: Retry or dequeue if agent offline.
- **Sub-second precision**: Shorter tick or event-driven wakeup (trade CPU vs latency).
