# Ghost in the Shell (GitS)

The **Ghost engine** is implemented in Go. It runs thousands of AI agents on a single host. **GitS** (Ghost in the Shell) is the framework around that engine: each agent has a personality, a purpose, rules, and tools. Agents think, act, observe, and remember. They wake themselves up when the world changes. They can talk to each other.

**Module**: `github.com/Z-Ghostshell/ghost-agent-stack/ghost`

**Open source**: [github.com/Z-Ghostshell/ghost-agent-stack](https://github.com/Z-Ghostshell/ghost-agent-stack)

Background: [philosophy.md](philosophy.md)

---

## Why GitS exists

### Inspiration

**OpenClaw** was among the first serious attempts to put **open-source agentic power** in reach of everyone. That effort mattered: it proved the category and gave people something real to build on.

While working with that model, a structural mismatch kept showing up: **OpenClaw orients around one agent to carry the whole load.** In day-to-day work—and in teams—**problems are decomposed across many people**: parallel responsibility, handoffs, specialization. A single “do everything” agent does not map cleanly onto that reality.

GitS is a **fresh stack** from that insight: **live**, **lightweight**, and **well-crafted**—many agents, clear roles, and composition by configuration rather than one monolithic mind.

### Principles

- **Live** — Manifests and archetypes **hot reload**; behavior is not frozen at compile time.
- **Lightweight** — One **goroutine per agent**, not one container per agent; cheap ticks until something needs an LLM.
- **Well-crafted** — Boundaries between the **Go engine**, **authored material**, and **extensions** stay explicit.

---

## The design spine

Read this section first; the rest of `design.md` and the linked docs spell out behavior and APIs.

1. **Agents and tools** — An **agent** is an autonomous actor; **tools** are how it does anything. That pairing is the beginning.

2. **System call** — A **pair** of surfaces—**authored system** (markdown archetypes, prompts, goals, laws) and **machine config** (`config.md`, world YAML, privilege lists). The **machine** half is the **syscall** boundary: it decides which **`syscall.*`** tools exist and what may reach the **control plane**. The **authored** half is what the LLM sees. Together they let an agent **describe** its world and **invoke** the engine **through system calls**, not by baking behavior into a hard-coded loop. **System call** (this pairing) means prose + syscall wiring, not logic hidden in a binary.

3. **Knowledge** — Agents **exchange durable learning** inside a world: shared entries with **ACL**, distinct from per-agent **memory**.

4. **Agent graph** — Those pieces stay **loosely coupled**, so you can describe **who works with whom**, which tools apply, and how a **world** runs—**from data**. The **world loop** (rules, roster, what runs) is **not hard-coded**; it is loaded and can be **hot-reloaded**.

5. **Ghost Whisper** — The **heartbeat / agent loop** in the spirit of *Ghost in the Shell*: a small LLM step that decides whether to **wake** for full work, **sleep**, or **exit**; how to respond when **informed**; and when to run **background** work such as **memory consolidation**. Whisper **nudges** the agent; together with think–act–observe, it is how the fleet behaves coherently.

6. **Extensions** — Everything above is the **core**. On top: **tasks** (observable work and responsibility split across agents), **channels** (WebSocket, Slack, **world channel** agent↔agent), **skills** (instruction bundles in the spirit of OpenClaw and similar systems), **DSL** and **snippets** for writing manifests clearly, **workspace** management (sandbox + GitHub and external tooling), plus **secrets**, **scheduler** / clock-driven wake, and other operational hooks.

---

## World lifecycle (idle vs boot-time)

Ghost can start **idle** (HTTP + Postgres up; no agents, no scheduler) or with a **boot-time world** from a YAML file.

- **CLI**: `--world-config <path>` (and deprecated `--config` alias). If neither flag nor `GHOST_CONFIG` is set, the process uses **idle** `WorldCfg` (empty `world` / `world_id`, no agents).
- **Runtime load**: Admin APIs under `/api/admin/worlds/` list configs (`GHOST_CONFIG_DIR`, default `config` or `/app/config` in Docker), **load** a YAML (relative path, `.yaml`/`.yml` only, no `..`), and **unload** the current world. Load requires no active world; unload stops the scheduler, stops all agents, clears shared chat channels, and resets the plane to idle paths.
- **Plane**: `Plane.WorldLoaded()` gates world-scoped HTTP handlers; **503** with `code: "world_not_loaded"` when idle. `GET /api/agents` returns `[]` when idle; `GET /healthz` stays **200**.
- **Scheduler**: Started after boot and after load-world; **cancelled** on unload.
- **Slack**: Registered at startup when the boot-time world enables Slack; **runtime** `load`/`unload` stops Slack channels and may register a new Slack client when the loaded YAML enables it.

Full walkthrough (admin APIs, env vars, idle HTTP contract, Docker): [world-loader.md](world-loader.md).

---

## Concept index

Use this table to jump into the doc that matches a concept. It is the same map the marketing site summarizes.

| Concept | Role | Primary docs |
|---------|------|----------------|
| Prompts, greetings, tick vs inbox | Authored half of the system-call pairing → assembled prompt | [prompt-structure.md](prompt-structure.md) |
| Ghost Whisper | Wake / sleep / exit, consolidation path | [whisper.md](whisper.md) |
| Tools, syscalls, `config.md` / `tools.md` | Agent × tool surface | [tools.md](tools.md) |
| Skills | Acquire / activate / drop, `SKILL.md` | [skills.md](skills.md) |
| Knowledge | Shared entries, ACL | [knowledge.md](knowledge.md) |
| Storage | Postgres vs files, dirs, GCS | [storage.md](storage.md) |
| Agent lifecycle | Boot, persistent vs dynamic, delete/stop | [agent-lifecycle.md](agent-lifecycle.md) |
| Tasks | Work items, API, observability | [api.md](api.md) (tasks), [tools.md](tools.md) (`syscall.task.*`), [events.md](events.md) |
| Workspace | Layout, mounts, artifacts | [agent-workspace.md](agent-workspace.md), [artifact-system.md](artifact-system.md) |
| HTTP, WebSocket, SSE | External and dashboard integration | [api.md](api.md) |
| Scheduler | Time-based wake, `schedules` | [scheduler.md](scheduler.md) |
| Channels | Slack, world channel behavior | [channels.md](channels.md) |
| Events | Envelopes, propagation | [events.md](events.md) |
| Control plane | Startup, registries, world load/unload | [control-plane.md](control-plane.md) |
| Dynamic world load | Idle boot, admin load/unload, `world_not_loaded` HTTP | [world-loader.md](world-loader.md) |
| DSL & snippets | Archetypes, `extends`, templates | [dsl.md](dsl.md) |
| Git / devtools | Repo tooling from workspace | [git_repo.md](git_repo.md) |
| LLM providers | Backends | [llm-providers.md](llm-providers.md) |
| Observability | OTel / Langfuse | [observability.md](observability.md) |
| Reporting | Token usage | [report.md](report.md) |
| Toolbox | Containers and local CLI execution | [toolbox-containers.md](toolbox-containers.md), [tool-cli.md](tool-cli.md) |
| Dev CLIs | Whisper/loop and skill helpers | [loop-cli.md](loop-cli.md), [skill-cli.md](skill-cli.md) |

---

## The agent

The following subsections implement the **design spine** (agents, tools, system call, knowledge, whisper, extensions).

An agent is a goroutine with personality, purpose, rules, and tools. It runs a **tick loop** (heartbeat + optional Ghost Whisper + inbox) and a **think–act–observe** loop when there is work.

### Configuration (markdown archetypes)

An archetype is a directory of markdown files, typically:

```
{archetype}/
├── soul.md, goal.md, agent.md, config.md   # identity, purpose, ops prose, machine config
├── user.md (optional), greeting.md (optional)
```

World-level files (`world.md`, `laws.md`, `tools.md`, `ghost-whisper.md`) apply to all agents in that world. `config.md` is parsed by `ParseAgentMD` and is not pasted into the LLM body.

Archetype resolution order: `{agents_dir}/{archetype}/` → `{worlds_dir}/{world}/archetype/{archetype}/` → `{agents_dir}/default/`. Parameterization uses the template DSL in [dsl.md](dsl.md).

**Prompt construction** (system vs user briefing, tags, hot reload) is specified in [prompt-structure.md](prompt-structure.md).

### Tick and inbox

Each tick, the agent either handles the **heartbeat** path (snapshot → optional Ghost Whisper → maybe think–act) or **one** inbox message — not both in the same iteration.

- **Ghost Whisper** runs when `needsEvaluation()` is true (tasks in INTAKE/TODO/WIP) **or** when `config.md` sets a non-empty `tick_message`. See [whisper.md](whisper.md).
- **Schedules** (`schedule.at` / `schedule.cron`) are stored in Postgres and delivered as synthetic inbox messages by a **Scheduler** goroutine ([scheduler.md](scheduler.md)).

Tick interval is configurable per agent (`interval` in `config.md`); idle ticks stay cheap Go work only.

### Ghost Whisper (summary)

Small LLM call on the heartbeat path: verdict `WAKE` / `SLEEP` / `EXIT`, plain text (not JSON). Reuses the agent’s `llm.Provider` with a fixed whisper model and caps; skipped if `ghost-whisper.md` is missing. On failure, the runtime defaults to wake so agents do not stall.

Full protocol, prompts, observability: [whisper.md](whisper.md).

### Think–act–observe

When handling an inbox or whisper wake, the agent loads config (atomic pointer + optional fsnotify reload), memory, and tools, then loops (bounded iterations): **THINK** (LLM + tool calls) → **ACT** (registry) → **OBSERVE** (append results) until the model returns text without tools or hits the cap.

### Memory

Conversation summaries are stored per agent in the **`memories`** PostgreSQL table (`DATABASE_URL` is required). Old entries are pruned by token budget.

**Memory consolidation** (optional, `consolidation_interval` in `config.md`) periodically distills older entries via an LLM pass and `MemoryStore.Consolidate`, keeping the most recent turns verbatim. Uses the same whisper-style model as Ghost Whisper; requires a configured whisper provider.

Details and fallback paths: [storage.md](storage.md).

### Knowledge

World-scoped shared entries in PostgreSQL with **per-agent ACL** (`knowledge_access`). Entry **IDs are stable slugs** (e.g. `company-handbook`), not opaque UUIDs. Read/write syscalls enforce permissions.

Comparison to memory, skills, and goals: [knowledge.md](knowledge.md) (*Comparison with Other Context Mechanisms*).

---

## Tools, skills, toolbox

- **Tools** — Everything the agent does goes through named tools. **Regular** tools run in the sandbox; **`syscall.*`** tools hit the control plane and are gated by privilege groups and overrides in `config.md` / `world-config.yaml`. **`syscall.skill.*`** is always available. Full tables and channel tools: [tools.md](tools.md).
- **Skills** — Runtime-acquired knowledge + optional toolbox bindings; catalog under `architect/skills/`, state in Postgres (`agent_skills`) (`syscall.skill.list` / `acquire` / `activate` / `drop`). [skills.md](skills.md).
- **Toolbox** — Containerized or local CLI execution via `toolbox.yaml` and `RemoteExecutor`. [toolbox-containers.md](toolbox-containers.md), [tool-cli.md](tool-cli.md).
- **Artifacts** — Binary outputs stay on disk; metadata flows through responses and events. [events.md](events.md), [agent-workspace.md](agent-workspace.md), [artifact-system.md](artifact-system.md).

### Skill activation and token discipline

`syscall.skill.acquire` persists ownership and registers toolbox tools; **`syscall.skill.activate` returns the full `SKILL.md` body** as a tool result on every call ([skills.md](skills.md)). That text is appended to the thread and re-sent on later model rounds, so **repeated `activate` for the same skill in one run** multiplies input tokens.

**Operational discipline (no engine change):**

- **Acquire** stable skills once; **activate once per skill per think–act run** before first use of that skill’s tools, then batch dependent calls in the same run.
- Do not interpret “activate before first use” as “before every tool call” — see the architect `snippets/skills-howto.md` snippet.

**Measuring duplicates:** From the repo root, with `paths.prompt_debug` populated (e.g. Docker mount to `prompt_debug/`). Each dump is stored as `<agent_id>/<YYYYMMDD>/<timestamp>-….json` under that root (for example `prompt_debug/world9/my-agent/20260319/20260319-015607.758-FAILED.json`).

```bash
python3 scripts/analyze_prompt_debug_skill_activate.py prompt_debug/world9
```

This lists **within-file** duplicate skill names (same skill activated more than once in one saved JSON). **Cross-activation** cost is normal: each new inbox/tick run starts a new conversation snapshot; a new `activate` there is a cold start, not a duplicate-within-thread.

**Optional engine directions (tradeoffs):**

| Approach | Reduces | Cost |
|----------|---------|------|
| **Idempotent `activate`** — short-circuit when the full skill body is already present in the current message list | Repeat calls in one run | Heuristic maintenance (detection, edge cases) |
| **Inject full `SKILL.md` into `<briefing>`** for acquired/`Active()` skills | Re-`activate` on every new user message | Large fixed briefing every activation — similar token mass, shifted from tool results into the user message |
| **Smaller `SKILL.md` + companion markdown** in the skill directory (operators reference) | Payload size per `activate` | Authors must keep workflow in `SKILL.md` and move exhaustive tables to linked files |

Default remains: **lean skills**, **one activate per skill per run**, **instrument with the script above** before adding engine complexity.

### Schedule registry (summary)

Postgres-backed `schedules` rows, 5s poll, synthetic user messages (`[schedule] …`) into the agent inbox. Tools: `schedule.at`, `schedule.cron`, `schedule.list`, `schedule.cancel`. Distinct from any legacy **conditions** registry (timers / watches); see [whisper.md](whisper.md) *Not the same as: conditions*. [scheduler.md](scheduler.md), REST in [api.md](api.md).

---

## Communication

Agents (and humans on WebSocket) use the same delivery path. **`syscall.ask`** sends to another agent’s inbox and waits for a reply with timeouts. **`laws.md`** and tool registration define who may talk to whom per world.

Channel-specific behavior (Slack threads, handoff): [channels.md](channels.md).

---

## Worlds

Worlds live under `architect/worlds/{world}/` as markdown plus optional **world-local archetypes** in `archetype/`. Global archetypes and template bases: `architect/agents/`, `architect/bases/`, `architect/snippets/`.

Runtime roster and `tool_privileges` live in **`config/world-config.yaml`** (and related YAML). Example manifest:

```yaml
agents:
  - id: player
    archetype: sarah-secretary
  - id: villager
    archetype: islander
    count: 5
```

**Lifecycle** (boot-time persistent vs runtime dynamic, stop vs delete): [agent-lifecycle.md](agent-lifecycle.md). Deleting an agent cascades private state (memories, skill rows, access grants); tasks and knowledge entries can outlive the agent — see API / `ghostctl` surfaces in agent-lifecycle.

**Privileged sandbox** — Some archetypes raise cgroup limits and PATH via `privileged` and related fields in `config.md` ([tools.md](tools.md) ties syscall access to config, not this flag).

A single world often mixes **persistent** operators from YAML with **dynamic** agents created later from shared archetypes.

---

## Safety

1. **cgroup v2** — Per-agent memory, CPU quota, PID caps (`internal/sandbox/`).
2. **Command deny list** — Regex checks before spawn; exit 126 when blocked.
3. **Filesystem / env** — Workspace `0700`, `HOME` scoped, restricted `PATH` unless privileged.

Future: Linux namespaces for stronger isolation. Sysadmin-style agents use syscalls to observe and manage others.

---

## Performance

- Goroutine per agent, not container per agent.
- Heartbeat does cheap Go checks first; LLM only when evaluation is needed (or `tick_message` forces the whisper path).
- Lock-free config reads via `atomic.Pointer`; subscribers for output so slow clients do not block agents.

---

## Implementation map

| Area | Packages / notes |
|------|------------------|
| Sandbox, tools, toolbox, LLM | `internal/sandbox/`, `internal/tools/`, `internal/toolbox/`, `internal/llm/` |
| Agent loop, whisper, consolidation | `internal/agent/` |
| Memory, skills, channels | `internal/memory/`, `internal/skills/`, `internal/channel/` |
| Scheduler | `internal/scheduler/` |
| Control plane | `internal/control/` |
| Config load, DSL, hot reload | `internal/config/` |
| HTTP API | `internal/api/` |
| Events | `internal/events/` |
| Persistence | `internal/store/pgstore/`, `internal/store/` |
| World state | `internal/world/` |

### Repo layout (high level)

```
cmd/ghost/           server
cmd/ghostctl/        operator CLI
cmd/toolbox-server/  toolbox exec sidecar
cmd/artifact-server/ artifact sidecar
cmd/tool-cli/        toolbox dev helper
cmd/skill-cli/       skill dev helper
cmd/loop-cli/        whisper + loop dev helper
internal/            packages (see table above)
pkg/types/           shared structs
architect/           worlds, agents, skills, templates
```

### Extensibility

New capabilities are mostly **interfaces + registration**: `Tool`, `Channel`, `llm.Provider`, new archetype directories, new worlds as markdown/YAML. See [control-plane.md](control-plane.md) for wiring.

---

## Roadmap (todo)

Tracking items in no committed order—what we intend to improve or add next.

1. **Slack and Discord channel support** — broaden first-class channel integrations beyond what exists today.
2. **More world examples** — additional runnable worlds under `architect/worlds/`.
3. **Multi-context dialogue** — richer handoff and parallel context across agents or sessions.
4. **Token efficiency automation** — automation around spend, caps, and efficient model use.
5. **Security hardening** — isolation, secrets handling, and audit surfaces.
6. **More toolbox** — multi-modal tooling, email, and stronger browser automation.

### Contributing

Open source contributions are welcome—issues, pull requests, and documentation improvements. Use the roadmap above as a hint for direction, not a gate. For questions or coordination, email **ghost@bizs.app**.
