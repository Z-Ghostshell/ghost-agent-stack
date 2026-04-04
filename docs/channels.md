# Channels

Ghost has two channel systems that serve different audiences:

- **External channels** bridge outside platforms (Slack, REST, WebSocket) into a single agent's inbox. One platform thread maps to one agent.
- **In-world shared channels** (`syscall.chat.*`) let multiple agents inside a world talk in named multicast groups. One channel can have many agent members.

Both ultimately deliver messages to the same agent inbox, but the path, membership model, and fan-out behavior differ.

---

## Architecture

```
External Platforms                     Direct Clients
┌─────────────────┐                   ┌──────────────────────────┐
│  Slack            │                   │  REST / SSE / WebSocket   │
│  (Socket Mode)    │                   │  (HTTP)                   │
└────────┬─────────┘                   └────────────┬─────────────┘
         │                                          │
         ▼                                          ▼
┌───────────────────────────────────────────────────────────────────┐
│  api.Server                                                        │
│  ├── External channels (Slack, etc.) started as goroutines         │
│  ├── HTTP mux (REST, SSE, WebSocket handlers)                     │
│  └── /ws/channels/{name} — read-only WebSocket for shared chat    │
└───────────────────────────────────────────────────────────────────┘
         │                                          │
         ▼                                          │
┌───────────────────────────────────────────────────────────────────┐
│  control.Plane                                                     │
│  ├── SendToAgent(id, msg)          — external channel path         │
│  ├── chatHub (chat.Hub)            — in-world shared chat          │
│  │   ├── CreateChannel / SendToChannel / InviteToChannel           │
│  │   ├── deliver() → agent.Send()  (skipped when gated)           │
│  │   └── external subs → dashboard WebSocket                      │
│  └── GetAgent(id) / CreateAgent(ctx, cfg)                         │
└───────────────────────────────────────────────────────────────────┘
         │
         ▼
┌───────────────────────────────────────────────────────────────────┐
│  agent.Agent                                                       │
│  ├── Send(envelope)   → inbox (buffered channel, cap 64)          │
│  ├── Subscribe()      → buffered channel for output               │
│  └── broadcast(env)   → all output subscribers, non-blocking      │
└───────────────────────────────────────────────────────────────────┘
```

Every path into an agent — Slack mention, REST message, WebSocket frame, or shared channel post — ends up as an `Envelope` in the agent's inbox. Every path out — Slack reply, SSE event, WebSocket frame — comes from the agent's subscriber broadcast.

---

## External Channels

External channels bridge an outside platform into a single agent's inbox. Each implementation follows the same `Channel` interface:

```go
type Channel interface {
    Name() string
    Start(ctx context.Context) error
    Stop() error
}
```

`Start` connects to the platform and blocks until the context is cancelled. `Stop` tears down gracefully. Channels are registered on the API server and started as goroutines when the server runs.

A channel owns one concern: bridging an external protocol into the agent's inbox/subscriber model. It doesn't know about LLMs, tools, or memory.

### Subscriber / Broadcast

The agent uses a lock-free fan-out pattern for output delivery. `Subscribe()` creates a buffered channel (capacity 64), `broadcast()` sends to all subscribers non-blocking — if a buffer is full, the message is dropped rather than blocking the agent. See [events.md](events.md) for the full event model and streaming details.

### Envelope & Channel Context

```go
type Envelope struct {
    AgentID    string
    Message    types.Message
    Done       bool
    ChannelCtx *chanctx.ChannelContext
}
```

The `Envelope` carries a message plus routing metadata. The `Done` flag signals the end of a conversation turn.

`ChannelCtx` is optional — it provides a callback for tools to send messages directly to the originating platform. Slack sets it; the REST API does not.

```go
type ChannelContext struct {
    SendMessage func(text string) error
}
```

Stored in Go's `context.Context` via `chanctx.With(ctx, cc)`. Tools like `syscall.channel.send` retrieve it with `chanctx.From(ctx)` to post directly to Slack mid-conversation, without waiting for the full think-act-observe loop to complete.

### Slack

Slack uses **Socket Mode** — an outbound WebSocket from Ghost to Slack's servers. No public URL, no webhook endpoint, no ingress configuration. The Ghost container initiates the connection.

**Inbound flow:**

```
Slack event (mention or DM)
    → handleEvents → dispatch → handleCallback
    → routeToAgent(slackChannel, threadTS, text)
```

`routeToAgent` is where the work happens:

1. Add "eyes" reaction (visual feedback that the agent is thinking).
2. Get agent from control plane (create if first message).
3. Subscribe to agent output.
4. Build `ChannelContext` with `SendMessage` pointing at this Slack channel/thread.
5. Send `Envelope` to agent inbox.
6. Read from subscription until `Done`.
7. Post final reply to Slack (unless `syscall.channel.send` already did it).
8. Upload any file attachments from `/mnt/workspace/`.
9. Remove "eyes" reaction.

**Outbound — two paths:**

