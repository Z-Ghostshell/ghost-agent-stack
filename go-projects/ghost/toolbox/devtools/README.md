# Devtools Toolbox

> Image build lives at [`projects/ghost-toolbox/`](../../../../projects/ghost-toolbox/) (one project, one Dockerfile). This directory holds the runtime assets baked into that image: tool manifest (`toolbox.yaml`), agent-runner scripts (`bin/`), and the mise toolchain config (`mise.toml`). The published image is **`ghost-toolbox`** (Go `toolbox-server` + mise toolchains; no workspace Python packages are installed at image build time).

Agent runner scripts for Cursor and Claude Code, plus common dev tools (Go, gh, git, pnpm).

## Local Usage

### One-time setup

```bash
cp toolbox/devtools/env.sh.example toolbox/devtools/env.sh
```

Edit `env.sh` and set the binary paths for your machine:

```bash
CURSOR_AGENT_BIN=/Users/you/.local/bin/agent
CLAUDE_AGENT_BIN=/Users/you/.local/bin/claude
```

Find the paths with `which agent` and `which claude`.

### Running via tool-cli

```bash
bin/tool-cli run --manifest toolbox/devtools/toolbox.yaml --timeout 300 \
  cursor-agent --folder ~/workspace/webhub --prompt "refactor auth module"

bin/tool-cli run --manifest toolbox/devtools/toolbox.yaml --timeout 300 \
  claude-agent --folder ~/workspace/webhub --prompt "fix failing tests"
```

### Running scripts directly

When invoked from your shell (where PATH already includes `~/.local/bin`), the scripts find the binaries via PATH and `env.sh` is optional:

```bash
toolbox/devtools/bin/run-cursor-agent --folder ~/workspace/webhub --prompt "hello"
toolbox/devtools/bin/run-cursor-agent --folder ~/workspace/webhub --prompt "hello" --model "Claude 4.6 Opus (Thinking)"

toolbox/devtools/bin/run-claude-agent --folder ~/workspace/webhub --prompt "hello"
toolbox/devtools/bin/run-claude-agent --folder ~/workspace/webhub --prompt "hello" --model claude-sonnet-4-20250514
```

## Docker Usage

The Docker image ships with all agent binaries pre-installed on PATH. No `env.sh` is needed.

```bash
# Build (from repository root)
docker build -f projects/ghost-toolbox/Dockerfile -t ghost-toolbox .

# Or via the monorepo Make target
make docker-build PRJ=ghost-toolbox

# Run the toolbox server
docker run --rm ghost-toolbox \
  toolbox-server --port 9090 --workdir /mnt/workspace
```

Installed tools inside the image:

| Tool | Installed via | Path |
|---|---|---|
| Cursor CLI (`agent`) | pinned tarball or official installer (see Dockerfile) | `/usr/local/bin/agent` → Cursor package |
| Claude CLI (`claude`) | mise (`npm:@anthropic-ai/claude-code`) | mise shim |
| GitHub CLI (`gh`) | official `.deb` from GitHub releases (`GH_CLI_VERSION`) | `/usr/bin/gh` |
| Go (`go`) | mise (`go` in `mise.toml`, aligned with repo `go.mod`) | mise shim |
| pnpm, node, python3 | mise | mise shims |

## Environment Variables

| Variable | Description |
|---|---|
| `CURSOR_AGENT_BIN` | Absolute path to the Cursor `agent` binary |
| `CLAUDE_AGENT_BIN` | Absolute path to the `claude` binary |
| `CURSOR_AGENT_ALLOWED_FOLDERS` | Comma-separated folder allowlist (optional security constraint) |

These can be set in `env.sh` or passed directly in the environment.

## Binary Lookup Order

Both `run-cursor-agent` and `run-claude-agent` resolve their binary the same way:

1. `env.sh` (sourced from `toolbox/devtools/env.sh` relative to the script)
2. Env var (`CURSOR_AGENT_BIN` / `CLAUDE_AGENT_BIN`) if set by env.sh or the caller
3. PATH lookup (`command -v agent` / `command -v claude`)
4. Error with instructions pointing to `env.sh`
