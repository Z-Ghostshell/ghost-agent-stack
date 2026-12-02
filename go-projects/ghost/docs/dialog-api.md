# Dialog — HTTP, binding, and backend writer

**Status:** Spec
**Parent:** [dialog.md](dialog.md) · **Schemas:** [dialog-schema.md](dialog-schema.md)

User-facing REST, transport binding (WS / SSE / Slack), and the control-plane **DialogBinder** + **backend Vault writer**.

## Components

```mermaid
sequenceDiagram
  participant Client
  participant API as Ghost API
  participant Binder as DialogBinder
  participant Idx as index.json
  participant Vault as GhostVault
  participant Agent as Agent loop

  Client->>API: user message + optional dialog_id
  API->>Binder: resolve(session_key, dialog_id)
  Binder->>Idx: create or lookup
  API->>Vault: append turn (writer)
  API->>Agent: Envelope with DialogID
  Agent->>Agent: BuildUserMessage with active_dialog
  Agent-->>Client: stream reply
  API->>Vault: append assistant turn (writer)
  API->>Idx: bump turn_count
```

| Component | Package (proposed) | Role |
|-----------|-------------------|------|
| `DialogBinder` | `internal/dialog/binder.go` | Map session → dialog; create; validate `dialog_id` |
| `DialogIndex` | `internal/dialog/index.go` | Load/save `dialogs/index.json` |
| `DialogVaultWriter` | `internal/dialog/vault_writer.go` | HTTP client; per-agent key from `buildVaultContext` |
| `DialogHandlers` | `internal/api/dialog.go` | REST routes |
| `DialogLoader` | `internal/dialog/loader.go` | Recent turns for `<active_dialog>` |

## DialogBinder

### Resolve algorithm

```
function Resolve(agentID, source, sessionKey, optionalDialogID):
  if optionalDialogID:
    entry = index.find(optionalDialogID)
    if entry.agent != agentID: reject 403
    return entry
  entry = index.findBySessionKey(sessionKey)
  if entry: return entry
  return Create(agentID, source, sessionKey)
```

### Create

1. Mint `dialog_id` (UUID).
2. Set `expires_at = now + DialogTTL` (default 30d). On each subsequent turn,
   Ghost slides `expires_at` to **last activity + DialogTTL** (index + vault
   turn documents).
3. Append to `index.json`.
4. Optionally write `user_dialog/{dialog_id}/meta.json` via Vault writer.

### Session keys

| Source | `session_key` | When created |
|--------|---------------|--------------|
| `ws` | `ws-{conn_id}` | WebSocket upgrade |
| `sse` | `sse-{request_id}` | Start of SSE handler |
| `slack` | `slack-{channel}:{thread_ts}` | First message in thread |

## Backend Vault writer

**New** internal HTTP client (not agent tool loop):

- Config from `buildVaultContext(agent)` ([control.go](../internal/control/control.go)): `endpoint`, `tenant_id`, decrypted `GHOST_VAULT_KEY`.
- Methods: `UpsertTurn(dialog_id, n, user, assistant)`, optional `UpsertMeta`.
- Collection: `__user_dialog` (must exist; provision creates it with a 30d
  forget_policy). Runtime vault users need **write** (document upsert), not
  only read. Lazy create from Ghost requires **admin** and is a backstop for
  desktop provision, not a substitute for stack bootstrap.
- Sets `expires_at` per [retention-forget-policy.md](../../ghostvault/docs/retention-forget-policy.md).
  After each turn, Ghost also calls Vault `POST …/collections/{id}/expiry`
  with path prefix `__user_dialog/{dialog_id}/` so older turns slide with
  last-activity TTL.

**When called:**

1. After user message accepted (before `a.Send`) — optional user-only stub turn.
2. After successful assistant completion for that activation — full turn file.

If Vault unavailable: log error, **revert** the index turn bump, and still run
the agent (degraded: no transcript persist). Do not leave `turn_count` ahead of
persisted bodies — that produces `<!-- turn N: read error -->` in
`<active_dialog>` and drops prior context.

## REST API

Base: `/api/agents/{agent_id}/dialogs`
Auth: same session token as WS ([session](../internal/session/session.go)) — agent id must match path.

### `POST /api/agents/{id}/dialogs`

Create explicit dialog (ghost-agent-app “New dialog”).

**Body:**

```json
{ "title": "Optional title", "mode": "note" }
```