- **Explicit:** Agent calls `syscall.channel.send` during tool execution → `ChannelContext.SendMessage` → posts to Slack immediately. Used for progress updates, streaming results, or multi-part responses.
- **Implicit:** Agent's final response is posted by `routeToAgent` after the think-act-observe loop completes. This is the default path when no explicit channel send occurs.

**Thread model:** Slack threads are mapped naturally. The `threadTS` from the triggering event becomes the thread for all replies. Multiple messages in the same thread go to the same agent.

**Configuration:**

```yaml
channels:
  slack:
    enabled: true
    agent_id: player
```

Set in `world-config.yaml`. The `agent_id` determines which agent handles Slack messages. Requires `SLACK_API_KEY` (bot token) and `SLACK_BOT_APP_TOKEN` (Socket Mode app token) in the environment.

### REST API & WebSocket

The API server exposes agent management and messaging over HTTP. See [api.md](api.md) for the full endpoint reference and [events.md](events.md) for streaming protocol details.

Key messaging endpoints:

- `POST /api/agents/{id}/message` — send a message, stream response via SSE
- `GET /ws/agents/{id}` — WebSocket for bidirectional chat

WebSocket connections support `ChannelCtx` callbacks (`channel.send`, `channel.file_attach`) for real-time progress and attachments. WebSocket is the primary interface for `ghostctl chat` and programmatic clients.

**Greeting short-circuit.** When a WebSocket message has `type: "greeting"` or empty/whitespace-only `content`, the handler returns the agent's `greeting.md` text directly without entering the inbox or LLM pipeline. See [prompt-structure.md](prompt-structure.md) for the full greeting flow.

### Adding a New External Channel

Implement the `Channel` interface:

1. `Name()` — return a unique name.
2. `Start(ctx)` — connect to the platform, route messages to agents via the control plane.
3. `Stop()` — disconnect.

Register it with `server.RegisterChannel(ch)` before `server.Run()`. The pattern is always the same: receive from the platform → envelope → agent inbox → subscribe → broadcast → send back to the platform.

---

## In-World Shared Channels (`syscall.chat.*`)

Shared channels are named multicast groups that live inside a world. Unlike external channels (one platform → one agent), a shared channel has N agent members and every message carries sender attribution.

### How It Works

`chat.Hub` is a per-world registry of `SharedChannel` structs. The control plane creates it at boot and wires a `DeliverFunc` callback that calls `agent.Send()`:

```go
p.chatHub = chat.NewHub(
    func(agentID, senderID, senderName, channelName, content string) {
        a, ok := p.GetAgent(agentID)
        if !ok { return }
        a.Send(&agent.Envelope{
            AgentID: senderID,
            Message: types.Message{
                Role:    "user",
                Content: fmt.Sprintf("[#%s from %s] %s", channelName, senderName, content),
            },
        })
    },
    resolveTeam,
    agentName,
)
```

When agent A calls `syscall.chat.send` on a channel with members {A, B, C}:

