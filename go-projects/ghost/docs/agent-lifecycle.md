# Agent Lifecycle

This document defines the lifecycle model for agents in the Ghost engine: the two agent types, their states, the operations that move them between states, and the boot sequence that ties everything together.

---

## Agent Types

### Persistent

Declared in `world-config.yaml`. Booted automatically with the world. The config file is the source of truth — if the agent is removed from the config, it won't start on the next boot.

```yaml
agents:
  - id: ops-admin
    name: Stella
    archetype: ops-admin
```

- **Kind**: `persistent`
- **Cannot be deleted** — only stopped or cleaned.
- **Always restarts** with the world via `BootWorld()`.

### Dynamic

Created at runtime via the REST API, CLI (`ghostctl create`), or `syscall.agent.create`. Persisted in the database so they survive restarts when running.

- **Kind**: `dynamic` (default when kind is unspecified)
- **Can be deleted** — removes the database record permanently.
- **Restarts on boot** only if status was `running` or `idle` when the server shut down.

---

## States

An agent is always in one of three states:

| State     | In memory | In DB | Heartbeat/Ghost Whisper | Inbox (chat/WS) | Restores on boot               |
|-----------|-----------|-------|------------------------|------------------|---------------------------------|
| `running` | yes       | yes   | yes                    | yes              | yes (dynamic via BootFromStore) |
| `idle`    | yes       | yes   | **no**                 | yes              | yes (as idle, via BootFromStore)|
| `stopped` | no        | yes   | no                     | no               | no                              |

```
             create / boot
    ┌──────────────────────────────┐
    │                              ▼
    │                         ┌─────────┐
    │          ┌──stop────────│ running │────delete──────┐
    │          │              └─────────┘   (dynamic     │
    │          │               ▲     │      only)        │
    │          │               │    idle                  │
    │          │               │     │                    │
    │          │              start   ▼                   │
    │          │               │  ┌──────┐               ▼
    │     ┌─────────┐         └──│ idle │          [destroyed]
    │     │ stopped │◄──stop─────┴──────┘
    │     └─────────┘              │
    │          │                   └──delete (dynamic only)──► [destroyed]
    │          └──delete (dynamic only)──► [destroyed]
    └──────────────────────────────────────────────────────
```

### Idle state

Idle agents remain loaded in memory and continue to process inbox messages (WebSocket, chat, direct `syscall.ask`). However, the heartbeat/Ghost Whisper loop is paused — idle agents do **not** autonomously pick up tasks or trigger LLM loops.

This is useful for agents that should remain reachable for direct interaction but should not consume LLM resources proactively (e.g. when a business account has depleted its token credits).

---

## Operations

### create

Creates a new dynamic agent from an archetype and starts it immediately.

- Inserts a record in the database with `status: running`.
- Runs the full pipeline: resolve config dir → load markdown → create LLM provider → build tools → start goroutine.
- If an agent with the same ID already exists and is running, returns the existing instance (no-op).

**Surfaces**: `POST /api/agents`, `ghostctl create`, `syscall.agent.create`

### start

Resumes a stopped agent or activates an idle agent.

- If the agent is idle (in memory), transitions it to `running` and persists the status change.
- If the agent is stopped, looks up the record in the database and re-runs the creation pipeline (same as create), updating status to `running`.
- If already running, returns the existing instance (no-op).
- If not found, returns an error.

**Surfaces**: `POST /api/agents/{id}/start`, `ghostctl start`, `syscall.agent.start`

### stop

Unloads the agent from memory. Preserves all data (memory, skills, database record).

- Cancels the agent's context, shuts down the sandbox executor and all toolbox executors.
- Removes the agent from the in-memory map.
- Sets database status to `stopped`.
- The agent will NOT be auto-restored on next server boot.
- Works from both `running` and `idle` states.
- Idempotent if the agent is already unloaded: a store record is marked `stopped` and the call succeeds. Missing from both memory and store is still an error.

