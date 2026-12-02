# Event Model & Streaming API

Ghost agents produce output continuously — LLM responses, tool execution results, progress updates, artifacts. This document describes the event types, how they flow through the system, the streaming protocols that deliver them to clients, and the structured event model for external integration.

---

## Core Abstraction: The Envelope

Every piece of agent output is wrapped in an `Envelope`:

```go
type Envelope struct {
    AgentID  string        `json:"agent_id"`
    RunID    string        `json:"run_id,omitempty"`
    Message  types.Message `json:"message"`
    Done     bool          `json:"done,omitempty"`
    Type     string        `json:"type,omitempty"`
    DialogID string        `json:"dialog_id,omitempty"`
}
```

| Field | Purpose |
|-------|---------|
| `AgentID` | Which agent produced this event |
| `RunID` | Client-generated activation identity. All output owned by that activation carries the same value. |
| `Message` | The payload — text, tool result, or attachment metadata |
| `Done` | Marks a terminal or self-contained typed envelope. A turn ends only on an untyped assistant terminal or `type: "cancelled"`; other typed `done` envelopes are side channels. |
| `Type` | Optional typed-envelope discriminator. |
| `DialogID` | Dialog to which the envelope belongs. |

`Envelope` also carries non-serialized execution metadata such as `ChannelCtx`.

The `Message` inside:

```go
type Message struct {
    Role         string       `json:"role"`
    Content      string       `json:"content"`
    ToolName     string       `json:"tool_name,omitempty"`
    CallID       string       `json:"call_id,omitempty"`
    ToolCalls    []ToolCall   `json:"tool_calls,omitempty"`
    Attachments  []Attachment `json:"attachments,omitempty"`
    Timestamp    time.Time    `json:"timestamp"`
}
```

Roles: `"user"`, `"assistant"`, `"system"`, `"tool"`.

---

## Event Types

The system produces four categories of runtime events, each at a different level of the stack.

### 1. Agent Envelopes

The primary event unit. Produced by the agent's think–act–observe loop and broadcast to all subscribers.

| When | Role | Content | Done |
|------|------|---------|------|
| LLM final response (no more tool calls) | `assistant` | The agent's text response | `true` |
| LLM error | `assistant` | `"Error: ..."` | `true` |
| Tool execution result | `tool` | `"[tool_name] output..."` | `false` |
| Max iterations / action points reached | `assistant` | Wrap-up handoff (fallback: `"Reached maximum tool iteration limit."` / `"Reached maximum action point limit."`) | `true` |

A completed conversation turn produces zero or more tool and typed side-channel envelopes followed by exactly one untyped `assistant` envelope with `Done: true`. An interrupted turn instead ends with exactly one `cancelled` envelope and skips ordinary completion, TTS, memory save, and completed-turn persistence.

#### Typed envelopes

An optional `Type` field marks envelopes the client renders specially rather than as ordinary chat. Most carry `DialogID` so the client routes them to the right thread — the exception is a turn started by the scheduler, which has no originating dialog (see `reminder_report` below).

| `type` | Emitted when | `Message.Content` | Client behavior |
|--------|--------------|-------------------|-----------------|
| `greeting` | WS connect / empty message | `greeting.md` text | Greeting bubble. No LLM ran. |
| `transcript` | Server-side STT resolved a voice clip | Recognized text | Rewrites the last voice bubble in place. |
| `vault_proposal` | `syscall.vault.propose` succeeded | Proposal JSON | Proposal card; nudges the pending-edits rail. |
| `canvas_card` | `syscall.canvas.push` succeeded | `{canvas, cards[]}` JSON | Appends cards to a canvas. **Produces no chat bubble.** |
| `canvas_doc` | `syscall.canvas.set` succeeded | `{canvas, markdown, code?, language?}` JSON | Replaces a document canvas body (optional code pad). **Produces no chat bubble.** |
| `reminder_report` | `syscall.reminder.report` succeeded | `{report_id, schedule_id, label, markdown, due_at, late, tz}` JSON | Opens the report view. **Produces no chat bubble.** |
| `channel` | In-world channel relay | Channel message | Channel bubble. |
| `cancelled` | A user interrupted the matching active or queued run | Empty assistant message | Clears run-local busy/streaming state without creating a normal assistant turn. |

