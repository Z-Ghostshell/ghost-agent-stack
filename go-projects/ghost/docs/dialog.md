# Dialog (ADR)

**Status:** Accepted (implemented; gated per agent via `dialog_context` in `config.md`)
**Scope:** Ghost engine + ghost-agent-app v1. Beats and Foundation dialog bodies are out of scope.

## Summary

**Dialog** is a server-authoritative, user-initiated conversation thread. It is distinct from **memory** (agent-scoped longitudinal summaries in Postgres). Dialog bodies live in a GhostVault `user_dialog` collection with a per-collection retention policy; a lightweight index on the agent DataDir enables fast listing. The agent sees the **active dialog** as raw recent turns in the briefing (`<active_dialog>`), while memory remains a dual-feed, source-tagged distillation layer.

Related specs:

| Doc | Contents |
|-----|----------|
| [dialog-schema.md](dialog-schema.md) | Index JSON, Vault paths, envelopes, briefing slot |
| [dialog-syscall.md](dialog-syscall.md) | `syscall.dialog.*` and memory `source` tagging |
| [dialog-api.md](dialog-api.md) | HTTP, WS/SSE/Slack binding, DialogBinder, Vault writer |
| [../../ghostvault/docs/retention-forget-policy.md](../../ghostvault/docs/retention-forget-policy.md) | Vault TTL / forget worker |

## Problem

Today:

- **ghost-agent-app** keeps one linear chat per `agent_id` in `localStorage`; no thread switcher.
- **Ghost** persists only **memory summaries** per agent (`memories` table), not full transcripts. Per-activation tool-loop history is ephemeral. Whisper, schedule, and channel activations share the same memory stream with user chat.

There is no way to separate “this thread with the user” from “that thread” or from automated activations in the LLM context.

## Decision

Introduce **dialog** as a first-class Ghost concept with the properties below. The engine implements Binder, APIs, briefing injection, and Vault persistence; each archetype opts in with `dialog_context: true` in `config.md` (default `false`). ghost-agent-app dialog rail is the primary client.

## Concepts

### Dialog

- Ordered user/assistant turns for one conversation thread.
- Metadata: `dialog_id`, `source` (`ws` | `sse` | `slack`), title, timestamps, `expires_at`, `consolidated_at`, vault path prefix.
- Created for **all user entry points** via a uniform **DialogBinder** (see [dialog-api.md](dialog-api.md)).
- **Not** used for Ghost Whisper, schedule, inter-agent inbox, or in-world channel fan-out ([channels.md](channels.md)).

### Memory (extended, not replaced)

- Still agent-scoped in Postgres ([storage.md](storage.md) § memories).
- **Dual-feed, source-tagged:**
  - `source = "turn"` — existing per-successful-activation `saveMemory` (all activation types).
  - `source = "dialog_archive"` — agent-driven consolidation of one or more dialogs via `syscall.dialog.consolidate_mark`.
- Periodic LLM memory consolidation ([consolidate.go](../internal/agent/consolidate.go)) may weight `dialog_archive` over `turn` in a future prompt revision.

### Active dialog in briefing

- `<active_dialog>` slot in `BuildUserMessage` ([prompt-structure.md](prompt-structure.md), [dialog-schema.md](dialog-schema.md)), inside `<briefing>` after `<memory>`.
- Only when `dialog_context: true` in the archetype `config.md`.
- Injects **raw recent N turns** of the active dialog (capped by turn count and token budget).
- Empty when the inbound envelope has no `dialog_id` (whisper, schedule, channel relay).

## Architecture

