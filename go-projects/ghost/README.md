# Ghost (GitS control plane)

Go module for the Ghost agent platform: HTTP/WebSocket API, agent loop, tools, scheduler, toolbox client, and CLIs. The artifact sidecar lives in [`../ghost-artifact`](../ghost-artifact); the toolbox image builds from [`../../projects/ghost-toolbox`](../../projects/ghost-toolbox).

Start with [`docs/design.md`](docs/design.md).

## Layout

| Path | Purpose |
|------|---------|
| `cmd/` | Binaries: `ghost`, `ghostctl`, `tool-cli`, `skill-cli`, `loop-cli`, `replay-cli` |
| `internal/` | Private packages (control plane, tools, sandbox, store, …) |
| `docker/` | Ghost image and its env file (`env.ghost`) |
| `toolbox/` | `devtools/` runtime assets (manifest, `bin/`) baked into the `ghost-toolbox` image |
| `architect/` | Built-in skills shipped with the engine |
| `docs/` | Design and API docs |

World YAML and architect content (archetypes, snippets, skills) are loaded at runtime. Examples live in [`../../examples`](../../examples).

## Build and test

From this directory:

```bash
go build ./...
go test ./...
go build -o bin/ ./cmd/...
```

Or from the repository root: `make build`, `make test`, `make lint`.

## Run

From the repository root:

```bash
make up-ghost
```

This starts Postgres, Ghost on `:2368`, the toolbox, and the dashboard on `:5173`. Ghost starts idle; load a world from the dashboard or with `POST /api/admin/worlds/load`.

## Docker image

```bash
docker build -f go-projects/ghost/docker/Dockerfile -t ghost:local .
```

Run it from the repository root: the image copies `go-libs/` next to the module.
