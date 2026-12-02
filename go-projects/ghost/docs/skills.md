# Skills

Skills are modular packages of knowledge and tools that agents can discover, acquire, and activate at runtime. They let an agent learn new capabilities without changing its archetype config.

---

## Anatomy of a skill

Skills live under **`architect/skills/`** (global catalog) and/or **`architect/worlds/<world>/skills/`** (world-specific). The control plane merges roots in order: `paths.skills`, optional `paths.skills_extra`, then `{paths.worlds}/{world}/skills` (later roots override the same skill name).

```
architect/skills/
├── task-management/
│   └── SKILL.md
├── github-repo/
│   └── SKILL.md
├── inworld-tts/
│   └── SKILL.md
└── ...

architect/worlds/world9-business/skills/
├── business-report/
│   └── SKILL.md
├── fundraising/
│   └── SKILL.md
├── build-business-website/
│   └── SKILL.md
└── ...
```

The only required file is `SKILL.md`. Additional support files (configs, examples) can live alongside it.

### SKILL.md format

A SKILL.md has two parts: YAML frontmatter and a markdown body.

```markdown
---
name: github-repo
description: Clone and manage GitHub repositories in the agent workspace.
toolbox:
  source: toolbox/devtools/toolbox.yaml
  tools: [github-repo]
test:
  input: "Clone the public example repo"
  expect_output: "clone"
---

# GitHub Repo

Use `devtools.github-repo` to clone and manage GitHub repositories.

## How It Works
...
```

**Frontmatter fields:**

| Field | Required | Description |
|-------|----------|-------------|
| `name` | No | Skill ID. Defaults to the directory name if omitted. |
| `description` | Yes | When to use this skill. Shown to the agent in `syscall.skill.list`. |
| `tools` | No | List of tool names this skill requires (for skills that use already-registered tools). |
| `requires_skills` | No | Other catalog skills that must be acquired when this skill is enabled (transitive; cycle-checked). |
| `toolbox.source` | No | Path to a toolbox manifest. When present, acquiring the skill loads these tools. |
| `toolbox.tools` | No | Subset of tools to load from the toolbox. |
| `test.input` | No | Test prompt for `skill-cli test`. |
| `test.expect_output` | No | Expected substring in the LLM response during testing. |

**Markdown body (Knowledge):** Everything after the closing `---` is the skill's knowledge. This is the full instruction set — what tools to use, how to use them, workflows, examples. It is returned verbatim when an agent calls `syscall.skill.activate`.

---

## Lifecycle

A skill moves through several states from the agent's perspective:

```
                  ┌─────────────┐
                  │   Catalog   │  All skills loaded at boot
                  └──────┬──────┘
                         │
                  syscall.skill.list
                         │
                         ▼
                  ┌─────────────┐
                  │  Discovered │  Agent sees name + description
                  └──────┬──────┘
                         │
                  syscall.skill.acquire
                         │
                         ▼
                  ┌─────────────┐
                  │  Acquired   │  State persisted, toolbox tools loaded
                  └──────┬──────┘
                         │
                  syscall.skill.activate
                         │
                         ▼
                  ┌─────────────┐
                  │  Activated  │  Full knowledge in conversation context
                  └──────┬──────┘
                         │
                  syscall.skill.drop
                         │
                         ▼
                  ┌─────────────┐
                  │   Dropped   │  State removed, toolbox tools unloaded
                  └─────────────┘
```

### What each step does

**List** — the agent sees a table of all skills with name, status, and a short description. No state change.

**Acquire** — marks the skill as acquired in persistent state (file or PG). If the skill has a toolbox, its tools are loaded into the agent's tool registry. The agent now has the tools but doesn't yet know the full instructions. The tool registry and system prompt are refreshed.

**Activate** — loads the skill's full SKILL.md knowledge body into the conversation as a tool result. From this point forward, the LLM has all the instructions it needs to operate the skill. No state change, no tool registry change — purely a context injection.

**Drop** — removes the skill from persistent state and unloads any toolbox tools from the registry.