A client interrupts a correlated run with `POST /api/agents/{id}/runs/{run_id}/cancel` and `{ "dialog_id": "..." }`. Cancellation matches both IDs, is idempotent, and does not stop the agent. The response status is `cancel_requested` when the run was claimed or `not_active` when completion, another cancellation, or removal already won. Disconnecting a transport does not cancel a run.

`reminder_report` is the one typed envelope that is **not** the source of truth: the tool has already written a `reminder_reports` row by the time it is broadcast, so a dropped envelope costs only the live popup — the app collects unread reports from `/api/reminder-reports` on launch. It also has an empty `DialogID`, because the turn was started by the scheduler rather than by a user message; that is why it routes to a view instead of a thread. See [reminders.md](reminders.md).

`canvas_card` and `canvas_doc` are deliberately envelope-only — there is no matching `EventKind`, because canvas updates are transient UI for a live assist session, not an auditable record. Contrast `vault_proposal`, which emits both. See [tools.md](tools.md) § Syscall — Canvas.

To add a typed envelope: broadcast it from the agent loop (see the `syscall.vault.propose` case in `internal/agent/agent.go`), widen the client union in `ghost-agent-client-core/src/chat/types.ts`, add a branch to `applyEnvelope` in `dialogInbox.ts`, and decide its hydrate/merge semantics there.

```
[tool] → [typed side channel, done=true] → [assistant, done=true]
                                           or [cancelled, done=true]
```

Consumers must keep reading through typed side-channel envelopes even when their `Done` field is true. Only an untyped final assistant envelope or a `cancelled` envelope terminates the activation.

### 2. Toolbox Stream Events (NDJSON)

When a workspace tool runs via a remote toolbox container, the `/exec-stream` endpoint produces line-by-line NDJSON events:

```go
type streamEvent struct {
    Type       string     `json:"type"`
    Line       string     `json:"line,omitempty"`
    ExitCode   int        `json:"exit_code,omitempty"`
    DurationMs int64      `json:"duration_ms,omitempty"`
    Artifacts  []artifact `json:"artifacts,omitempty"`
    Error      string     `json:"error,omitempty"`
}
```

| Type | Meaning |
|------|---------|
| `"stdout"` | One line of stdout from the running command |
| `"done"` | Command finished. Carries `exit_code`, `duration_ms`, optional `artifacts` and `error`. |

These are internal events — they flow between the toolbox container and the Ghost engine, not to external clients. The `RemoteExecutor` consumes them and translates the final result into a `sandbox.Result`.

### 3. Sandbox Progress Events

A thin wrapper used by `StreamingRunner` to relay individual lines from a running command:

```go
type ProgressEvent struct {
    Line string
}
```

`WorkspaceTool` receives these via the `onProgress` callback during `RunStream`. Each line is parsed for human-readable summaries and optionally forwarded to the originating channel (e.g., Slack) via `ChannelCtx.SendMessage`.

### 4. Cursor Workspace Stream Events

When workspace tools run Cursor-style agents, stdout is a JSON stream with its own event format:

```go
type cursorStreamEvent struct {
    Type       string `json:"type"`
    Subtype    string `json:"subtype,omitempty"`
    ToolCall   *struct { ... } `json:"tool_call,omitempty"`
    ResultText string `json:"result,omitempty"`
    IsError    bool   `json:"is_error,omitempty"`
}
```

| Type | Subtype | Meaning |
|------|---------|---------|
| `"tool_call"` | `"started"` | A tool began executing (includes description, command) |
| `"tool_call"` | `"completed"` | A tool finished (includes exit code) |
| `"result"` | — | Final result text or error |

`ParseCursorStreamLine` extracts human-readable summaries from these events. Thinking deltas, token deltas, and other noise are filtered out — only actionable events are propagated.

---

## Structured Event Model

Separate from the runtime `Envelope`, a dedicated `Event` struct (`pkg/types/event.go`) provides a structured, queryable record of every significant agent action. Every `Envelope` broadcast also emits an `Event` into the event store.

