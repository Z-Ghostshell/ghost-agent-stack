# Agent Prompt Architecture

This document describes how prompts are built for the agent think-act loop and how **Ghost Whisper** gates tick-driven activation. Implementation lives in `internal/agent/`; world-level content in `architect/worlds/{world}/`.

---

## Overview

Two-stage LLM architecture:

1. **Ghost Whisper** (Stage 1) — World-level. Decides *whether* an agent should wake, sleep, or exit on a tick. No tools. Dedicated small model (`WhisperModel`).
2. **Agent Think-Act** (Stage 2) — Agent-level. Receives a briefing and a message (from Ghost Whisper or from the inbox) and decides *what* to do. Has tools. Full model.

Ghost Whisper answers *when*; the agent answers *what* and *how*.

```
GREETING (WebSocket: type="greeting" or empty content)
  │
  └─ Return greeting.md text directly → no LLM, no inbox, no memory

TICK (heartbeat)
  │
  ├─ Fetch snapshot (tasks, knowledge, memory, goal)
  ├─ needsEvaluation()? No → skip (no LLM)
  │
  └─ Yes → Ghost Whisper (one LLM call, no tools)
        │
        ├─ WAKE  → build user message (briefing + wake msg) → Agent Think-Act
        ├─ SLEEP → optional memory_note → done
        └─ EXIT  → agent.Stop()

INBOX MESSAGE
  │
  └─ Skip Ghost Whisper → fetch snapshot → Agent Think-Act (briefing + "The user says: ...")
```

Three paths. Greetings are resolved at the channel layer and never reach the agent. Inbox messages skip Ghost Whisper and go straight to the agent. Ticks go through Ghost Whisper first.

---

## Greeting (Channel-Level Short-Circuit)

When a WebSocket client connects, the first interaction is typically a greeting — not a question that requires the full LLM pipeline. Greetings are resolved entirely at the channel layer (`internal/api/websocket.go`) and never enter the agent's inbox or trigger an LLM call.

### When it fires

A message is treated as a greeting when **either** condition is true:

- The payload has `type: "greeting"` (explicit request from the client).
- The payload `content` is empty or whitespace-only (implicit — prevents accidental LLM activation on empty messages).

### What happens

