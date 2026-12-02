# Reports

Reports expose aggregate operational data through the REST API under `/api/report/`. Each report type has its own endpoint. Reports are read-only (except reset) and require no agent interaction — they query internal server state directly.

**Implementation:** `internal/api/report.go`

---

## Token Usage

`GET /api/report/token_usage`

Returns per-agent LLM token consumption and action point usage across five time windows. The `since_reboot` window comes from the in-memory `usage.Tracker`; the other four windows query the `token_usage_daily` PostgreSQL table (nil/omitted when PG is unavailable).

### Query Parameters

| Param | Type | Description |
|-------|------|-------------|
| `agent_id` | string (repeatable) | Filter to specific agent(s). Omit for all agents. |
| `window` | string | Return only one window (`since_reboot`, `today`, `last_7_days`, `last_30_days`, `since_reset`). Omit for all. |

### Response

```json
{
  "since_reboot": {
    "agents": [
      {
        "agent_id": "exec-assistant",
        "provider": "anthropic",
        "model": "claude-sonnet-4-20250514",
        "input_tokens": 12345,
        "output_tokens": 6789,
        "total_tokens": 19134,
        "action_points": 87,
        "calls": 42
      }
    ],
    "totals": {
      "input_tokens": 12345,
      "output_tokens": 6789,
      "total_tokens": 19134,
      "action_points": 87,
      "calls": 42
    }
  },
  "today":        { "agents": [...], "totals": {...} },
  "last_7_days":  { "agents": [...], "totals": {...} },
  "last_30_days": { "agents": [...], "totals": {...} },
  "since_reset":  { "agents": [...], "totals": {...} }
}
```

Each window has the same shape: `agents` sorted alphabetically by `(agent_id, provider, model)`, and `totals` aggregated across all returned entries (respecting any filter). `total_tokens` is the sum of `input_tokens` + `output_tokens`. `action_points` reflects tool-execution costs accumulated per iteration (each tool has a registry-level cost or a per-invocation override).

**Granularity caveat:** DB-backed windows (`today`, `last_7_days`, `last_30_days`, `since_reset`) are aggregated by `(agent_id, provider, model)`, so agents using multiple models appear as separate line items. The `since_reboot` window is keyed by `agent_id` only — each agent appears once, with `provider` and `model` reflecting the most recent call.

### Time Windows

| Window | Description |
|--------|-------------|
| `since_reboot` | In-memory totals since the server process started. |
| `today` | Current calendar day (day boundary determined by `reportTZ`, hardcoded to `America/Los_Angeles`). |
| `last_7_days` | Current day plus the previous 6 days. |
| `last_30_days` | Current day plus the previous 29 days. |
| `since_reset` | Everything in the database (all time, or since the last reset). |

### Data Flow

```
GET /api/report/token_usage
  → internal/api/report.go (reportTokenUsage handler)
    → since_reboot: control.Plane.TokenStats() → usage.Tracker.Stats()
    → other windows: control.Plane.TokenUsageSince(cutoff)
                       → pgstore.TokenUsagePGStore.QuerySince()
```

---

## Token Usage Reset

`POST /api/report/token_usage/reset`

Hard reset: truncates all persisted usage data (`TRUNCATE token_usage_daily`) and clears the in-memory tracker.

### Response

```json
{
  "status": "reset",
  "reset_at": "2026-03-24T12:00:00Z"
}
```

### Data Flow

```
POST /api/report/token_usage/reset
  → internal/api/report.go (resetTokenUsage handler)
    → control.Plane.TokenUsageReset()
      → pgstore.TokenUsagePGStore.Reset()  (TRUNCATE)
      → usage.Tracker.ResetInMemory()
```

---

## Tool Usage

`GET /api/report/tool_usage`

Returns per-tool-name call counts and output byte sizes across the same five time windows as token usage. The `since_reboot` window comes from the in-memory `usage.Tracker`; the other four windows query the `tool_usage_daily` PostgreSQL table (nil/omitted when PG is unavailable).

### Query Parameters

| Param | Type | Description |
|-------|------|-------------|
| `tool_name` | string (repeatable) | Filter to specific tool(s). Omit for all tools. |
| `window` | string | Return only one window (`since_reboot`, `today`, `last_7_days`, `last_30_days`, `since_reset`). Omit for all. |

### Response

```json
{
  "since_reboot": {
    "tools": [
      {
        "tool_name": "syscall.cli",
        "calls": 128,
        "output_bytes": 54321
      }
    ],
    "totals": {
      "calls": 128,
      "output_bytes": 54321
    }
  },
  "today":        { "tools": [...], "totals": {...} },
  "last_7_days":  { "tools": [...], "totals": {...} },
  "last_30_days": { "tools": [...], "totals": {...} },
  "since_reset":  { "tools": [...], "totals": {...} }
}
```

Each window has the same shape: `tools` sorted alphabetically by `tool_name`, and `totals` aggregated across all returned entries (respecting any filter). `output_bytes` is `len(result.Output)` — the byte length of each tool invocation's output string.

### Time Windows

Same as token usage — see above.

### Data Flow

```
GET /api/report/tool_usage
  → internal/api/report.go (reportToolUsage handler)
    → since_reboot: control.Plane.ToolStats() → usage.Tracker.GetToolStats()
    → other windows: control.Plane.ToolUsageSince(cutoff)
                       → pgstore.ToolUsagePGStore.QuerySince()
```

---

## Tool Usage Reset

`POST /api/report/tool_usage/reset`

Hard reset: truncates all persisted tool usage data (`TRUNCATE tool_usage_daily`) and clears the in-memory tracker (both token and tool stats are cleared).

### Response

```json
{
  "status": "reset",
  "reset_at": "2026-03-30T12:00:00Z"
}
```

### Data Flow

```
POST /api/report/tool_usage/reset
  → internal/api/report.go (resetToolUsage handler)
    → control.Plane.ToolUsageReset()
      → pgstore.ToolUsagePGStore.Reset()  (TRUNCATE)
      → usage.Tracker.ResetInMemory()
```

---

## Persistence

Token usage is persisted to PostgreSQL as pre-aggregated daily buckets in the `token_usage_daily` table. Each LLM call is buffered in a channel and flushed every ~5 seconds via UPSERT, grouped by `(agent_id, provider, model, day)`.

Tool usage is persisted similarly in the `tool_usage_daily` table. Each tool invocation is buffered and flushed via UPSERT, grouped by `(tool_name, day)`.

Day boundaries for bucketing are determined by the tracker's `bucketTZ` (defaults to UTC if not set). Report query windows use a separate `reportTZ` (`America/Los_Angeles`) to compute cutoff timestamps. See [storage.md](storage.md) for the full storage design.