1. The message is appended to the channel's ring buffer history (capacity 1000).
2. External subscribers (dashboard WebSocket) receive the message.
3. If the channel is **not gated**: the `deliver()` callback sends the message as an `Envelope` to B's and C's inboxes (not A's). Each delivery is formatted as `[#ChannelName from SenderDisplayName] content`.
4. If the channel is **gated**: step 3 is skipped entirely — no inbox delivery.

### Syscall Tools

| Tool | Description |
|------|-------------|
| `syscall.chat.create` | Create a named channel. Supports `skip_creator`, `gated`, `members`, `team_id`. |
| `syscall.chat.send` | Post a message to a channel. Sender must be a member. |
| `syscall.chat.invite` | Add an agent to a channel. Creator only. |
| `syscall.chat.remove` | Remove an agent from a channel. Creator only. |
| `syscall.chat.list` | List channels the calling agent belongs to. |
| `syscall.chat.history` | Read recent messages from a channel (default limit 50). |

### Channel Creation Options

| Option | Default | Description |
|--------|---------|-------------|
| `name` | (required) | Unique channel name. A leading `#` is stripped automatically. |
| `members` | `[]` | Agent IDs to add as initial members. |
| `team_id` | `""` | Team whose members are auto-added. |
| `skip_creator` | `false` | If true, the creator is not added as a member but still owns invite/remove. Use for moderator-created rooms where the moderator doesn't need every line in their inbox. |
| `gated` | `false` | If true, messages are stored in history but not delivered to member inboxes. See [Gated Channels](#gated-channels). |

### Boot-Time Channels

World config can declare channels that are created automatically after agents boot:

```yaml
shared_chat:
  startup:
    - name: Townfolks
      creator_id: moderator
      gated: true
      members:
        - moderator
        - town-1
        - town-2
        - town-3
```

These are created by `Plane.ensureStartupSharedChannels()` during `BootWorld`. If a channel with the same name already exists, creation is skipped with a warning.

### Dashboard Observation

Any channel can be observed in real time from the dashboard via the `/ws/channels/{name}` WebSocket endpoint. This is a read-only external subscription that receives all messages regardless of gated mode. It does not affect agent inboxes.

---

## Gated Channels

### The Problem

A shared channel with N agent members delivers every message to N-1 inboxes. Each delivery can wake an agent via ghost whisper, which may post a reply, triggering another N-2 deliveries. With 8+ agents on a channel, this produces:

- **Fan-out storms** — exponential message amplification.
- **Stale context** — parallel activations race each other; an agent's memory may not include messages that were posted milliseconds earlier by a peer.
- **Redundant traffic** — multiple agents say equivalent things because they don't see each other's lines before posting.

Ghost whisper and `calling.md` are soft (prompt-level) gates that LLMs can ignore. Even when respected, each agent's context window lags the real channel state during concurrent activations.

### The Solution

A **gated** channel suppresses inbox delivery. Messages are still stored in the ring buffer history and pushed to external subscribers (dashboard WebSocket), but the `deliver()` loop is skipped — no agent inboxes are touched.

A moderator agent then controls participation by sending `syscall.ask` to each agent in turn. The agent reads `syscall.chat.history` for full context, posts to the channel, and replies to the moderator when done. Since `syscall.ask` is serialized (one agent, wait for reply), this guarantees ordered, non-overlapping discussion where every speaker sees everything that came before.

```
Moderator                           Gated Channel              Agent A
    │                                     │                        │
    ├── syscall.chat.send ───────────────►│ (stored, no delivery)  │
    │   "Discussion open"                 │                        │
    │                                     │                        │
    ├── syscall.ask ──────────────────────┼───────────────────────►│
    │   "Your turn. Read #ch, post,       │                        │
    │    reply done."                     │                        │
    │                                     │◄── chat.history ───────┤
    │                                     │                        │
    │                                     │◄── chat.send ──────────┤
    │                                     │    "My thoughts..."    │
    │◄────────────────────────────────────┼──── reply "done" ──────┤
    │                                     │                        │
    ├── syscall.ask → Agent B ...         │                        │
```

### When to Use Gated Mode

- **3+ agent members** on a channel — fan-out storms become significant.
- **Structured discussion** where speaking order matters.
- **Any world channel that is "open table" / "public square"** — the moderator controls the floor.

### When NOT to Use

- **Two-agent conversations** — use `syscall.ask` directly.
- **Broadcast-only announcements** — if no agent replies in the channel, a non-gated channel or `syscall.broadcast` is simpler.
- **High-frequency real-time chat** — gated mode is for structured, turn-based discussion.

### Moderator Open-Mic Skill

The `moderator-open-mic` shared skill (in `architect/skills/`) documents the full pattern: round-robin turns, selective addressing, batch rounds, and the moderator-side and agent-side contracts. Any moderator-style archetype can acquire it via `syscall.skill.acquire`.

### Warning for World Designers

**If you create a shared channel with 3+ agent members, you almost certainly need a moderator and gated mode.** Without gating, every `syscall.chat.send` fans out to every member's inbox. Ghost whisper may suppress some wakes, but you will still see redundant activations, stale-context replies, and wasted compute. Use `gated: true` at creation and coordinate via `syscall.ask`.

---

## External vs In-World Channels — Comparison

| | External Channels | In-World Shared Channels |
|---|---|---|
| **Purpose** | Bridge outside platforms to agents | Agent-to-agent group communication |
| **Examples** | Slack, REST, WebSocket | `Townfolks`, `mafia-night` |
| **Membership** | One platform → one agent (`agent_id`) | N agents per channel (explicit members) |
| **Delivery** | `control.SendToAgent` → inbox | `chat.Hub.deliver` → inbox (skipped if gated) |
| **Fan-out** | 1:1 (one message, one agent) | 1:N-1 (one message, all other members) |
| **Output** | Agent subscriber → platform | `syscall.chat.send` → channel history + members |
| **Observation** | Platform-native (Slack thread, WS) | Dashboard: `/ws/channels/{name}` |
| **Gated mode** | N/A | Yes — suppress inbox delivery |
| **Config** | `channels.slack` in world config | `shared_chat.startup` in world config |
| **Tools** | `channel.send`, `channel.handoff` | `syscall.chat.send`, `syscall.chat.history`, etc. |

---

## Files

| File | Role |
|------|------|
| `internal/channel/channel.go` | `Channel` interface for external channels |
| `internal/channel/slack.go` | Slack Socket Mode implementation |
| `internal/chanctx/chanctx.go` | `ChannelContext` for per-request callbacks |
| `internal/api/server.go` | HTTP server, REST handlers, SSE streaming |
| `internal/api/websocket.go` | WebSocket handler for agent chat |
| `internal/api/channel_ws.go` | WebSocket handler for shared channel observation |
| `internal/agent/agent.go` | `Subscribe`, `Unsubscribe`, `broadcast`, `Send` |
| `internal/chat/hub.go` | `Hub` — shared channel registry, delivery, gated mode |
| `internal/tools/syscall_chat.go` | `syscall.chat.*` tool implementations |
| `internal/config/worldcfg.go` | `WorldCfgSharedChat`, `WorldCfgStartupChannel` (incl. `Gated`) |
| `internal/control/control.go` | `ensureStartupSharedChannels`, `chatHub` wiring |
