# Dialog — schemas and contracts

**Status:** Spec
**Parent:** [dialog.md](dialog.md)

Concrete shapes for the volume index, GhostVault paths, transport envelopes, and briefing slot. Implementation should treat this file as the contract source.

## Identifiers

| ID | Format | Example |
|----|--------|---------|
| `dialog_id` | UUID v4 | `550e8400-e29b-41d4-a716-446655440000` |
| `session_key` | Opaque string per entry-point binding | WS: connection id; SSE: `sse-{uuid}`; Slack: `{channel_id}:{thread_ts}` |

`session_key` is **not** exposed to clients; DialogBinder maps `session_key` → `dialog_id` for the lifetime of that session/thread.

## Volume index

**Path:** `{DataDir}/dialogs/index.json`
(`DataDir` is already `{plane.DataDir}/agents/{agent_id}` — see [storage.md](storage.md).)

```json
{
  "version": 1,
  "dialogs": [
    {
      "dialog_id": "550e8400-e29b-41d4-a716-446655440000",
      "source": "ws",
      "session_key": "ws-conn-abc123",
      "title": "Deploy help",
      "status": "active",
      "created_at": "2026-06-04T10:00:00Z",
      "updated_at": "2026-06-04T10:15:00Z",
      "expires_at": "2026-07-04T10:00:00Z",
      "consolidated_at": null,
      "memory_id": null,
      "turn_count": 12,
      "vault_prefix": "user_dialog/550e8400-e29b-41d4-a716-446655440000"
    }
  ]
}
```

### Entry fields

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `dialog_id` | string | yes | UUID |
| `source` | enum | yes | `ws` \| `sse` \| `slack` |
| `session_key` | string | yes | Binder lookup key |
| `title` | string | no | UI list label; default from first user message (truncated 80 chars) |
| `mode` | enum | no | `note` (default, including omitted legacy rows) or `chat`. Locked after the first turn. |
| `status` | enum | yes | `active` \| `expired` (local mirror; Vault is authoritative for deletion) |
| `created_at` | RFC3339 | yes | |
| `updated_at` | RFC3339 | yes | Last turn appended |
| `expires_at` | RFC3339 | yes | Copy of Vault policy at create |
| `consolidated_at` | RFC3339 | null | Set by `consolidate_mark` |
| `memory_id` | int64 | null | Postgres `memories.id` from consolidation |
| `turn_count` | int | yes | Monotonic; drives `turn-NN` filenames |
| `vault_prefix` | string | yes | Collection-relative prefix |

**Concurrency:** index updates use atomic write (write temp + rename) or file lock per agent dialog dir.

**Expired entries:** Forget worker removes Vault bodies; Ghost index job or lazy list filter sets `status: expired` and drops from default list APIs.

## GhostVault layout

**Collection:** `user_dialog` (per tenant, forget policy 30d — [retention-forget-policy.md](../../ghostvault/docs/retention-forget-policy.md)).

**Path convention:**

```
user_dialog/{dialog_id}/meta.json          # optional snapshot for search
user_dialog/{dialog_id}/turn-0001.md
user_dialog/{dialog_id}/turn-0002.md
...
```

### `turn-NNNN.md` format

Markdown for hybrid search; one file per turn pair or per message (v1: **one file per user+assistant pair** after assistant completes).

```markdown
---
dialog_id: 550e8400-e29b-41d4-a716-446655440000
turn: 3
role_pair: user_assistant
timestamp: 2026-06-04T10:05:00Z
---

## User

How do I deploy?

## Assistant

Use `make deploy` from ...
```

Backend Vault writer appends after each successful user activation that had a `dialog_id`.

### `meta.json` (optional v1)

```json
{
  "dialog_id": "550e8400-e29b-41d4-a716-446655440000",
  "title": "Deploy help",
  "source": "ws",
  "agent_id": "alice-1"
}
```

Indexed for title search; list API can skip if index.json is sufficient.

## Transport envelopes

### WebSocket inbound (client → Ghost)

Existing fields preserved; add optional:

```json
{
  "content": "Hello",
  "dialog_id": "550e8400-e29b-41d4-a716-446655440000"
}
```

| Field | Required | Notes |
|-------|----------|-------|
| `content` | yes* | *Unless `type: greeting` |
| `dialog_id` | no | If set, must belong to agent; if omitted, DialogBinder uses WS `session_key` |
| `type` | no | `greeting` unchanged |

Backward compatible: old clients omit `dialog_id`; Binder creates/resolves dialog per connection.

### Internal `Envelope` extension (Go)

```go
type Envelope struct {
    AgentID   string
    Message   types.Message
    DialogID  string // new; empty for whisper/schedule/channel
    // ...
}
```

### SSE / Slack

No client `dialog_id` required:

| Source | `session_key` derivation |
|--------|-------------------------|
| SSE | `sse-{request_id}` from `POST /api/agents/{id}/message` |
| Slack | `{channel_id}:{thread_ts}` or `{channel_id}` for top-level |

## Briefing: `<active_dialog>` slot

Inserted in `BuildUserMessage` **after** `<memory>` and **before** `</briefing>`.

```xml
<active_dialog dialog_id="550e8400-e29b-41d4-a716-446655440000">
<turn n="8" role="user">How do I deploy?</turn>
<turn n="8" role="assistant">Use make deploy...</turn>
...
</active_dialog>
```

### Budget (config)

| Key | Default | Description |
|-----|---------|-------------|
| `dialog_max_turns` | 20 | Max turn pairs loaded |
| `dialog_max_chars` | 16384 | Max total chars in slot (~4k tokens) |

Load turns newest-first until a limit hits; order reversed to chronological in XML.

Empty slot when `DialogID == ""`.

## Postgres: `memories.source`

Migration adds:

```sql
ALTER TABLE memories ADD COLUMN source TEXT NOT NULL DEFAULT 'turn';
-- CHECK (source IN ('turn', 'dialog_archive'))
CREATE INDEX idx_memories_agent_source ON memories (agent_id, source, created_at DESC);
```

Existing rows backfill as `turn`.

## HTTP JSON (summary)

See [dialog-api.md](dialog-api.md) for full routes. List item shape:

```json
{
  "dialog_id": "550e8400-e29b-41d4-a716-446655440000",
  "title": "Deploy help",
  "source": "ws",
  "updated_at": "2026-06-04T10:15:00Z",
  "expires_at": "2026-07-04T10:00:00Z",
  "consolidated_at": null,
  "turn_count": 12
}
```

Hydrate response adds `turns: [{ "n": 1, "role": "user", "content": "...", "timestamp": "..." }, ...]`.