1. The WebSocket handler reads `greeting.md` from the agent's resolved archetype config via `a.GreetingText()`.
2. If the greeting text is non-empty after trimming, a `greeting` envelope is serialized and sent back to the client immediately.
3. If no `greeting.md` is configured (or it's empty), the message is silently dropped.
4. **No** `a.Send()`, **no** LLM call, **no** memory write. The agent's main loop never sees the message.

### greeting.md

Each archetype can define a `greeting.md` file alongside `soul.md`, `goal.md`, etc. It supports the same template DSL as other config files (front-matter, `extends`, Go template variables):

```markdown
Hi! I'm {{ .Param.name }}, your {{ .Param.role_title }}.

I build and maintain {{ .Param.domain }} — from creating new sites
to updating content and managing deployments.

Let me know what you need, or ask me about the current state of your site.
```

The greeting text is expanded once at config load time and cached. It is **not** part of the LLM prompt — it appears only in the `MDFiles.Greeting` field, which is documented as "not part of LLM prompt" in `loader.go`.

### Why this matters

Without the greeting guard, an empty or whitespace-only message flows through `a.Send()` into the full think-act loop. The LLM sees `"The user says:\n"` with no content, gets confused, and burns tokens reading knowledge entries or exploring state before timing out. The greeting short-circuit eliminates this class of wasteful activations entirely.

### Files

| File | Role |
|------|------|
| `internal/api/websocket.go` | Greeting detection and `sendGreeting` helper |
| `internal/config/loader.go` | Loads `greeting.md` into `MDFiles.Greeting` |
| `internal/config/template.go` | Template expansion for greeting (same pipeline as other md files) |
| `internal/agent/agent.go` | `GreetingText()` accessor |
| `architect/worlds/{world}/archetype/{name}/greeting.md` | Per-archetype greeting template |

---

## Stage 1: Ghost Whisper

### When it runs

- On each heartbeat tick, **after** a Go pre-filter (`snapshot.needsEvaluation()`) says something may need attention (e.g. pending TODO, INTAKE, or WIP tasks).
- **Not** on inbox messages.

### Inputs

All data is **pre-fetched in Go** (no LLM tool calls):

- **System prompt** — From `architect/worlds/{world}/ghost-whisper.md`. Describes Ghost Whisper's role and the three verdicts (wake, sleep, exit) and the single-line response format.
- **User message** — Built from the **agent snapshot**: goal (from archetype), task queue summary (TODO/WIP counts and titles, finished-today), recent memory, and accessible knowledge (titles/metadata or formatted content as needed).

The snapshot is produced once per tick and reused: Ghost Whisper consumes it for its user message; if the verdict is **wake**, the same snapshot is passed into the agent's think-act loop so knowledge and memory are not fetched again.

### Output

Plain text, **not** JSON. The model returns a single line; the first token is `WAKE`, `SLEEP`, or `EXIT`. For `WAKE`, the remainder of the line (after the first space) is the directive the agent receives. `ParseWhisperVerdict` in `internal/agent/whisper.go` parses this format.

### Configuration

Same `llm.Provider` as the main agent; model and limits are overridden per request (`WhisperModel`, `WhisperMaxTokens`, `WhisperTemperature` in `whisper.go`).

---

## Stage 2: Agent Think-Act

### System prompt (stable, world-level)

Built by `BuildSystemPrompt` in `internal/agent/agent.go`. Contains only world-level rules and tools — no agent-specific identity. Order:

1. **World** — `world.md`. What this world is (e.g. a multi-agent business workspace).
2. **Laws** — `laws.md`. Shared rules (scope, knowledge, tasks, delegation, honesty).
3. **How You Operate** — Fixed text describing the agent-user relationship: you are an AI agent serving a business through a team, end users reach you through channels, you receive a briefing on each activation, etc.
4. **Available Tools** — Human-readable list from `toolSpecs`: `` `name` — description `` for each tool.
5. **Active Skills** — Injected knowledge from currently active skills (if any).

**Not** in the system prompt: agent identity (soul), objective (goal), user context, knowledge, memory, or tasks. These all go in the **user message**.

### User message (per-activation briefing + input)

Built by `BuildUserMessage`. Wraps all agent-specific and dynamic context in a `<briefing>` block, then appends the actual message:

```
<briefing agent="{agent_id}">
<soul>...</soul>
<goal>...</goal>
<agent>...</agent>
<budget>...</budget>              <!-- per-activation AP / iteration / output-token caps + granted tool costs -->
{user.md block, if present}
<tools>...</tools>
<skills>...</skills>
<knowledge>...</knowledge>
<tasks>...</tasks>
<memory>...</memory>              <!-- when global_memory_context: true -->
<active_dialog>...</active_dialog> <!-- when dialog_context: true and dialog_id set -->
</briefing>

{actual message}
```

### Prompt context (`config.md`)

| Key | Default | Effect |
|-----|---------|--------|
| `dialog_context` | `false` | When `true`: DialogBinder, Vault turn persistence, `<active_dialog>` injection, `syscall.dialog.*`, and dialog REST APIs are enabled for this agent. When `false`: full dialog pipeline off (inbound `dialog_id` ignored). |
| `global_memory_context` | `true` | When `true`: inject agent-wide `<memory>` summaries into the briefing. When `false`: omit `<memory>` from the briefing only (Ghost Whisper tick snapshot still includes Recent Memory). |

Chat archetypes used with ghost-agent-app should set `dialog_context: true`. Task-only agents can leave the default.

**Active dialog** — When `dialog_context` is enabled and the inbound envelope carries a `dialog_id` (user WS/SSE/Slack), `BuildUserMessage` adds an `<active_dialog>` block (after `<memory>`, before `</briefing>`) with capped raw turns from the dialog transcript. Whisper, schedule, and channel relay omit this block. With both flags on, user turns get `<memory>` plus `<active_dialog>`. See [dialog.md](dialog.md) and [dialog-schema.md](dialog-schema.md).

**Chat mode** — A dialog may store `mode: chat` (see [dialog-api.md](dialog-api.md)). On those user turns the transport sets `Envelope.DialogMode` and forces the vault tool group off, and it does not prepend vault, note, or folder hints. The loop then uses `BuildChatSystemPrompt` plus `assembleChatUserMessage` instead of the world prompt and `<briefing>`. The chat user message is only `<now>`, `user.md`, and `<active_dialog>`. Note mode (including legacy rows with no mode) keeps the briefing above. Whisper and other internal activations ignore `DialogMode` and still get the full briefing.

When the message comes from an **end user** (inbox), the message section is labeled:

```
The user says:
{raw user message}
```

When the message comes from **Ghost Whisper** (tick/wake) or another internal source, the message is passed through without labeling (e.g. "Process your task queue.").

**Budget** — `<budget>` is assembled from `config.md` limits (`max_action_points`, `max_iterations`, `max_tokens`) plus granted-tool action-point costs (`Registry.ActionCostLines`). It is omitted from `BuildUserMessage` when the caller passes an empty string (tests / loop-cli). The live loop and `GET /api/agents/{id}/briefing` always include it. Mid-run `[budget]` notices (50%/80% AP, 80% iterations, output truncation) are injected as extra `user` messages so Gemini does not overwrite `systemInstruction`. Hitting an AP or iteration cap runs one tool-less wrap-up turn instead of broadcasting a stub.

Same code path for "woken by whisper" and "message from inbox"; the agent does not need to know the source — the `<briefing>` always provides full context.

### Task snapshot formatting

`FormatTaskSnapshot` renders the `TaskSummary` into readable text:

```
### TODO (2)
- [P1] Update Business Profile (task-abc)
- [P0] Initial Agent Team (task-def)

### In Progress (1)
- Build landing page (task-ghi)

Finished today: 3
```

When no task data is available (nil `TaskSummary`), the section is omitted entirely.

### Tools and skills

- **Tools** — Atomic actions. Registered in the tool registry and passed to the LLM as function-calling specs. Also summarized in the system prompt under "Available Tools."
- **Skills** — Compound workflows. When a skill is active, its tools are added to the registry and its usage knowledge is appended under "Active Skills" in the system prompt.

---

## World-level files

Under `architect/worlds/{world}/`:

| File       | Purpose |
|-----------|---------|
| `world.md`| World setting and primitives (knowledge, tasks, channels, memory). First part of every agent's system prompt. |
| `laws.md` | Shared rules (scope, knowledge discipline, task handling, delegation, honesty). Second part of system prompt. |
| `ghost-whisper.md`| Ghost Whisper system prompt: verdicts (wake/sleep/exit), response format. Used only by Ghost Whisper on the tick path. |

Archetype content (`soul.md`, `goal.md`, `tools.md`, `agent.md`, `user.md`) is loaded per agent from the resolved archetype directory; see [design.md](design.md) and [dsl.md](dsl.md).

---

## Data flow: fetch once, use twice

On tick:

1. **Fetch once** — `fetchSnapshot()` fills a snapshot: goal (from config loader), tasks (from `taskSummaryFetcher`), knowledge (from `knowledgeFetcher`), memory (from `memory.Retrieve()`).
2. **Pre-filter** — `snapshot.needsEvaluation()` (e.g. any INTAKE, TODO, or WIP tasks). If false, no Ghost Whisper call, no agent call.
3. **Ghost Whisper** — Snapshot is formatted into the whisper user message. One LLM call.
4. **If wake** — Same snapshot is passed to `handleMessageWithSnapshot`; it is used to build the agent's `<briefing>` (identity, knowledge, tasks, memory) and the agent's message is Ghost Whisper's `wake_message`. No second fetch.

On inbox:

- `handleMessage` calls `fetchSnapshot()` then `handleMessageWithSnapshot`. Ghost Whisper is skipped; snapshot is only used for the agent's briefing and the user's message is labeled with "The user says:".

---

## Why heartbeats but no Ghost Whisper / no "enter the plan"?

You see heartbeat logs every tick but Ghost Whisper never runs and agents never enter think-act from the tick. Two causes:

1. **Pre-filter: `needsEvaluation()`**
   Ghost Whisper runs only when the snapshot has at least one task in INTAKE, TODO, or WIP. Empty queue → no whisper call, no "enter the plan". Heartbeat still fires and logs; the tick then `continue`s.

2. **Control-plane wiring**
   The control plane must supply:
   - **TaskSummaryFetcher** — so the snapshot gets task state (e.g. from the task store). If unset, `snap.Tasks` is always nil and `needsEvaluation()` is always false.
   - **WhisperProvider** — LLM used for Ghost Whisper. If unset, Ghost Whisper no-ops (returns wake with empty message).
   - **World `ghost-whisper.md`** — Ghost Whisper system prompt. If missing, Ghost Whisper no-ops.

So: either wire a task summary fetcher (and ensure agents have tasks that need evaluation) and a whisper provider in the control plane, or the tick will only ever heartbeat and never run Ghost Whisper or think-act.

---

## Summary

- **Greeting** = channel-level, no LLM, no inbox. Returns static `greeting.md` text for `type: "greeting"` or empty-content messages. Zero cost.
- **Ghost Whisper** = world-level, tick-only, no tools, small model. Input: `ghost-whisper.md` + snapshot (goal, tasks, memory, knowledge). Output: plain-text wake/sleep/exit.
- **Agent system prompt** = world + laws + "How You Operate" + tool list + active skills. No agent identity, no knowledge, no memory, no tasks.
- **Agent user message** = `<briefing>` (agent identity + objective + knowledge + task queue + memory) + actual message (labeled "The user says:" for end-user input, or raw for internal activations).
- **Single snapshot per tick** — shared by Ghost Whisper and agent when the verdict is wake; no duplicate fetches.
