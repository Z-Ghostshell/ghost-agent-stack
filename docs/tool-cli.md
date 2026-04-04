# Tool CLI

Command-line tool for listing, invoking, and smoke-testing toolbox CLI tools outside of a running agent. It operates directly on a `toolbox.yaml` manifest, resolving an executor (remote container or local sandbox) and running tool binaries through it.

## Commands

```
tool-cli <command> --manifest <path> [flags] [args]

  list                       List tools in a manifest
  run  <tool-name> [args]    Invoke a tool directly
  test [tool-name]           Smoke-test tools in a manifest
```

### Flags

| Flag | Commands | Default | Description |
|------|----------|---------|-------------|
| `--manifest <path>` | all | (required) | Path to `toolbox.yaml` manifest |
| `--remote <url>` | run, test | | Force remote executor URL (e.g. `http://localhost:9090`) |
| `--workdir <path>` | run, test | | Per-request working directory on the remote executor |
| `--env KEY=VALUE` | run, test | | Per-request env var injected into the remote executor (repeatable) |
| `--timeout <sec>` | run, test | from manifest | Override default timeout in seconds |
| `--verbose` | test | `false` | Print tool output on test failure |
| `--json` | test | `false` | Output test results as JSON |

All flags must appear before positional arguments (tool name, tool args).

## Executor Resolution

When a command runs, the CLI resolves an executor to run tool binaries through:

1. If `--remote <url>` is set, use a `RemoteExecutor` pointing at that URL. If the URL is reachable (passes healthcheck), mode is `remote`; otherwise `remote-unverified`.
2. Otherwise, call `toolbox.ResolveExecutor` which tries `http://toolbox-{name}:9090` first (the convention for containerized toolboxes). If healthy, use remote.
3. If no remote is reachable, fall back to a local `sandbox.Executor` built from the manifest's `workspace` section (working directory, PATH, env vars, shell).

```
--remote flag set?
    ├── yes → RemoteExecutor(url)
    └── no  → ResolveExecutor
                ├── try http://toolbox-{name}:9090 → remote
                └── fallback → local sandbox from manifest workspace config
```

See [toolbox-containers.md](toolbox-containers.md) for the full containerized toolbox architecture.

## Usage Examples

### List Tools

```bash
bin/tool-cli list --manifest toolbox/devtools/toolbox.yaml
```

Output:

```
TOOLBOX   TOOL                    BINARY              DESCRIPTION
devtools  devtools.list-repos     list-repos           List available repositories in the workspace...
devtools  devtools.cursor-agent   run-cursor-agent     Run Cursor AI agent in non-interactive mode...
devtools  devtools.claude-agent   run-claude-agent     Run Claude Code agent in non-interactive mode...
devtools  devtools.gh             gh                   GitHub CLI for managing repositories, pull r...
devtools  devtools.git            git                  Distributed version control system. Clone, c...
devtools  devtools.npm            npm                  Node.js package manager. Install dependencie...
devtools  devtools.pnpm           pnpm                 Fast, disk-efficient Node.js package manager...
```

Tool names are prefixed with the manifest name (e.g., `devtools.gh`) — the same convention agents use at runtime.

### Run a Tool

```bash
# Run gh through the devtools toolbox
bin/tool-cli run --manifest toolbox/devtools/toolbox.yaml gh -- repo list

# Run with a specific remote executor
bin/tool-cli run --manifest toolbox/devtools/toolbox.yaml --remote http://localhost:9090 git -- status

# Override timeout for long-running tool
bin/tool-cli run --manifest toolbox/devtools/toolbox.yaml --timeout 300 cursor-agent -- \
    --folder /repos/Universe-AI --prompt "fix the auth tests"
```

The tool name is the short name from the manifest (`gh`, not `devtools.gh`). Everything after the tool name is passed as arguments to the binary.

The executor mode is printed to stderr:

```
executor: local
```

The tool's stdout is printed to stdout. If the tool exits non-zero, the exit code is printed to stderr and the CLI exits with the same code.

### Remote Environment Variables

When testing tools against a remote toolbox container, some tools require environment variables that the Ghost engine normally injects at runtime (e.g. `AGENT_WORKSPACE`, `AGENT_ID`). Use `--env` and `--workdir` to simulate this.

`--env KEY=VALUE` is repeatable — each occurrence adds one variable. `--workdir` sets the working directory for the remote process. Both are sent with every request to the remote executor.

Set a shared prefix for multi-step workflows:

```bash
SLUG=rudy_snow_cleaning_56294
AGENT=engineer-${SLUG}
WS=/mnt/workspace/${AGENT}
REMOTE="--remote http://localhost:9090 --workdir $WS --env AGENT_WORKSPACE=$WS --env AGENT_ID=$AGENT --env CURSOR_API_KEY=$CURSOR_API_KEY"
```

Then use `$REMOTE` in each invocation:

```bash
# Checkout an artifact repo (repo-git reads AGENT_WORKSPACE)
bin/tool-cli run --manifest toolbox/devtools/toolbox.yaml $REMOTE \
  repo-git -- checkout $SLUG

# Run cursor-agent on the checked-out repo (needs CURSOR_API_KEY)
bin/tool-cli run --manifest toolbox/devtools/toolbox.yaml $REMOTE --timeout 600 \
  cursor-agent -- \
    --folder $WS/artifact-repo \
    --prompt "Populate the default-business template for 'Rudy Snow Cleaning'. ..."

# Commit and push changes back
bin/tool-cli run --manifest toolbox/devtools/toolbox.yaml $REMOTE \
  repo-git -- commit-push --message "Build website for Rudy Snow Cleaning" --author ghost-web-builder
```

