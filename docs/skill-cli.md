# Skill CLI

Command-line tool for listing, invoking, and testing agent skills outside of a running world. While `tool-cli` invokes CLI binaries through a sandbox executor, `skill-cli` invokes an LLM with skill knowledge injected into the system prompt and the skill's toolbox loaded — a headless single-turn agent that runs one skill.

## Commands

```
skill-cli <command> --skills-dir <path> [flags] [args]

  list                          List skills in the catalog
  run  <skill-name> [flags]     Invoke a skill with an LLM
  test [skill-name]             Smoke-test skills end-to-end
```

### Flags

| Flag | Commands | Default | Description |
|------|----------|---------|-------------|
| `--skills-dir <path>` | all | (required) | Path to skills catalog directory |
| `--provider <name>` | run, test | `gemini` | LLM provider: `gemini`, `openai`, `anthropic` |
| `--model <name>` | run, test | per-provider | Override LLM model |
| `--agent <config-dir>` | run, test | | Agent config directory for context inheritance |
| `--remote <url>` | run, test | | Force remote executor URL for toolbox |
| `--workdir <path>` | run, test | | Per-request working directory on the remote executor |
| `--env KEY=VALUE` | run, test | | Per-request env var injected into the remote executor (repeatable) |
| `--max-iterations <n>` | run, test | `1` | Max tool-call iterations |
| `--max-retries <n>` | run, test | `1` | Stop after N consecutive failures of the same tool |
| `--verbose` | run, test | `false` | Print tool stdout/stderr on failure |
| `--input <text>` | run | | Direct text instruction for the LLM |
| `--input-file <path>` | run | | File containing instructions |
| `--json` | test | `false` | Output test results as JSON |

Flags and positional arguments can appear in any order:

```bash
# Both of these work:
skill-cli run multimodal-generation --skills-dir architect/skills --input "..."
skill-cli run --skills-dir architect/skills --input "..." multimodal-generation
```

### Default Models

When `--model` is not specified, the CLI uses these defaults per provider:

| Provider | Default Model |
|----------|--------------|
| `gemini` | `gemini-3-flash-preview` |
| `openai` | `gpt-4o` |
| `anthropic` | `claude-sonnet-4-20250514` |

## Architecture

```
skill-cli run <skill>
    │
    ├── Load skill catalog (skills.LoadCatalog)
    ├── Find named skill → Skill { Knowledge, Toolbox, ... }
    ├── (optional) Load agent config → MDFiles { soul, goal, tools, agent, user }
    ├── Build LLM provider (gemini / openai / anthropic)
    ├── Load skill toolbox → workspace tools registered in tool registry
    ├── (optional) Load agent toolboxes from tools.md
    ├── Build system prompt (agent context + skill knowledge)
    ├── Read user input (--input or --input-file)
    │
    └── LLM Chat Loop
        ├── Send system prompt + user message + tool specs
        ├── If LLM returns tool calls → execute → append results → loop
        └── If LLM returns text → print and exit
```

The chat loop is a simplified version of the agent's `handleMessage` — no inbox, subscribers, memory, or tracing. It runs synchronously until the LLM produces a final text response or hits `--max-iterations`.

**Early exit on repeated failures:** If the same tool fails `--max-retries` consecutive times (default 1), the loop aborts immediately with the last tool output. This prevents burning iterations when a tool is consistently miscalled. Use `--verbose` to see full tool output on each failure. Set `--max-retries 0` to disable early exit.

## Usage Examples

### List Skills

```bash
bin/skill-cli list --skills-dir architect/skills
```

Output:

```
NAME                   DESCRIPTION                                                   TOOLS                     TOOLBOX
send-email             Send plain-text emails via Gmail using the universe.gmail...  gmail-send                yes
cursor-agent           Delegate coding tasks to the Cursor AI agent. Use when yo...  cursor-agent, list-repos  yes
multimodal-generation  Generate images and videos using the universe.multimodal-...  multimodal-cli            yes
...

Total: 8 skills
```