**Surfaces**: `POST /api/agents/{id}/stop`, `ghostctl stop`, `syscall.agent.stop`

### idle

Transitions a running (or already idle) agent to idle (warm standby).

- The agent remains in memory and continues processing inbox messages (WebSocket, chat, `syscall.ask`).
- The heartbeat/Ghost Whisper loop is paused — the agent will not autonomously pick up tasks.
- The idle status is persisted to the database so it survives GitS restarts.
- Emits a `status_change` Pub/Sub event (`old_status: "running", new_status: "idle"`).

**Surfaces**: `POST /api/agents/{id}/idle`, `ghostctl idle`

### clean

Wipes all runtime data for an agent while keeping the record itself. If the agent is running, it is stopped first.

- Deletes all rows from `memories` and `agent_skills` for the agent.
- Resets `last_active_at` on the agent record.
- The agent can be started again afterward with a clean slate.

**Surfaces**: `POST /api/agents/{id}/clean`, `ghostctl clean`

### delete

Permanently removes a dynamic agent. Persistent agents cannot be deleted (returns 403).

- If the agent is running, stops it first.
- Deletes the database record (cascading to memories and skills via foreign keys).
- After deletion, the agent ID is available for reuse.

**Surfaces**: `DELETE /api/agents/{id}`, `ghostctl delete`

---

## Operations Matrix

| Operation  | Persistent agent              | Dynamic agent                    | DB effect                           | Resources                |
|------------|-------------------------------|----------------------------------|-------------------------------------|--------------------------|
| **create** | N/A (managed by config)       | Insert record + start            | Create record, status `running`     | Full pipeline            |
| **start**  | Resume if stopped; activate if idle; no-op if running | Resume if stopped; activate if idle; no-op if running | Set status `running` | Load into memory (or activate in place) |
| **stop**   | Unload from memory            | Unload from memory               | Set status `stopped`                | Free LLM, sandbox        |
| **idle**   | Pause Ghost Whisper           | Pause Ghost Whisper              | Set status `idle`                   | Keep in memory (warm)    |
| **clean**  | Wipe memory + skills          | Wipe memory + skills             | Keep record, reset `last_active_at` | Stop if running/idle     |
| **delete** | **Rejected (403)**            | Stop + remove record             | Delete record                       | Free all resources       |

---

## Boot Sequence

### 1. BootWorld()

Iterates agents declared in `world-config.yaml` and creates each as `kind: persistent`.

- If the agent already has a database record, updates status to `running`.
- If not, inserts a new record.
- The world config is the authoritative source for persistent agents.

### 2. BootFromStore()

Restores dynamic agents with `status: running` or `status: idle` from the database.

- Persistent agents are skipped (already handled by BootWorld).
- Stopped agents are not restored.
- `RestoreAgent` (lazy GET/chat/secrets path) also skips `stopped`. Inspecting a stopped agent must not start it; use `POST /api/agents/{id}/start` to resume.
- Running agents are restored in `running` mode (full heartbeat/Ghost Whisper).
- Idle agents are restored directly in `idle` mode — no spurious `running` event is emitted on boot.
- This ensures dynamic agents survive server restarts in the state they were left in.

---

## Archetype Resolution

Agent config is resolved from the filesystem in this order:

1. `{agents_dir}/{archetype}/` — for persistent agents with config in the agents directory.
2. `{worlds_dir}/{world}/archetype/{archetype}/` — for archetype templates stored at the world level.
3. Falls back to `{agents_dir}/default/` when no archetype directory is found.

The `archetype/` directory inside a world folder contains config templates that are never auto-loaded. They only provide config when an agent is created referencing that archetype name.

---

## API Reference