```go
type EventKind string

const (
    EventKindMessage       EventKind = "message"
    EventKindToolCall      EventKind = "tool_call"
    EventKindToolResult    EventKind = "tool_result"
    EventKindSkillAcquire  EventKind = "skill_acquire"
    EventKindSkillDrop     EventKind = "skill_drop"
    EventKindArtifact      EventKind = "artifact"
    EventKindTaskStart     EventKind = "task_start"
    EventKindTaskComplete  EventKind = "task_complete"
    EventKindRunCancelled  EventKind = "run_cancelled"
    EventKindStatusChange  EventKind = "status_change"
    EventKindHeartbeat     EventKind = "heartbeat"
    EventKindError         EventKind = "error"
)

type EventImportance int

const (
    ImportanceLow    EventImportance = 0  // heartbeats, debug
    ImportanceNormal EventImportance = 1  // tool calls, messages
    ImportanceHigh   EventImportance = 2  // task completions, artifacts, errors
)

type Event struct {
    ID         string            `json:"id"`          // UUID v7 (time-sorted)
    AgentID    string            `json:"agent_id"`
    Archetype  string            `json:"archetype,omitempty"`
    Kind       EventKind         `json:"kind"`
    Importance EventImportance   `json:"importance"`
    Timestamp  time.Time         `json:"timestamp"`
    Data       map[string]any    `json:"data"`        // kind-specific payload
    ParentID   string            `json:"parent_id,omitempty"` // links sub-actions to a task
    Metadata   map[string]string `json:"metadata,omitempty"`  // extensible labels
}
```

### Event Data Payloads (by kind)

| Kind                           | `data` fields                                                |
| ------------------------------ | ------------------------------------------------------------ |
| `message`                      | `role`, `content`, `done`                                    |
| `tool_call`                    | `tool_name`, `call_id`, `params`                             |
| `tool_result`                  | `call_id`, `tool_name`, `output`, `exit_code`                |
| `artifact`                     | `file_path`, `file_name`, `mime_type`, `size`                |
| `task_start`                   | `task_description`, `trigger` (tick / inbox / condition)     |
| `task_complete`                | `task_description`, `result_summary`, `artifact_ids[]`       |
| `run_cancelled`                | `run_id`, `dialog_id`                                        |
| `skill_acquire` / `skill_drop` | `skill_name`                                                 |
| `status_change`                | `old_status`, `new_status`                                   |

### ParentID Chaining

When `handleMessage` begins, a `task_start` event is emitted. All subsequent `tool_call`, `tool_result`, `message` events within that invocation carry `parent_id` pointing to the `task_start` event. When the invocation completes (Done=true), a `task_complete` event is emitted with the same parent. This gives external systems a tree of sub-actions per task.

---

## Event Store

Package: `internal/events`

- **Interface**: `Store` with `Append(event)`, `Query(filter) -> []Event`, `Subscribe(filter) -> chan Event`
- **Implementation**: In-memory ring buffer (configurable, default 50k events) with optional write-ahead log to `data/events/events.jsonl`.
- **Query filters**: agent_id(s), kind(s), min_importance, time_range (since/until), parent_id, limit/cursor.
- The `Store` is wired into the control plane. Agents emit events via an `Emitter` interface injected as a dependency, keeping `internal/agent` decoupled from storage.

```go
type Filter struct {
    AgentIDs      []string
    Kinds         []EventKind
    MinImportance EventImportance
    Since         time.Time
    Until         time.Time
    ParentID      string
    Limit         int
    Cursor        string  // opaque pagination token (event ID)
}

type Store interface {
    Append(ctx context.Context, event *types.Event) error
    Query(ctx context.Context, filter Filter) ([]types.Event, string, error)
    Subscribe(ctx context.Context, filter Filter) (<-chan *types.Event, func())
}

type Emitter interface {
    Emit(ctx context.Context, event *types.Event)
}
```

---

## Event Flow

### End-to-End Path