`mode` is `note` (default) or `chat`. Empty is `note`. Any other value is **400**.
`chat` dialogs are a plain assistant: the engine drops vault, note, and folder
hints, disables the vault tool group, and uses a lean prompt (clock, `user.md`,
and this dialog's history only). Existing rows with no `mode` are `note`.

**Response 201:**

```json
{
  "dialog_id": "...",
  "title": "...",
  "created_at": "...",
  "expires_at": "..."
}
```

Does not set WS `session_key` binding until first message on that connection references this `dialog_id`.

### `GET /api/agents/{id}/dialogs`

List non-expired dialogs (from index, `status != expired`, `expires_at > now`).

Query: `?q=` triggers search path (below).

**Response 200:**

```json
{ "dialogs": [ /* list items per dialog-schema */ ] }
```

### `GET /api/agents/{id}/dialogs/{dialog_id}`

Metadata + hydrated turns for UI.

**Response 200:** `{ ...metadata, "turns": [...] }`
**404:** unknown or expired.

### `PATCH /api/agents/{id}/dialogs/{dialog_id}`

Rename dialog (updates volume index title only).

**Body:** `{ "title": "New title", "mode": "chat" }`

`title` and `mode` are optional, but at least one is required. `title`, when
present, must be non-empty after trim. `mode` must be `note` or `chat`.

Mode can change only while `turn_count` is 0. After the first turn the index
returns **409** and leaves the dialog unchanged. Clients that want the other
mode start a new dialog.

**Response 200:** dialog metadata DTO, including `mode`

### `DELETE /api/agents/{id}/dialogs/{dialog_id}`

User-initiated delete: soft-deletes Vault turn documents under
`__user_dialog/{dialog_id}/`, then removes the index entry. Purge treats
missing collection / missing turn files as success (nothing to delete). A
real vault failure returns **500** with a JSON error body and **keeps the
index entry** so the client can retry. Does not delete `dialog_archive`
memory rows.

**Response 204** on success · **500** if vault purge fails

### `GET /api/agents/{id}/dialogs/search`

Query params: `q` (required), `limit` (default 20).

**Flow:**

1. Vault hybrid search: `collections=["user_dialog"]`, `path_prefix` optional, `q`.
2. Join hits to index entries by `dialog_id` parsed from path.
3. Return list items + `snippet` per hit.

## WebSocket

File: [websocket.go](../internal/api/websocket.go)

Flow:

1. On upgrade, validate the signed agent session token. Its signed `session_id` scopes dialog binding, run ownership, and delivery across replacement sockets.
2. Parse optional `dialog_id` and client-generated `run_id` from inbound JSON.
3. Resolve the dialog before dispatch, register the exact `(agent_id, run_id, dialog_id, session_id)` owner, then set `Envelope.DialogID` and `Envelope.RunID`.
4. Observe correlated output independently of the socket. Disconnect never cancels a run, and the terminal remains queryable for 10 minutes. As a leak-prevention backstop, an active ledger entry that receives no terminal expires after 24 hours.
5. On an untyped final assistant envelope, persist the matching user/assistant turn once. On `cancelled` or `error`, retain the terminal for reconciliation without persisting a completed turn. Stopping or restarting an agent emits a cancellation terminal for every accepted active or queued correlated run before the old agent loop exits.

A run is canceled out of band with:

```http
POST /api/agents/{id}/runs/{run_id}/cancel
Content-Type: application/json

{"dialog_id":"..."}
```

The operation matches the exact `(agent_id, run_id, dialog_id, session_id)` and returns `cancel_requested` or `not_active`. It cancels only that activation; it does not stop or remove the agent. Typed `done: true` side-channel envelopes do not terminate the run.

After reconnecting, the client reconciles an unfinished local run with:

```http
GET /api/agents/{id}/runs/{run_id}?dialog_id=...
```

The owner receives `active`, the retained terminal envelope, or `404` when the run is unknown or expired. Another authenticated session receives the same `404` and cannot inspect or cancel the run.

**Greeting:** unchanged; no dialog.

**Backward compatibility:** clients without `dialog_id` get one dialog per connection via a connection-local session key. Clients without `run_id` can still chat, but their activation is not addressable through the cancellation endpoint.

## SSE

File: [server.go](../internal/api/server.go) (`POST .../message`)

1. `session_key = sse-{uuid}` per request (or per SSE stream if long-lived).
2. Same Binder + Envelope + writer flow as WS.
3. Response streaming unchanged; dialog id may appear in SSE event metadata (optional v1).

## Slack

File: [slack.go](../internal/channel/slack.go)

1. Derive `session_key` from channel + thread.
2. Binder resolve before `a.Send`.
3. No `dialog_id` in Slack payload.

## Active dialog loader

Used by `handleMessageWithSnapshot` / `BuildUserMessage`:

```
turns = DialogLoader.Recent(agentID, dialogID, maxTurns, maxChars)
activeDialogXML = FormatActiveDialog(turns)
```

Reads from Vault turn files (or cache in memory for hot dialog).

## Errors

| Code | When |
|------|------|
| 400 | Invalid `dialog_id` format |
| 403 | `dialog_id` not owned by agent |
| 404 | Expired or missing dialog |
| 503 | Vault write failed (optional: still 200 on send with warning header) |

## Provision changes

Client provisioning / init CLI:


1. Create collection `user_dialog` with `forget_policy` 30d.
2. Grant agent `syscall.dialog.*` in archetype or metadata.

## Implementation checklist

- [ ] `internal/dialog/*` package
- [ ] REST routes + OpenAPI snippet in [api.md](api.md)
- [ ] WS / SSE / Slack hooks
- [ ] `Envelope.DialogID` + briefing slot in `BuildUserMessage`
- [ ] Vault writer + provision `user_dialog`
- [ ] Migration `memories.source`
- [ ] `syscall.dialog.*` tools

## Related

- No Ghost control-plane TTL cron (Vault forget only).
- [dialog-syscall.md](dialog-syscall.md) for agent tools.
