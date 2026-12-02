# Dialog — syscalls and memory tagging

**Status:** Spec
**Parent:** [dialog.md](dialog.md) · **Schemas:** [dialog-schema.md](dialog-schema.md)

Agent-facing surface for listing, reading, and marking consolidated dialogs. Ghost implements these as a new **`syscall.dialog.*`** family (not raw `syscall.vault.*` over paths).

## Rationale

- Hides Vault path layout (`user_dialog/{dialog_id}/turn-NN.md`) from prompts.
- Uniform across WS, SSE, and Slack sources.
- Tool privileges can grant `syscall.dialog.*` without broad `syscall.vault.write`.

## Privileges

World/archetype `tool_privileges` example:

```yaml
tool_privileges:
  - syscall.dialog.list
  - syscall.dialog.read
  - syscall.dialog.consolidate_mark
```

Backend Vault writer for turn persistence is **not** a syscall; it runs in the control plane on user message accept.

## `syscall.dialog.list`

List dialogs for the **current agent** (from tool execution context).

### Input (JSON)

```json
{
  "source": "ws",
  "since": "2026-06-01T00:00:00Z",
  "unconsolidated_only": true,
  "limit": 50
}
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `source` | string | all | Filter `ws` \| `sse` \| `slack` |
| `since` | RFC3339 | none | `updated_at >= since` |
| `unconsolidated_only` | bool | false | `consolidated_at` is null |
| `limit` | int | 50 | Max entries |

### Output

```json
{
  "dialogs": [
    {
      "dialog_id": "550e8400-e29b-41d4-a716-446655440000",
      "title": "Deploy help",
      "source": "ws",
      "updated_at": "2026-06-04T10:15:00Z",
      "expires_at": "2026-07-04T10:00:00Z",
      "consolidated_at": null,
      "turn_count": 12
    }
  ]
}
```

**Implementation:** Read `{DataDir}/dialogs/index.json`; filter; do not call Vault for list.

## `syscall.dialog.read`

Full transcript for one dialog.

### Input

```json
{
  "dialog_id": "550e8400-e29b-41d4-a716-446655440000"
}
```

### Output

```json
{
  "dialog_id": "550e8400-e29b-41d4-a716-446655440000",
  "title": "Deploy help",
  "source": "ws",
  "turns": [
    { "n": 1, "user": "...", "assistant": "...", "timestamp": "..." }
  ]
}
```

**Implementation:**

1. Validate `dialog_id` exists in index for this agent.
2. Vault `list` + `read` under `vault_prefix` via internal Vault client (same key as backend writer), or sequential read `turn-*.md` by `turn_count`.

**Errors:** `not_found` if index miss or Vault paths gone (expired).

## `syscall.dialog.consolidate_mark`

Record that the agent distilled this dialog into memory. Does **not** run the LLM; the agent writes memory separately (tool or internal save path) then marks.

### Input

```json
{
  "dialog_id": "550e8400-e29b-41d4-a716-446655440000",
  "memory_id": 42,
  "summary": "User wanted deploy steps; resolved via make deploy."
}
```

| Field | Required | Description |
|-------|----------|-------------|
| `dialog_id` | yes | |
| `memory_id` | yes | Row id from `memories` just written |
| `summary` | no | Stored in index for audit; optional duplicate in memory row |

### Effects

1. Set `consolidated_at = now()` on index entry.
2. Set `memory_id` on index entry.
3. Append memory row if agent used dedicated consolidate path with `source = dialog_archive` (see below).

### Output

```json
{ "ok": true, "consolidated_at": "2026-06-04T11:00:00Z" }
```

Idempotent: second call with same `dialog_id` returns ok without changing timestamp (or rejects with `already_consolidated` — **decision: idempotent ok**).

## Memory `source` tagging

### `saveMemory` (existing path)

After each successful think-act completion, continue calling `saveMemory`. New behavior:

```go
memory.Save(ctx, content, source: "turn")
```

Always `turn` for whisper, schedule, channel, and user dialog activations.

### Dialog archive writes

When the agent consolidates a dialog into a durable memory entry (agent-authored summary, often after `syscall.dialog.read`):

```go
memory.Save(ctx, consolidatedSummary, source: "dialog_archive")
syscall.dialog.consolidate_mark(dialog_id, memory_id)
```

**Ordering:** Save memory first, then `consolidate_mark` with returned `memory_id`.

### Retrieval

`memory.Retrieve` for briefing:

- v1: **no filter** — both sources included (same as today, plus tag in DB for future weighting).
- Future: `Retrieve` option `prefer_dialog_archive: true` or consolidation prompt weights by source.

### Consolidation job (`memoryConsolidate`)

Existing periodic consolidation ([consolidate.go](../internal/agent/consolidate.go)) operates on all memory rows. Optional follow-up: pass `source` into consolidation prompt so `dialog_archive` rows anchor summaries and `turn` rows are compressed more aggressively.

## Tool registration

| Tool name | Handler package | Notes |
|-----------|-----------------|-------|
| `syscall.dialog.list` | `internal/tools/syscall_dialog.go` | new file |
| `syscall.dialog.read` | same | |
| `syscall.dialog.consolidate_mark` | same | |

Discover entry in `syscall` registry alongside `syscall.vault.*`.

## Agent workflow (recommended)

1. Periodically or on user request: `syscall.dialog.list` with `unconsolidated_only: true`.
2. For each dialog nearing expiry or high value: `syscall.dialog.read`.
3. Agent composes summary; writes memory with `dialog_archive` (internal API or future `syscall.memory.save` with source).
4. `syscall.dialog.consolidate_mark`.

Ghost Whisper may **suggest** consolidation in wake text; execution remains agent-driven tools.

## Security

- Tools scoped to **executing agent’s** index and Vault tenant.
- `dialog_id` from another agent → `not_found`.
- No `syscall.dialog.delete` in v1 (Vault forget handles expiry).