```
Client (REST / WebSocket / Slack)
    │
    │  Envelope{Message{role: "user", content: "..."}}
    ▼
agent.Send(env) → inbox (buffered chan, cap 64)
    │
    ▼
agent.Run() main loop
    │  select { case env := <-inbox }
    ▼
handleMessage(ctx, env)
    │
    │  THINK–ACT–OBSERVE LOOP:
    │
    ├── LLM.Chat() → response
    │     │
    │     ├── no tool calls → broadcast(assistant, done=true)
    │     │
    │     └── tool calls →
    │           ├── executeToolTraced(call) → ToolResult
    │           ├── broadcast(tool, done=false)
    │           └── append result → back to LLM
    │
    ▼
broadcast(env) → all subscriber channels
    │
    ├──► SSE client:    fmt.Fprintf(w, "data: %s\n\n", json)
    ├──► WebSocket:     conn.WriteMessage(TextMessage, json)
    └──► Slack:         routeToAgent posts to thread
```

### Tool Streaming Path (Workspace Tools)

When a workspace tool runs through a remote toolbox container _and_ the request came from a channel with `ChannelCtx`:

```
WorkspaceTool.Execute()
    │
    ├── executor implements StreamingRunner? AND ChannelCtx present?
    │       │
    │       ▼
    │   RunStream(ctx, command, onProgress)
    │       │
    │       ├── POST /exec-stream → toolbox container
    │       │   ← NDJSON: {"type":"stdout","line":"..."}
    │       │   ← NDJSON: {"type":"done","exit_code":0,...}
    │       │
    │       ▼ (per stdout line)
    │   onProgress(ProgressEvent{Line})
    │       │
    │       ▼
    │   ParseCursorStreamLine(line) → human-readable summary
    │       │
    │       ▼
    │   ChannelCtx.SendMessage(summary)
    │       → posts to Slack mid-conversation
    │
    └── else: executor.Run() (blocking, no mid-stream delivery)
```

This dual path means:
- **With ChannelCtx** (Slack, future Discord): Real-time progress updates posted directly to the conversation thread as the tool runs.
- **Without ChannelCtx** (REST SSE, WebSocket): The tool result arrives as a single `tool` envelope after execution completes.

---

## Pub/Sub Mechanism

The agent uses a lock-free fan-out pattern for output delivery.

### Subscriber Lifecycle

```go
sub := agent.Subscribe()   // creates buffered chan (cap 64), adds to subscriber map
defer agent.Unsubscribe(sub)  // removes from map, closes channel

for env := range sub {
    // process event
    if env.Done { break }
}
```

### Broadcast Semantics

```go
func (a *Agent) broadcast(env *Envelope) {
    a.mu.RLock()
    defer a.mu.RUnlock()
    for ch := range a.subscribers {
        select {
        case ch <- env:
        default:
            // buffer full — drop, don't block
        }
    }
}
```

**Non-blocking fan-out.** If a subscriber's buffer is full, the message is dropped with a warning log. A slow Slack upload never stalls the agent. A crashed WebSocket client doesn't affect other listeners.

**Multiple concurrent subscribers.** The same agent can be watched by SSE, WebSocket, Slack, and inter-agent `syscall.ask` calls simultaneously. Each gets its own independent channel.

**Buffer size: 64.** Chosen to absorb bursts from rapid tool execution cycles. A typical think–act–observe turn produces 2–20 envelopes (one per tool call plus the final response).

---

## Streaming Transports

### SSE (Server-Sent Events)

**Route:** `POST /api/agents/{id}/message`

The primary HTTP streaming protocol. Client sends a message, server responds with a stream of events.

**Wire format:**
```
data: {"agent_id":"player","message":{"role":"tool","content":"[tool.cli] ok","timestamp":"..."}}\n\n
data: {"agent_id":"player","message":{"role":"assistant","content":"Done.","timestamp":"..."},"done":true}\n\n
```

**Headers:**
```
Content-Type: text/event-stream
Cache-Control: no-cache
Connection: keep-alive
```

**Flow:**
1. Parse agent ID and message body from request.
2. Subscribe to agent output.
3. Send envelope to agent inbox.
4. Stream each broadcast envelope as `data: <json>\n\n`, flushing after each write.
5. Break on `Done: true`.

SSE is unidirectional — one request, one streamed response. For multi-turn conversation, send a new `POST` per message.

