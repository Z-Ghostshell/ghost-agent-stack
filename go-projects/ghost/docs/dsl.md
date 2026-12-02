# Archetype Prompt DSL

A lightweight template layer for archetype `.md` files. Adds YAML front-matter
for metadata and Go `text/template` syntax for parameterization, while
remaining fully backward compatible with plain markdown.

## Quick Example

An archetype reduced to a single file by extending a base:

```yaml
# soul.md
---
extends: agent/default
params:
  name: marketing-manager
  role_title: Marketing Manager
  domain: marketing
---
```

This inherits `goal.md`, `agent.md`, and `tools.md` from
`architect/bases/agent/default/` and expands template expressions in those files
using the declared params.

## Features

### 1. YAML Front-Matter

Add optional YAML front-matter (delimited by `---`) to any `.md` file. The
front-matter is stripped before the content reaches the LLM prompt.

```yaml
---
extends: agent/default       # inherit files from a base archetype
params:                      # key-value pairs available as {{ .Param.key }}
  name: my-agent
  domain: consulting
---
```

Front-matter is collected from all five config files (`soul.md`, `goal.md`,
`tools.md`, `agent.md`, `user.md`). The first non-empty `extends` wins; params
are merged with first-occurrence priority. In practice, put front-matter in
`soul.md` — it is the identity file.

### 2. Template Expressions

Use Go `text/template` syntax anywhere in the markdown body:

```markdown
You are {{ .Param.name }}, responsible for {{ .Param.domain }} operations.
```

**Template context (`PromptCtx`):**

| Field        | Type              | Description                              |
|--------------|-------------------|------------------------------------------|
| `.Name`      | `string`          | Archetype directory name                 |
| `.Param`     | `map[string]string` | Custom params from front-matter        |

**Built-in functions:**

| Function  | Usage                                    | Description                    |
|-----------|------------------------------------------|--------------------------------|
| `lower`   | `{{ lower .Param.name }}`                | Lowercase string               |
| `upper`   | `{{ upper .Param.name }}`                | Uppercase string               |
| `default` | `{{ .Param.role \| default "worker" }}`  | Fallback if value is empty     |

Files without `{{ }}` are never parsed as templates — they pass through
unchanged with zero overhead.

### 3. Base Archetypes (`extends`)

Declare `extends: <base-name>` in front-matter to inherit files from a base
archetype in `architect/bases/<base-name>/`.

**Resolution rule:** For each of the five file types, if the derived archetype
has a non-empty body (after stripping front-matter), it is used. Otherwise, the
base file is used. This lets you override individual files while inheriting the
rest.

```
architect/bases/agent/default/
  soul.md       ← template with {{ .Param.role_title }}
  goal.md       ← uses {{ template "agent-goal-basic" . }} snippet
  agent.md      ← default provider/model/limits
  tools.md      ← standard toolset (workspace read, task/knowledge syscalls)

architect/worlds/world9-business/archetype/marketing-manager/
  soul.md       ← front-matter only (extends: agent/default, params: ...)
                  goal.md, agent.md, tools.md inherited from base
```

### 4. Shared Snippets

Reusable template blocks live in `architect/snippets/*.md`. Each file becomes
a named template (filename without `.md` extension) that can be included with
`{{ template "name" . }}`.

**Current snippets:**

| Snippet              | Description                                                    |
|----------------------|----------------------------------------------------------------|
| `agent-workflow`     | Soul-level activation modes (user message vs system tick)      |
| `agent-goal-basic`   | Goal-level task processing, scope, safety, concurrency         |
| `briefing-context`   | Describes auto-populated briefing sections                     |
| `task-howto`         | Task syscall reference (list, get, update, create)             |
| `skills-howto`       | Skill syscall reference (discover, acquire, activate, drop)    |
| `scope-decline`      | "This is outside my capability." decline text                  |
| `task-loop`          | Legacy 5-step task loop (use `agent-goal-basic` instead)       |