| Method | Path                           | Description                              |
|--------|--------------------------------|------------------------------------------|
| POST   | `/api/agents`                  | Create a new dynamic agent               |
| GET    | `/api/agents`                  | List all running agents                  |
| GET    | `/api/agents/{id}`             | Get agent details (does **not** restore stopped agents) |
| POST   | `/api/agents/{id}/start`       | Start or resume a stopped agent          |
| POST   | `/api/agents/{id}/stop`        | Stop an agent (preserves data)           |
| POST   | `/api/agents/{id}/idle`        | Set agent to idle (warm standby)         |
| POST   | `/api/agents/{id}/clean`       | Wipe agent data (memory, skills)         |
| DELETE | `/api/agents/{id}`             | Delete a dynamic agent (403 on persistent) |

## CLI Reference

```
ghostctl list              List all agents
ghostctl create <json>     Create a new dynamic agent
ghostctl get <id>          Get agent status
ghostctl start <id>        Start or resume a stopped agent
ghostctl stop <id>         Stop an agent (preserves data)
ghostctl idle <id>         Set agent to idle (warm standby)
ghostctl clean <id>        Wipe agent data (memory, skills)
ghostctl delete <id>       Delete a dynamic agent
ghostctl chat <id>         Interactive chat via WebSocket
```

## Syscall Tools

| Tool                   | Description                                    |
|------------------------|------------------------------------------------|
| `syscall.agent.list`   | List all agents in the world                   |
| `syscall.agent.create` | Create a new dynamic agent from an archetype   |
| `syscall.agent.start`  | Resume a stopped agent                         |
| `syscall.agent.stop`   | Stop an agent (preserves data)                 |
| `syscall.agent.inspect`| Read another agent's memory (read-only)        |

---

## External controller integration

An external controller (typically the product backend that owns the agents) decides *when* agents should be running, idle, or stopped. GitS is reactive — it exposes the REST API and publishes state-change events via Pub/Sub.


### Flow (controller → GitS → Pub/Sub → controller)

1. The **controller** runs a periodic evaluator (for example every ~120s) over strategy, token caps, credits, and business status.
2. When a state change is needed, the controller calls the appropriate GitS API:
   - `POST /api/agents/{id}/start` — resume a stopped agent or activate an idle agent.
   - `POST /api/agents/{id}/stop` — unload the agent from memory (policy violation).
   - `POST /api/agents/{id}/idle` — pause the heartbeat/Ghost Whisper loop (strategy-driven idle).
3. GitS executes the transition and publishes a `status_change` event to Pub/Sub.
4. The controller's Pub/Sub subscriber receives the event and updates its local DB, mapping GitS states to its own statuses, for example:

| GitS state   | Controller status (example) |
|-------------|----------------|
| `running`   | `ACTIVE`       |
| `idle`      | `IDLE`         |
| `stopped`   | `OFFLINE`      |

### Boot recovery

On GitS restart, `BootFromStore()` restores agents to their last persisted state:
- Agents stored as `running` → restored to `running` (full heartbeat).
- Agents stored as `idle` → restored to `idle` (warm standby, no spurious `running` event).
- Agents stored as `stopped` → not restored (stay offline until the controller calls `start`).

This decouples the GitS process lifecycle from the desired agent state, eliminating the start/stop race that occurred when all agents were blindly restarted to `running` on boot.

---

## Files

| File                                | Role                                              |
|-------------------------------------|---------------------------------------------------|
| `pkg/types/types.go`               | `AgentKind`, `AgentStatus` constants              |
| `internal/control/control.go`      | `StartAgent`, `StopAgent`, `IdleAgent`, `CleanAgent`, `DeleteAgent`, `BootWorld`, `BootFromStore` |
| `internal/store/store.go`          | `AgentStore` interface including `CleanData`       |
| `internal/store/pgstore/agent.go`  | PostgreSQL implementation of `AgentStore`          |
| `internal/api/server.go`           | HTTP handlers for all lifecycle operations         |
| `internal/tools/syscall.go`        | `syscall.agent.start` and other agent syscall tools|
| `internal/tools/system.go`         | `SystemContext` with lifecycle callbacks            |
| `cmd/ghostctl/main.go`             | CLI commands                                       |
