# Ghost in the Shell (GitS)

An agent engine in Go: many AI agents on a single host, each with personality, purpose, rules, and tools. Agents think, act, observe, and remember. They coordinate through schedules, channels (including Slack), inter-agent messaging, and optional **Ghost Whisper** evaluation on the heartbeat path.

**Go module:** [`github.com/Z-Ghostshell/ghost`](https://github.com/Z-Ghostshell/ghost)

**Public site:** [ghost.bizs.app](https://ghost.bizs.app/) — design overview, example worlds, roadmap, contribute, and contact (companion to `docs/`).

## Repository layout

| Path | Role |
|------|------|
| [`cmd/`](cmd/) | Binaries: `ghost`, `ghostctl`, `tool-cli`, `skill-cli`, `loop-cli`, `artifact-cli`, `artifact-server`, … |
| [`internal/`](internal/) | Core packages (agent loop, control plane, sandbox, tools, LLM, scheduler, …) |
| [`architect/`](architect/) | Worlds, archetypes, skills, snippets, and related markdown assets |
| [`dashboard/`](dashboard/) | Vite + React UI (optional) |
| [`docker/`](docker/) | Compose files for local stacks (select with `WORLD`, e.g. `world0`, `world9`) |
| [`docs/`](docs/) | Design and deep-dive documentation |

## Documentation

Start with [`docs/design.md`](docs/design.md) for architecture and a map to topics such as the HTTP/WebSocket API, storage, scheduler, skills, and channels.

The same story in lighter form, plus screenshots and navigation for newcomers, lives at **[ghost.bizs.app](https://ghost.bizs.app/)**.

## Prerequisites

- **[Docker](https://www.docker.com/)** — install from Docker’s site ([Get Docker](https://docs.docker.com/get-docker/))
- **Go** — version in [`go.mod`](go.mod); with [asdf](https://asdf-vm.com/), run `asdf install` (versions pinned in [`.tool-versions`](.tool-versions))
- **Node.js** — for `dashboard/` dev server and builds; with asdf, run `asdf install` (see [`.tool-versions`](.tool-versions))

Optional dev tooling: `golangci-lint` and `goimports` — same checks as [`CONTRIBUTING.md`](CONTRIBUTING.md) / pre-commit

Many deployments use **PostgreSQL** for durable memory, schedules, knowledge, and related state; file-backed fallbacks exist for development. Details: [`docs/storage.md`](docs/storage.md).

## Build and test

From the repository root:

```sh
make build     # ./bin: ghost, ghostctl, tool-cli, skill-cli, loop-cli, artifact-cli, artifact-server
make test      # go test with race detector (matches CI spirit)
make lint      # golangci-lint
make help      # all Makefile targets
```

CI runs `go build ./...` and `go test ./... -race` — see [`.github/workflows/test.yml`](.github/workflows/test.yml).

## Run locally (optional)

**Docker Compose** — Examples:

```sh
make up WORLD=world0   # Standalone Complex (single-operator sandbox)
make up WORLD=world6   # Mafia Town (multi-agent game world)
# Other stacks: WORLD=world1|world9|… — see the Makefile and docker/
```

This starts the Ghost control plane **and the dashboard** (web UI) together. Some stacks need extra setup (for example GCP token or world-specific devtools). See comments in the [`Makefile`](Makefile) and compose files under [`docker/`](docker/).

## License

This project is licensed under the [MIT License](LICENSE).

## Contributing

Contributions are welcome. Please read [`CONTRIBUTING.md`](CONTRIBUTING.md) before opening a pull request. Open source contribution is encouraged; questions and coordination: see the [Contribute](https://ghost.bizs.app/contribute.html) page and email on that site.