**Usage:**

```markdown
## Objectives

{{ template "agent-goal-basic" . }}
```

The snippet receives the same `PromptCtx` as the calling file, so params like
`{{ .Param.domain }}` resolve inside snippets too.

### 5. Graceful Fallback

If template expansion fails (syntax error, missing base, etc.), the engine
logs the error and returns raw (unexpanded) file contents. The agent continues
to function — it just sees the literal `{{ }}` syntax instead of expanded
values. This prevents DSL bugs from breaking running agents.

## Directory Layout

```
architect/
  bases/              ← base archetypes for extends
    agent/
      default/        ← standard agent base (workspace read, tasks, knowledge)
        soul.md
        goal.md
        agent.md
        tools.md
      placeholder/    ← busy-placeholder base (no tools)
        soul.md
        goal.md
        agent.md
        tools.md
  snippets/           ← shared template snippets
    agent-workflow.md
    agent-goal-basic.md
    briefing-context.md
    task-howto.md
    skills-howto.md
    scope-decline.md
  skills/             ← skill definitions (unchanged)
  worlds/
    world9-business/
      archetype/
        business-manager/   ← custom archetype with front-matter + templates
        marketing-manager/  ← single soul.md, inherits from agent/default
        corporate-advisor/  ← single soul.md, inherits from agent/default
        ...
```

## Configuration

Paths are configured in `world-config.yaml` under `paths`:

```yaml
paths:
  snippets: architect/snippets   # default
  bases: architect/bases          # default
```

Or via the `control.Config` struct:

```go
control.Config{
    SnippetsDir: "architect/snippets",
    BasesDir:    "architect/bases",
}
```

## How It Works

The DSL is processed at load time inside `config.Loader`. The flow:

1. **Read** raw `.md` files from the archetype directory (unchanged)
2. **Parse** YAML front-matter from each file; collect `extends` and `params`
3. **Resolve** base archetype if `extends` is declared; merge files
4. **Expand** Go `text/template` expressions with the `PromptCtx`
5. **Return** expanded `MDFiles` to `buildSystemPrompt` (which is unchanged)

Hot reload works: edit a file, save it, and `fsnotify` triggers a reload that
re-runs the full DSL pipeline.

## Backward Compatibility

- Files without front-matter or template syntax pass through unchanged
- The `MDFiles` struct and `buildSystemPrompt()` are unchanged
- Existing archetypes work without modification
- `NewLoader(dir)` still works — the engine is an opt-in via `WithTemplateEngine`
- Migration can be done one archetype at a time

## Writing a New Archetype

### From scratch (custom files)

Create the directory with the standard files. Add front-matter if you want
parameterization:

```yaml
# soul.md
---
params:
  name: My-Agent
  domain: analytics
---

# Soul

name: {{ .Param.name }}
version: 0.1.0

You are {{ .Param.name }}, an {{ .Param.domain }} specialist.
```

### From a base (minimal override)

Create a single `soul.md` with `extends`:

```yaml
# soul.md
---
extends: agent/default
params:
  name: my-agent
  role_title: My Agent
  domain: operations
---
```

All other files are inherited. To override one file, add it to your directory
with content — it takes priority over the base.

## Adding a Snippet

Create a `.md` file in `architect/snippets/`:

```markdown
# snippets/my-pattern.md
Do the {{ .Param.domain }} thing using `syscall.task.update`.
```

Use it in any archetype file:

```markdown
{{ template "my-pattern" . }}
```

Snippets are loaded once at engine creation. Changes require a restart (archetype
file changes are hot-reloaded, snippet changes are not).

## Adding a Base Archetype

Create a directory under `architect/bases/` with template-enabled `.md` files:

```
architect/bases/my-base/
  soul.md     ← use {{ .Param.x }} for parameterized content
  goal.md
  agent.md
  tools.md
```

Reference it with `extends: my-base` in any archetype's front-matter. Only one
level of extends is supported (no chaining).