### WebSocket

**Route:** `GET /ws/agents/{id}`

Persistent bidirectional connection. Used by `ghostctl chat` and programmatic clients.

**Client → Agent:**
```json
{"content": "What's happening?"}
```

Optional multimodal fields (same frame): `images` (array of `{ "data": "<base64>", "mime_type": "..." }`), `audio` (same shape; e.g. `audio/wav`, `audio/webm`), `repo_context`, `type` (`"greeting"` requests the canned greeting). Empty `content` with no images/audio triggers the greeting path; audio-only messages include `audio` so they are handled as a normal user turn.

**Agent → Client:**
```json
{"agent_id":"player","message":{"role":"assistant","content":"...","timestamp":"..."},"done":true}
```

**Two goroutines per connection:**
- **Read loop:** Parses JSON frames (`content`, optional `images`, `audio`, etc.), wraps in `Envelope`, sends to `agent.Send()`.
- **Write loop:** Reads from the subscriber channel, marshals to JSON, writes to the WebSocket.

**No ChannelCtx.** WebSocket clients don't receive mid-tool progress updates via `syscall.channel.send`. All output arrives through the subscriber broadcast.

### Toolbox NDJSON

**Route:** `POST /exec-stream` (on toolbox-server, port 9090)

Internal protocol between the Ghost engine and toolbox containers. Not exposed to external clients.

**Content-Type:** `application/x-ndjson`

**Wire format:**
```
{"type":"stdout","line":"Processing item 1/50..."}
{"type":"stdout","line":"Processing item 2/50..."}
{"type":"done","exit_code":0,"duration_ms":3420,"artifacts":[{"path":"/mnt/workspace/player/output.png","size":245760,"mime_type":"image/png"}]}
```

Each line is a complete JSON object. The stream ends with a `"done"` event carrying the final exit code, duration, and any artifacts produced.

---

## Event API

Endpoints in `internal/api/events.go`:

### REST (historical queries)

```
GET /api/events?agent_id=X&agent_id=Y&kind=tool_call&kind=artifact
    &importance=2&since=2025-01-01T00:00:00Z&until=...&limit=50&cursor=...
```

Returns `{ "events": [...], "next_cursor": "..." }`

### WebSocket (real-time stream)

```
GET /ws/events?agent_id=X&agent_id=Y&kind=task_complete&importance=1
```

Streams JSON `Event` objects in real-time. Filters are applied server-side. This is the primary integration point for external systems like BizApp.

### SSE (alternative real-time)

```
GET /api/events/stream?agent_id=X&kind=artifact&importance=2
```

Same filter semantics as WebSocket but over SSE for clients that prefer HTTP.

---

## Artifact Propagation

Artifacts (images, videos, reports) flow through the event model as `Attachment` metadata — never as inline binary data.

```go
type Attachment struct {
    FilePath string `json:"file_path"`
    FileName string `json:"file_name"`
    MimeType string `json:"mime_type"`
    Size     int64  `json:"size,omitempty"`
}
```

**Flow:**
```
toolbox-server response (artifacts[])
    → sandbox.Result.Artifacts
    → types.ToolResult.Artifacts
    → accumulated as pendingAttachments during tool loop
    → types.Message.Attachments on the final Done envelope
    → agent.Envelope
    → Channel (Slack uploads file from /mnt/workspace/)
```

Artifacts are accumulated across all tool calls in a turn and attached to the final `Done` envelope. Binary data lives on the `/mnt/workspace` volume — the event stream carries only metadata (path, size, MIME type). Channels read the files from `/mnt/workspace/` for delivery. See [agent-workspace.md](agent-workspace.md) for the workspace layout.

---

## Optional External Event Publishing

GitS can optionally push events to an external message bus. Configured at server startup and does not change the core event flow.

### NATS JetStream (recommended)

- Lightweight, single binary, Go-native, supports pub/sub + durable consumers + key-value store
- Subjects follow `gis.events.{agent_id}.{kind}` pattern -- subscribers use wildcards (`gis.events.*.task_complete`)
- Durable consumers allow BizApp Processor to resume from where it left off after restart
- JetStream provides persistence, replay, and at-least-once delivery