### Acquire vs Activate

These are separate concerns by design:

| | `acquire` | `activate` |
|---|-----------|------------|
| Persists state | Yes | No |
| Loads toolbox tools | Yes | No |
| Returns knowledge | No (only name + description) | Yes (full SKILL.md body) |
| Refreshes tool specs | Yes | No |
| Idempotent | Re-activates if already acquired | Always returns knowledge |

An agent can acquire a skill once and activate it many times across different conversations. Activate is read-only — it just puts knowledge into the current context window.

**Token discipline:** Each `activate` returns the full markdown body; repeated calls in the same run duplicate that cost in the thread. Prefer **one `activate` per skill per think–act run**, measure duplicates with `scripts/analyze_prompt_debug_skill_activate.py`, and see [design.md — Skill activation and token discipline](design.md#skill-activation-and-token-discipline).

---

## How skills appear in the prompt

On each turn, the agent's briefing includes a `<skills>` block listing acquired skills by name and description:

```
<skills>
- **task-management** — Complete task discipline for agents: processing queues...
- **github-repo** — Clone and manage GitHub repositories in the agent workspace...
- **business-report** — Write knowledge updates after marketing tasks...
</skills>
```

This tells the agent what skills it has, but not how to use them. To get the full instructions, the agent calls `syscall.skill.activate`.

---

## Syscall reference

All skill syscalls are always-on — registered for every agent without needing to list them in the archetype `tools.md`.

| Syscall | Params | Description |
|---------|--------|-------------|
| `syscall.skill.list` | (none) | List all skills in the catalog with name, status (not acquired / active / inactive), and description. |
| `syscall.skill.acquire` | `skill` (string) | Acquire a skill by name. Persists state, loads toolbox tools. Returns confirmation. |
| `syscall.skill.activate` | `skill` (string) | Load a skill's full knowledge into the conversation. Returns the SKILL.md markdown body. |
| `syscall.skill.drop` | `skill` (string) | Drop an acquired skill. Removes state, unloads toolbox tools. |

---

## Internals

### Catalog

`skills.LoadCatalog(dirs...)` scans one or more skills roots at boot (global `paths.skills`, optional `paths.skills_extra`, then `{worlds}/{world}/skills`), merging catalogs so later roots override the same skill name. Each subfolder with a `SKILL.md` becomes a `Skill` struct:

```go
type Skill struct {
    Name        string
    Description string
    Knowledge   string             // markdown body
    Tools       []string
    Toolbox     *config.ToolboxRef
    Dir         string
    Test        *TestConfig
}
```

The catalog is read-only after construction and safe for concurrent use. It is held by the control plane and shared across all agents.

### State

Per-agent skill state is tracked by a `StateProvider`:

```go
type StateProvider interface {
    Acquire(name string) error
    Activate(name string) error
    Deactivate(name string) error
    Drop(name string) error
    Active() []string
    All() []SkillEntry
}
```

Two implementations exist:
- **File-based** (`skills.State`) — persists to `data/agents/<id>/skills.yaml`.
- **PG-backed** (`skills.PGState`) — persists via `store.SkillStore`.

A `SkillEntry` records:

```go
type SkillEntry struct {
    Name       string
    AcquiredAt time.Time
    Active     bool
}
```

### Registration

The control plane registers all four skill syscalls in `registerBuiltinTools` using a shared `SkillContext` that bridges the tools to the catalog, state, and toolbox loader:

```go
type SkillContext struct {
    Catalog            *skills.Catalog
    State              skills.StateProvider
    LoadSkillToolbox   func(skillName, source string, filter []string) ([]string, error)
    UnloadSkillToolbox func(skillName string)
}
```

### Agent loop interaction

When the agent executes `syscall.skill.acquire` or `syscall.skill.drop`, the agent loop detects the skill change, refreshes tool specs from the registry, and rebuilds the system prompt so subsequent LLM iterations see the updated tool list.

`syscall.skill.activate` and `syscall.skill.list` have no side effects — their results flow back as normal `role: tool` messages without triggering any refresh.
