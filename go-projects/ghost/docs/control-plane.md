# Control Plane

The control plane is the orchestrator. It boots worlds, creates agents, builds tool registries, manages lifecycles, and wires everything together. It is the single point where Foundation capabilities (LLM, sandbox, toolbox) meet Akasha entities (agents, memory, skills).

Nothing reaches an agent except through the control plane. Nothing leaves an agent except through the subscriber pattern the control plane sets up.

---

## Architecture

```
                         ┌──────────────────────────────────────┐
                         │           control.Plane              │
                         │                                      │
                         │  ┌────────────┐  ┌───────────────┐  │
                         │  │ llmRegistry │  │ tokenTracker  │  │
                         │  └────────────┘  └───────────────┘  │
                         │  ┌────────────┐  ┌───────────────┐  │
                         │  │skillCatalog│  │  worldState    │  │
                         │  └────────────┘  └───────────────┘  │
                         │                                      │
                         │  agents: map[string]*managedAgent    │
                         └──────────────────┬───────────────────┘
                                            │
              ┌─────────────────────────────┼─────────────────────────────┐
              │                             │                             │
              ▼                             ▼                             ▼
    ┌──────────────────┐      ┌──────────────────┐      ┌──────────────────┐
    │  managedAgent     │      │  managedAgent     │      │  managedAgent     │
    │  ├── agent.Agent  │      │  ├── agent.Agent  │      │  ├── agent.Agent  │
    │  ├── executor     │      │  ├── executor     │      │  ├── executor     │
    │  ├── wsExecutors  │      │  ├── wsExecutors  │      │  ├── wsExecutors  │
    │  ├── skillTools   │      │  ├── skillTools   │      │  ├── skillTools   │
    │  └── cancel       │      │  └── cancel       │      │  └── cancel       │
    └──────────────────┘      └──────────────────┘      └──────────────────┘
```

The plane holds shared infrastructure (LLM registry, skill catalog, world state, token tracker) and a map of managed agents. Each managed agent bundles the running agent with its sandbox executor, toolbox executors, and lifecycle controls.

---

## Startup Sequence

### 1. New(ctx, cfg)

Creates the plane with shared infrastructure:

- **LLM Registry** — registers Gemini, OpenAI, and Anthropic providers, each wrapped in `TracedProvider` for automatic OTel spans.
- **Skill Catalog** — merges skill definitions from `paths.skills`, optional `paths.skills_extra`, then `{paths.worlds}/{world}/skills` (later roots override the same skill name; missing dirs are skipped).
- **Token Tracker** — per-agent, per-model usage counters.

No agents are created yet. The plane is inert until `BootWorld` is called.

### 2. BootWorld()

Activates a world:

1. Load world metadata from `architect/worlds/{name}/` — reads `world.md`, `laws.md`, `ghost-whisper.md` (all optional).
2. Create world state (`world.NewState`) in `data/world/`, backed by `state.json`.
3. Seed state from `cfg.WorldState` (initial key-value pairs from `world-config.yaml`).
4. Iterate `cfg.Agents` and instantiate each from its archetype in `architect/agents/`.

### 3. Agent Creation

For each agent in the manifest, `CreateAgent` runs a deterministic pipeline:

```
Resolve config directory
    → Load markdown files (soul, goal, tools, agent, user)
    → Parse agent.md (provider, model, temperature, interval)
    → Resolve LLM provider from registry
    → Create memory store
    → Create sandbox executor with cgroup limits
    → Build tool registry
    → Create agent
    → Start goroutine (config watcher + agent loop)
```

This pipeline is the same whether the agent is booted with the world or created at runtime via the API or `syscall.agent.create`.

---

## Config Resolution

Agents resolve config from archetypes in this priority order:

1. `{agents_dir}/{archetype}/` — global agent archetypes
2. `{worlds_dir}/{world}/archetype/{archetype}/` — world-level archetype templates
3. `{agents_dir}/default/` — fallback

Within a config directory, the control plane loads five markdown files: `soul.md`, `goal.md`, `tools.md`, `agent.md`, `user.md`. The `config.Loader` reads them once at creation and watches for changes via `fsnotify`. World-level files `world.md`, `laws.md`, and `tools.md` are merged into every agent's system prompt via `BuildSystemPrompt`. `ghost-whisper.md` is loaded separately and used only for the Ghost Whisper tick path, not the system prompt.

### Hot-Reload

The `config.Loader` wraps loaded markdown files behind an `atomic.Pointer`. When `fsnotify` detects a write or create event in the config directory:

1. Reload all markdown files from disk.
2. Atomically swap the pointer.
3. Notify registered listeners.

The agent reads config on every tick via `loader.Get()`. No locking, no blocking. An architect can edit `soul.md` or `goal.md` while agents are running, and changes take effect on the next message.

---

## Tool Registry

The tool registry is built per-agent from `tools.md`. This is where the agent's capabilities are decided — what it can do in the world.

### Build Pipeline

```
ParseToolsMD(tools.md)
    → Enabled tools      → register each (tool.cli, tool.browser, workspace.read, etc.)
    → System tools        → register syscalls (agent.list, agent.stop, etc.)
    → Toolbox references  → load manifest, create WorkspaceTools
    → Skill sections      → inject as static knowledge in prompt
```

### Default Tools

If `tools.md` has no `## Enabled Tools` or `## Toolbox` section, the agent gets `tool.cli` and `tool.browser` by default — a minimal but capable set.

### Always-Registered Tools

The following tools are registered for every agent regardless of `tools.md`:

- **Skill syscalls** — `syscall.skill.list`, `syscall.skill.acquire`, `syscall.skill.drop`. Every agent can manage its own skills.

### Channel Tools (opt-in)

Declare `channel` in the archetype tools list to enable the channel tool group. These tools let agents interact with the external channel (Slack, Discord, etc.) that triggered the activation.

| Tool | Purpose |
|------|---------|
| `channel.send` | Post a standalone message to the originating channel thread. Each call sends a separate message, independent of the final response. Useful for progress updates or multi-part replies. |
| `channel.file_attach` | Attach a workspace file to the response. Path is either under `/mnt/workspace/` or relative to the workspace. Only the Slack channel uploads the bytes — WebSocket clients get metadata only, so prefer the vault for app deliverables. See [tools.md](tools.md#channel). |
| `channel.handoff` | Transfer the conversation to another agent. Subsequent messages in the thread are rerouted to the target agent. |

### System Tools

Agents with a `## System Tools` section in `tools.md` get system tools. The control plane builds a `SystemContext` with callbacks into the plane itself:

| Callback | What it does |
|----------|--------------|
| `Agents()` | List all running agents |
| `StopAgent(id)` | Stop an agent |
| `CreateAgent(ctx, cfg)` | Start a new agent |
| `InspectMemory(id)` | Read another agent's memory (read-only) |
| `TokenStats()` | Aggregated token usage |
| `SendToAgent(id, msg)` | Send a message to another agent |
| `BroadcastToAll(msg)` | Message all agents |

These callbacks close over the control plane, giving system tools access to the full agent management API without exposing the plane directly.

### Toolbox Loading

For each toolbox reference in `tools.md`, the loader:

1. Reads the `toolbox.yaml` manifest.
2. Checks `toolboxAllowed(name)` against the world config's toolbox enable/disable list.
3. Probes `http://toolbox-{name}:9090/healthz` — if reachable, creates a `RemoteExecutor` (Docker mode).
4. If not reachable, falls back to a local `sandbox.Executor` using the manifest's `workspace` section.
5. Creates `WorkspaceTool` instances for each declared tool (or a filtered subset).

Toolbox tools appear in the registry as `{toolbox}.{tool}` (e.g. `universe.multimodal-cli`).

---

## Agent Lifecycle

### Create

`CreateAgent(ctx, cfg)` runs the full pipeline and starts the agent goroutine. Returns the agent for immediate subscription or message delivery.

### Run

Each agent runs in its own goroutine: `configLoader.Watch(done)` in one goroutine, `agent.Run(agentCtx)` in another. The config watcher and agent loop share a cancellation context.

### Stop

`StopAgent(id)` logs the agent out of the world — cancels its context, shuts down the sandbox executor (cleaning up cgroups), and shuts down any toolbox executors. The agent is removed from the active map, but its data directory (memory, skills) persists. Re-creating the same agent ID resumes with existing data.

### Shutdown

`Shutdown()` stops all agents, shuts down all executors, and flushes the token tracker. Called on SIGINT/SIGTERM.

---

## Sandbox Defaults

The control plane applies default sandbox limits via `applyDefaultSandboxLimits()`. Archetypes can declare custom limits and privilege level in `agent.md` (`privileged: true`, `memory_mb`, `cpu_percent`, `max_pids`). The control plane also sets the agent's workspace directory to `0700` permissions and sets `HOME` to that directory.

See the Safety section in [design.md](design.md) for the full resource limit table, deny-list, and namespace roadmap.

---

## World Config

The runtime configuration (`world-config.yaml`) determines what actually runs:

```yaml
world: world0
server:
  addr: :2368
  log_level: info
  shutdown_timeout: 30s
paths:
  data: data
  agents: architect/agents
  skills: architect/skills
  worlds: architect/worlds
agents:
  - id: player
    archetype: sarah-secretary
  - id: sysadmin
    archetype: sysadmin
channels:
  slack:
    enabled: true
    agent_id: player
toolboxes:
  universe:
    enabled: true
  devtools:
    enabled: true
world_state:
  some_key: initial_value
```

Optional `paths.skills_extra` is a list of additional skill catalog directories; merge order is `skills`, then `skills_extra`, then `{worlds}/{world}/skills` (each step can override skill names from earlier roots).

Archetypes in `architect/agents/` are static templates. The world config selects which archetypes are instantiated and with what identity. The same archetype can be used multiple times with different IDs and names.

### Agent Count Expansion

The config supports `count` for spawning multiple instances of the same archetype:

```yaml
agents:
  - id: worker
    archetype: researcher
    count: 5
```

This expands to `worker-01` through `worker-05`, each with independent state but shared config.

---

## Files

| File | Role |
|------|------|
| `internal/control/control.go` | `Plane` struct, `New`, `BootWorld`, `CreateAgent`, `buildToolRegistry` |
| `internal/config/loader.go` | `Loader`, `MDFiles`, `fsnotify` hot-reload |
| `internal/config/agentmd.go` | `ParseAgentMD` — provider, model, temperature, interval |
| `internal/config/tools.go` | `ParseToolsMD` — enabled tools, system tools, toolbox refs |
| `internal/config/worldcfg.go` | `LoadWorldCfg` — runtime world config |
| `internal/config/world.go` | `LoadWorld` — world definition from architect dir |
| `internal/world/state.go` | `State` — shared KV store backed by `state.json` |
| `internal/skills/catalog.go` | Skill catalog loader |
| `internal/usage/` | Token usage tracker |
| `cmd/ghost/main.go` | Wires everything: OTel init → Plane.New → BootWorld → Server.Run |