Environment variables forwarded via `--env` are available to the tool binary inside the container. This is how you replicate the agent runtime context for local testing.

### Test Tools

Smoke-test all tools in a manifest:

```bash
bin/tool-cli test --manifest toolbox/devtools/toolbox.yaml
```

Test a single tool:

```bash
bin/tool-cli test --manifest toolbox/devtools/toolbox.yaml gh
```

JSON output for CI:

```bash
bin/tool-cli test --manifest toolbox/devtools/toolbox.yaml --json
```

Output:

```
Toolbox: devtools (toolbox/devtools/toolbox.yaml)
Executor: local

  [PASS] devtools.list-repos                       (245ms)
  [PASS] devtools.cursor-agent                     (112ms)
  [PASS] devtools.gh                               (89ms)
  [PASS] devtools.git                              (34ms)
  [PASS] devtools.npm                              (67ms)
  [PASS] devtools.pnpm                             (71ms)

Summary: 6 passed, 0 failed, 0 skipped (618ms total)
```

Test against a remote toolbox container:

```bash
bin/tool-cli test --manifest toolbox/devtools/toolbox.yaml --remote http://localhost:9090
```

## Test Design

By default, each tool is tested by running `{binary} --help` and expecting exit code 0. This validates that the binary exists, is executable, and responds to basic invocation.

### Custom Test Config

Tools can override the default test behavior in the manifest:

```yaml
tools:
  - name: my-tool
    binary: my-tool
    description: "Does something useful"
    test:
      args: "--version"
      expect_exit: 0
      expect_output: "v1."
```

| Field | Default | Description |
|-------|---------|-------------|
| `test.args` | `--help` | Arguments passed to the binary |
| `test.expect_exit` | `0` | Expected exit code |
| `test.expect_output` | | Substring expected in stdout+stderr |

### JSON Report

With `--json`, the test command outputs a structured report:

```json
{
  "toolbox": "devtools",
  "source": "toolbox/devtools/toolbox.yaml",
  "executor": "local",
  "results": [
    {
      "tool": "devtools.gh",
      "status": "PASS",
      "duration": "89ms",
      "exit_code": 0,
      "output": "Work seamlessly with GitHub from the command line..."
    }
  ],
  "passed": 6,
  "failed": 0,
  "skipped": 0,
  "total_duration": "618ms"
}
```

## Toolbox Manifest Format

The `toolbox.yaml` file declares the tools available in a workspace:

```yaml
name: universe                    # required; becomes the tool name prefix
description: "Python workspace"

defaults:                         # per-invocation limits (sent to remote executor)
  timeout_sec: 120
  max_output_bytes: 131072

workspace:                        # local-mode sandbox config (fallback when no container)
  root: ..                        # workspace root (relative to manifest)
  local_root: /home/user/ws       # override root for local dev
  shell: /bin/bash                # default: /bin/bash
  timeout_sec: 120                # default: 60
  max_output_bytes: 131072        # default: 65536
  path_add:                       # directories added to PATH
    - scripts/cli-link
    - .venv/bin
  env_file: .env                  # .env file to load
  env:                            # explicit environment variables
    UV_NO_MANAGED_PYTHON: "1"

tools:
  - name: multimodal-cli          # tool name (becomes universe.multimodal-cli)
    binary: multimodal-cli        # binary to invoke (defaults to name if omitted)
    description: "Image and video generation"
    usage: |                      # usage examples shown to LLM in tool spec
      multimodal-cli image create --prompt "..." --provider openai
    test:                         # optional smoke-test config
      args: "--version"
      expect_exit: 0
      expect_output: "v"
```

### Manifest Loading

`toolbox.LoadManifest(path)` reads the YAML, validates the `name` field, applies defaults (`shell: /bin/bash`, `timeout_sec: 60`, `max_output_bytes: 65536`), and sets `binary` to `name` for any tool that omits it.

## Makefile Targets

```bash
make build         # Builds tool-cli (along with ghost, ghostctl, skill-cli)
make tool-test     # Smoke-test all tools (MANIFEST=path to override default)
```

Override the default manifest:

```bash
make tool-test MANIFEST=toolbox/Universe-AI/.gis/toolbox.yaml
```

## Relationship to Runtime Toolbox

The tool-cli operates on the same manifests and executor resolution logic that the Ghost engine uses at runtime. The difference is execution context:

| | Runtime (agent) | tool-cli |
|--|----------------|----------|
| **Trigger** | LLM tool call via `WorkspaceTool.Execute` | CLI `run` command |
| **Executor** | Resolved per-agent by control plane | Resolved per-invocation by CLI |
| **Tool naming** | `{manifest.name}.{tool.name}` in tool registry | Same prefixed name in `list` output |
| **Output** | Captured in `ToolResult`, returned to LLM | Printed to stdout |
| **Artifacts** | Detected via `/mnt/workspace/{agent_id}/`, attached to messages | Not tracked |
| **Streaming** | `RunStream` with channel progress for long tools | Blocking `Run` |

This makes tool-cli useful for verifying toolbox manifests, debugging tool invocations, and running CI smoke tests before deploying to a running world.
