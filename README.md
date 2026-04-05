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
| [`docker/`](docker/) | Compose for local stack (`make up`); optional per-world compose files under the same directory |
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

**Docker Compose** — `make up` is enough to bring up the local stack (Postgres, Ghost, dashboard, toolbox devtools). Ghost starts **idle** until you load a world; use **dynamic world loading** from the dashboard or `POST /api/admin/worlds/load` (see [`docs/world-loader.md`](docs/world-loader.md)). Optionally set `GHOST_CONFIG=/app/config/<file>.yaml` in [`docker/env.ghost`](docker/env.ghost) if you want a world YAML at boot.

**Setup** — Copy or edit [`docker/env.ghost`](docker/env.ghost): uncomment and set any variables you need (admin key, optional API keys, URLs, etc.). Values there are boot-time defaults; secrets you save in **Dashboard → Config** are stored in PostgreSQL and **override** matching environment variables in the Ghost process when both are set.

**Example worlds** — The bundled YAMLs [`config/world0-standalone-complex.yaml`](config/world0-standalone-complex.yaml), [`config/world1-tachikoma-config.yaml`](config/world1-tachikoma-config.yaml), and [`config/world6-mafia-config.yaml`](config/world6-mafia-config.yaml) (world0, world1, world6) point at archetypes under [`architect/worlds/`](architect/worlds/) that default to **OpenAI** with **`gpt-5.4-mini`** in each agent’s `config.md`. Set **`OPENAI_API_KEY`** (env or dashboard) before running those worlds.

See the [`Makefile`](Makefile) and [`docker/`](docker/) for other targets and compose variants.

## License

This project is licensed under the [MIT License](LICENSE).

## Contributing

Contributions are welcome. Please read [`CONTRIBUTING.md`](CONTRIBUTING.md) before opening a pull request. Open source contribution is encouraged; questions and coordination: see the [Contribute](https://ghost.bizs.app/contribute.html) page and email on that site.
