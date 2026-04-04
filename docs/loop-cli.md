# loop-cli

Test Ghost Whisper and the agent plan-act loop in isolation, without Docker, PostgreSQL, or the full Ghost server.

## Commands

### whisper

Run Ghost Whisper on a snapshot JSON file and print the verdict.

```bash
loop-cli whisper \
  --world architect/worlds/world9-bizs \
  --archetype architect/worlds/world9-bizs/archetype/business-manager \
  --snapshot tests-data/loop/snapshot-todo.json \
  --provider gemini
```

Output (JSON encoding of `WhisperVerdict`):

```json
{
  "wake": true,
  "exit": false,
  "wake_message": "Process your TODO queue."
}
```

### plan-act

Run a single think-act-observe cycle for an archetype. Loads the archetype's config (soul, goal, tools), builds the full system prompt, and runs the LLM chat loop with tool execution.

```bash
loop-cli plan-act \
  --world architect/worlds/world9-bizs \
  --archetype architect/worlds/world9-bizs/archetype/business-manager \
  --input "Process task: Update business profile with new address" \
  --provider gemini \
  --verbose
```

### tick

End-to-end: runs Ghost Whisper on a snapshot, then if the verdict is wake, feeds the `wake_message` into plan-act. Simulates a single heartbeat tick.

```bash
loop-cli tick \
  --world architect/worlds/world9-bizs \
  --archetype architect/worlds/world9-bizs/archetype/business-manager \
  --snapshot tests-data/loop/snapshot-todo.json \
  --provider gemini \
  --verbose
```

## Snapshot JSON

Snapshot files live in `tests-data/loop/` and map to the agent's `AgentSnapshot`:

```json
{
  "agent_id": "biz-mgr-001",
  "agent_name": "Business-Manager",
  "kind": "persistent",
  "goal": "Process tasks from your queue.",
  "tasks": {
    "todo": [
      {"id": "t1", "title": "Update Profile", "priority": 0, "created_ago": "2m"}
    ],
    "wip": [],
    "finished_today": 3
  },
  "knowledge": "business-profile (read/write)",
  "memory": "Last processed Initial Agent Team setup."
}
```

The `created_ago` field is a Go duration string relative to now (e.g. `2m`, `1h30m`), so fixtures don't go stale.

## Included Fixtures

| File | Scenario | Expected verdict |
|------|----------|-----------------|
| `snapshot-todo.json` | Persistent agent with TODO tasks | wake |
| `snapshot-idle.json` | Persistent agent, empty queue | sleep |
| `snapshot-done.json` | Dynamic agent, all tasks finished | exit |

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--world` | (required) | World directory (world.md, laws.md, ghost-whisper.md) |
| `--archetype` | (required*) | Archetype directory (soul.md, goal.md, ...) |
| `--snapshot` | (required*) | Snapshot JSON file |
| `--provider` | gemini | LLM provider: gemini, openai, anthropic |
| `--model` | (provider default) | Override LLM model |
| `--whisper-model` | (--model) | Override model for Ghost Whisper only |
| `--remote` | | Force remote executor URL for toolbox |
| `--max-iterations` | 10 | Max tool-call iterations |
| `--max-retries` | 3 | Stop after N consecutive tool failures |
| `--verbose` | false | Print system prompts, tool output, raw responses |
| `--input` | | Direct text input (plan-act only) |
| `--input-file` | | File containing instructions (plan-act only) |

## Make Target

```bash
make loop-test                                    # defaults: world9-bizs, business-manager, snapshot-todo
make loop-test LOOP_SNAPSHOT=tests-data/loop/snapshot-idle.json
make loop-test PROVIDER=anthropic
```