### Configuration

```
GIS_NATS_URL=nats://localhost:4222   # enables NATS publisher
GIS_NATS_STREAM=GIS_EVENTS           # JetStream stream name (default)
```

### Publisher Interface

```go
type Publisher interface {
    Publish(ctx context.Context, event *types.Event) error
    Close() error
}
```

Implementations: `NATSPublisher`, `NoopPublisher` (default). The `StoreEmitter` calls both `Store.Append()` and `Publisher.Publish()` for every event.

### Alternatives Considered

| Option             | Pros                                     | Cons                                                     |
| ------------------ | ---------------------------------------- | -------------------------------------------------------- |
| **Redis Streams**  | Familiar, fast, consumer groups          | Extra dependency, less Go-native                         |
| **Google Pub/Sub** | BizApp already has client                | Cloud-only, higher latency for local dev, couples to GCP |
| **Kafka**          | Industry standard, great for high volume | Overkill for this scale, heavy ops                       |

---

## Serialization

| Context | Format | Notes |
|---------|--------|-------|
| SSE | `data: <json>\n\n` | Standard SSE framing, one envelope per event |
| WebSocket | JSON text frame | One envelope per frame |
| Toolbox stream | NDJSON | One `streamEvent` per line, `\n` delimited |
| Agent ↔ Agent (`syscall.ask`) | In-process Go channels | No serialization — pointer passing |
| `ChannelCtx` field | `json:"-"` | Never serialized. Request-scoped, in-process only. |
| `RawModelTurn` field | `json:"-"` | Provider-specific LLM response. Never leaves the agent. |

---

## BizApp Integration

### System Architecture

```
                                  +-----------------+
                                  |  User Browser   |
                                  +--------+--------+
                                           |
                          REST             |           WebSocket chat
                    +-----+----------------+-----------------+
                    |                                        |
            +-------v--------+                     +---------v---------+
            | BizApp API     |                     | Ghost API         |
            | (FastAPI)      |                     | (Go HTTP/WS)      |
            +---+-------+----+                     +----+----------+---+
                |       |                               |          |
    1. POST     |       | Read              3. WS       |          |
    /api/agents |       |                   /ws/events  |          |
                |       |                               |     Event Store
            +---v-------v----+                     +----v----------+---+
            |  PostgreSQL    |<----4. Write------+ | BizApp Processor   |
            +----------------+                     +--------------------+
                                                          |
                                                   NATS (optional)
```

### Interaction Flows

**A. Business creation (BizApp API -> GitS)**

1. User calls `POST /api/v1/business` on BizApp
2. BizApp creates `Business`, `Agent`, `Artifact`, `MarketingMetrics` rows in PostgreSQL
3. For each agent, BizApp calls `POST /api/agents` on GitS with `{"id": "<biz_id>-<agent_key>", "archetype": "<agent_key>"}`
4. GitS returns the agent ID; BizApp stores `gis_agent_id` on the Agent row

**B. Event processing (GitS -> BizApp Processor)**

The BizApp Processor is a separate container that:

1. Connects to GitS WebSocket `/ws/events` (or NATS if available) for all agents belonging to active businesses
2. Filters for high-importance events (`task_complete`, `artifact`, `status_change`)
3. Updates BizApp PostgreSQL accordingly:
   - `task_complete` with artifacts -> update `Artifact` row (status=READY, content/url)
   - `status_change` -> update `Agent` row status
   - `artifact` -> create or update `Artifact` row

**C. Direct user chat (User Browser -> GitS)**

1. User opens chat in the BizApp UI
2. Frontend establishes WebSocket to GitS directly: `ws://<gits-host>/ws/agents/<gis_agent_id>`
3. BizApp API provides the GitS agent ID and `gis_chat_url` to the frontend via the agents endpoint
4. Chat flows directly between browser and GitS -- BizApp is not in the hot path
5. The Processor still sees these interactions via the event stream

---

## Design Decisions

**Why `Done` flag instead of closing the channel?** Subscribers can outlive a single turn. A WebSocket client stays subscribed across multiple messages. The `Done` flag marks turn boundaries without tearing down the subscription.