### Run a Skill

Direct text input:

```bash
bin/skill-cli run multimodal-generation \
    --skills-dir architect/skills \
    --provider gemini \
    --input "Generate a sunset landscape image at 1024x1024"
```

Input from file:

```bash
bin/skill-cli run cursor-agent \
    --skills-dir architect/skills \
    --input-file task.txt \
    --provider openai --model gpt-4o
```

With a remote toolbox container:

```bash
bin/skill-cli run multimodal-generation \
    --skills-dir architect/skills \
    --remote http://localhost:9090 \
    --input "Create a product photo"
```

### Run a Skill in Agent Context

```bash
bin/skill-cli run cursor-agent \
    --skills-dir architect/skills \
    --agent architect/agents/sysadmin \
    --input "Fix the race condition in internal/tools/registry.go"
```

See [Agent Context](#agent-context) for details on what `--agent` does.

### Remote Environment Variables

When a skill's tools need environment variables that Ghost normally injects at runtime (e.g. `AGENT_WORKSPACE`, `AGENT_ID`, `CURSOR_API_KEY`), use `--env` and `--workdir` to forward them to the remote executor.

`--env KEY=VALUE` is repeatable — each occurrence adds one variable. `--workdir` sets the working directory for remote tool processes. Both are sent with every tool call the LLM makes during the session.

```bash
SLUG=rudy_snow_cleaning_56294
AGENT=engineer-${SLUG}
WS=/mnt/workspace/${AGENT}

bin/skill-cli run build-business-website \
  --skills-dir architect/skills \
  --remote http://localhost:9090 \
  --workdir $WS \
  --env AGENT_WORKSPACE=$WS \
  --env AGENT_ID=$AGENT \
  --env CURSOR_API_KEY=$CURSOR_API_KEY \
  --provider gemini \
  --max-iterations 20 \
  --verbose \
  --input "Build a new website for 'Rudy Snow Cleaning' (slug: rudy_snow_cleaning_56294). They are a snow removal and winter property maintenance company in Denver, CO. Services: residential snow removal, commercial plowing, ice management, and roof snow removal."
```

The LLM autonomously executes the full skill workflow — checking out the repo, calling cursor-agent to populate the template, and committing changes — all through the remote toolbox container with the injected environment.

### Test Skills

Test all skills:

```bash
bin/skill-cli test --skills-dir architect/skills --provider gemini
```

Test a single skill:

```bash
bin/skill-cli test --skills-dir architect/skills multimodal-generation
```

JSON output for CI:

```bash
bin/skill-cli test --skills-dir architect/skills --json
```

Output:

```
Skills: architect/skills
Provider: gemini (model: gemini-3-flash-preview)

  [PASS] cursor-agent                              (2.1s)
  [PASS] multimodal-generation                     (1.8s)
  [PASS] send-email                                (1.5s)
  [FAIL] local-tts                                 (98ms)  toolbox load failed: ...

Summary: 3 passed, 1 failed, 0 skipped (5.5s total)
```

## Agent Context

The `--agent <config-dir>` flag makes the skill execute as if a specific agent acquired it at runtime via `syscall.skill.acquire`. This is the key design for running a skill within an agent's personality and tool environment.

When specified (e.g., `--agent architect/agents/sysadmin`):

1. **Load agent config** — reads the 5 markdown files (`soul.md`, `goal.md`, `tools.md`, `agent.md`, `user.md`) from the config directory via `config.NewLoader`.

2. **Inherit LLM defaults** — the agent's `agent.md` provides the default provider, model, and temperature. CLI flags (`--provider`, `--model`) override these if explicitly set.

3. **Register agent's tools** — toolbox references in the agent's `tools.md` are loaded and their workspace tools registered in the tool registry alongside the skill's own tools.

4. **Build system prompt** — the prompt follows the same assembly order as a running agent:
   ```
   world.md → laws.md → Identity → soul → goal → tools.md skills → skill knowledge → agent → user
   ```

5. **Load skill toolbox** — the skill's toolbox is loaded on top of the agent's existing tools.

Without `--agent`, the system prompt contains only a minimal identity preamble and the skill's Knowledge section.

### Example: Agent Prompt Assembly

```bash
skill-cli run cursor-agent --agent architect/agents/sysadmin --skills-dir architect/skills --input "..."
```

Produces a system prompt:

```
# Identity
You are a skill execution agent.

<soul.md content>          ← from sysadmin config
<goal.md content>          ← from sysadmin config
<tools.md skills section>  ← static knowledge from sysadmin tools.md

# Active Skill: cursor-agent
<SKILL.md body>            ← cursor-agent skill knowledge

<agent.md content>         ← from sysadmin config
<user.md content>          ← from sysadmin config
```

## Test Design

The `test` command validates each skill by sending a probe prompt to the LLM and checking the response.

### Test Flow

For each skill (or a single skill if a filter is given):

1. **Toolbox check** — if the skill declares a toolbox, attempt to load it. Failure = immediate FAIL.
2. **Probe prompt** — send a prompt to the LLM with the skill's knowledge in the system prompt.
3. **Validate response** — check that the LLM produced a non-trivial response (>10 chars) and, if custom expectations are defined, that the response contains the expected substring.

### Custom Test Config

Skills can define test parameters in their `SKILL.md` frontmatter:

```yaml
---
name: multimodal-generation
description: Generate images and videos...
toolbox:
  source: toolbox/Universe-AI/.gis/toolbox.yaml
  tools: [multimodal-cli]
test:
  input: "Describe how to generate a test image"
  expect_output: "multimodal-cli"
---
```

| Field | Description |
|-------|-------------|
| `test.input` | Custom test prompt (replaces the default probe) |
| `test.expect_output` | Expected substring in the LLM response (case-insensitive) |

Without a `test:` block, the default probe is: `"Explain your capabilities as the {name} skill. Be concise."`

### JSON Report

With `--json`, the test command outputs a structured report:

```json
{
  "skills_dir": "architect/skills",
  "provider": "gemini",
  "model": "gemini-3-flash-preview",
  "results": [
    {
      "skill": "cursor-agent",
      "status": "PASS",
      "duration": "2.1s",
      "output": "I can delegate coding tasks..."
    }
  ],
  "passed": 7,
  "failed": 1,
  "skipped": 0,
  "total_duration": "12.3s"
}
```

## Makefile Targets

```bash
make build           # Builds skill-cli (along with ghost, ghostctl, tool-cli)
make skill-test      # Smoke-test all skills (SKILLS_DIR=path, PROVIDER=gemini|openai|anthropic)
```

Override defaults:

```bash
make skill-test SKILLS_DIR=architect/skills PROVIDER=openai
```

## Relationship to Runtime Skills

The skill-cli operates on the same `SKILL.md` files and toolbox manifests that agents use at runtime. The difference is execution context:

| | Runtime (agent) | skill-cli |
|--|----------------|-----------|
| **Trigger** | Agent acquires skill via `syscall.skill.acquire` | CLI `run` command |
| **LLM Loop** | Multi-turn with memory, inbox, subscribers | Single-turn, synchronous |
| **Tools** | Full agent tool registry + skill toolbox | Skill toolbox only (+ agent toolbox with `--agent`) |
| **System Prompt** | Assembled by `agent.buildSystemPrompt` | Assembled by `skill-cli.buildSystemPrompt` (same order) |
| **State** | Persisted in `skills.yaml` | Stateless |
| **Tracing** | OpenTelemetry spans via Langfuse | None |

This makes skill-cli useful for developing and testing skills in isolation before deploying them to a running world.