```mermaid
flowchart TB
  subgraph entry [User entry points]
    WS[ghost-agent-app WS]
    SSE[POST /api/agents/:id/message SSE]
    Slack[Slack bridge]
  end
  subgraph ghost [Ghost engine]
    Binder[DialogBinder]
    Idx[dialogs/index.json]
    Writer[Backend Vault writer]
    Brief[BuildUserMessage]
    Tools[syscall.dialog.*]
    Mem[(memories source-tagged)]
  end
  subgraph vault [GhostVault]
    Coll[user_dialog collection]
    Forget[Retention forget worker]
  end
  WS --> Binder
  SSE --> Binder
  Slack --> Binder
  Binder --> Idx
  Binder --> Writer
  Writer --> Coll
  Binder --> Brief
  Brief --> AgentLoop[Agent think-act]
  AgentLoop --> Mem
  AgentLoop --> Tools
  Tools --> Coll
  Tools --> Idx
  Forget --> Coll
```

## Activation boundaries

| Activation | `dialog_id` | `<active_dialog>` | `saveMemory` source |
|------------|-------------|-------------------|---------------------|
| User via WS | Yes | Yes | `turn` |
| User via SSE | Yes | Yes | `turn` |
| User via Slack | Yes | Yes | `turn` |
| Ghost Whisper | No | No | `turn` |
| Schedule, inter-agent inbox, channel relay | No | No | `turn` |
| Agent `syscall.dialog.consolidate_mark` | N/A | N/A | `dialog_archive` |
| Greeting | N/A | N/A | N/A |

## Storage

| Artifact | Location |
|----------|----------|
| Dialog index | `{DataDir}/dialogs/index.json` per agent ([dialog-schema.md](dialog-schema.md)) |
| Turn bodies | GhostVault `user_dialog/{dialog_id}/...` in the agent’s tenant |
| Memory rows | Postgres `memories` (+ new `source` column) |

Dialog transcripts are **not** in Ghost Postgres. One tenant per ghost-agent install user today; `user_dialog` sits beside collections like `notes`.

## Lifecycle

```mermaid
stateDiagram-v2
  [*] --> active: first user turn with new session key
  active --> active: more turns
  active --> consolidatedPartial: consolidate_mark
  consolidatedPartial --> active: more user turns
  active --> expired: Vault forget policy
  consolidatedPartial --> expired: Vault forget policy
  expired --> [*]: bodies hard-deleted
```

- **TTL:** Sliding window — **last activity + 30 days** (default
  `DialogTTLSeconds`). Enforced by GhostVault document `expires_at` + forget
  worker ([retention-forget-policy.md](../../ghostvault/docs/retention-forget-policy.md)).
  Each turn bumps the index `ExpiresAt` and renews all turn documents under
  the dialog path prefix. Ghost does not run a dialog delete cron.
- **Consolidation:** Agent-driven, proactive. Important content should be in memory before expiry.
- **Loss-on-expiry:** Accepted if never consolidated. No pre-TTL wake of stopped agents.

## Search (v1)

- Recent list: volume index.
- Full-text: Ghost API → Vault hybrid search on `user_dialog` + index join ([dialog-api.md](dialog-api.md)).

## Decision log

| Topic | Choice |
|-------|--------|
| Dialog vs memory | New dialog; memory agent-wide |
| LLM context | `<active_dialog>` raw turns + caps |
| Storage | Volume index + Vault `user_dialog` |
| TTL | Last-activity sliding window + Vault forget policy |
| Consolidation | Agent via `syscall.dialog.*`; loss-on-expiry OK |
| Memory feeds | Dual-feed `turn` / `dialog_archive` |
| Entry points | WS, SSE, Slack via DialogBinder |
| Vault writes | Backend writer with per-agent `GHOST_VAULT_KEY` |
| Client | Ghost authoritative; ghost-agent-app dialog rail |

## Out of scope (v1)

- Beats / Foundation dialog bodies.
- In-world channel chat as dialogs.
- DataDir cleanup on agent delete (pre-existing orphan).
- Implementation of Vault retention worker and Ghost code paths (this ADR is spec-only until build tickets land).

## Implementation order

1. GhostVault retention/forget policy ([retention-forget-policy.md](../../ghostvault/docs/retention-forget-policy.md)).
2. Ghost: schema + migration for `memories.source`; DialogBinder; backend Vault writer; briefing slot; HTTP + `syscall.dialog.*`.