**Why non-blocking broadcast?** The agent must never block on output delivery. A slow consumer (uploading to Slack, network-congested WebSocket) could stall the entire think–act–observe loop and waste LLM tokens. Dropping messages is preferable to blocking.

**Why buffer size 64?** A single tool iteration typically produces 1–2 envelopes (tool result + optional intermediate text). With a max of 10 iterations, a full turn produces at most ~20 envelopes. 64 provides headroom for concurrent tool calls and burst scenarios.

**Why two streaming paths for tools?** SSE and WebSocket deliver events _after_ each tool completes (via the subscriber broadcast). But some tools run for minutes (image generation, long CLI pipelines). Channels with `ChannelCtx` get real-time progress _during_ execution via `SendMessage`. This prevents the user from staring at a silent Slack thread for two minutes.

**Why NDJSON for toolbox, SSE for clients?** Toolbox is an internal protocol between containers — NDJSON is simpler and requires no framing overhead. Client-facing SSE follows browser conventions and works with standard `EventSource` APIs. Different layers, different trade-offs.

**GitS is agnostic.** GitS provides a generic event API. It does not know about BizApp, business models, or user accounts. Any external system can subscribe.

**BizApp is the consumer.** BizApp decides which agents to create (from archetypes), which events to care about, and how to map GitS events into its domain.

**Processor isolates concerns.** The BizApp Processor runs as a separate container so the API server stays fast and stateless. It can crash, restart, and catch up independently.

**Direct chat avoids the middleman.** The frontend opens a WebSocket directly to GitS for real-time chat, keeping latency minimal. The Processor captures the same interactions via the event stream for bookkeeping.

---

## Open Decisions

- **NATS vs direct WebSocket**: NATS adds durability and fan-out but is an extra dependency. The WebSocket event API is always available. Recommendation: ship WebSocket-based event API first, add NATS as an optional backend when scale demands it.
- **Event store backend**: Start with in-memory + file WAL. If historical query volume grows, migrate to SQLite or a time-series DB later.
- **Processor vs in-process**: The processor is designed as a separate container to isolate concerns. An alternative is running it as a background task in the FastAPI process, but the separate container is cleaner for independent scaling and crash isolation.

---

## Files

### GitS

| File | Role |
|------|------|
| `pkg/types/types.go` | `Message`, `Attachment`, `ToolCall`, `ToolResult`, `ChatChunk` |
| `pkg/types/event.go` | `Event`, `EventKind`, `EventImportance`, `NewEventID()` |
| `internal/agent/agent.go` | `Envelope`, `Subscribe`, `Unsubscribe`, `broadcast`, `handleMessage`; injected `Emitter` for structured events |
| `internal/events/store.go` | `Store`, `Emitter`, `Filter` interfaces |
| `internal/events/memory.go` | In-memory ring buffer with WAL and subscriber fan-out |
| `internal/events/emitter.go` | `StoreEmitter` (Store + Publisher bridge) |
| `internal/events/nats.go` | `NATSPublisher` for JetStream |
| `internal/events/noop.go` | `NoopPublisher` (default) |
| `internal/api/server.go` | SSE streaming in `sendMessage`, route registration |
| `internal/api/events.go` | `/api/events`, `/api/events/stream`, `/ws/events` handlers |
| `internal/api/websocket.go` | WebSocket read/write loops |
| `internal/chanctx/chanctx.go` | `ChannelContext` for mid-tool platform delivery |
| `internal/sandbox/sandbox.go` | `ProgressEvent`, `StreamingRunner` interface |
| `internal/toolbox/remote.go` | `RemoteExecutor.RunStream`, NDJSON consumption |
| `internal/tools/workspace.go` | `WorkspaceTool.Execute` — dual-path streaming logic |
| `internal/tools/streamparse.go` | `ParseCursorStreamLine` — cursor event summarization |
| `internal/control/control.go` | Initializes `MemoryStore` + `StoreEmitter`, passes emitter to agents |
| `cmd/toolbox-server/main.go` | `handleExecStream` — NDJSON production |
| `cmd/ghost/main.go` | NATS publisher wiring from `GIS_NATS_URL` env |

