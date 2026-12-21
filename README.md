<p align="center">
  <img src="https://res.bizs.app/web/ghost/ghost-main.webp" width="128" height="128" alt="Ghost" />
</p>

<h1 align="center">Ghost Agent Stack</h1>

<p align="center">
  <strong>Ghost</strong> runs many AI agents on one host, each with its own personality, rules, tools, and memory.
  <strong>GhostVault</strong> gives them (and Claude, Cursor, ChatGPT via MCP) encrypted, searchable long-term storage.
</p>

<p align="center">
  <a href="https://ghost.bizs.app/">ghost.bizs.app</a> ·
  <a href="https://ghostvault.bizs.app/">ghostvault.bizs.app</a>
</p>

---

## What's in the box

| Path | Component |
|------|-----------|
| [`go-projects/ghost`](go-projects/ghost) | Ghost agent server: control plane, agent loop, tools, scheduler, channels (Slack, mail), HTTP/WebSocket API, `ghostctl`, `tool-cli`, `skill-cli`, `loop-cli` |
| [`go-projects/ghostvault`](go-projects/ghostvault) | GhostVault: multi-tenant document store with hybrid search (pgvector + tsvector + trigram), versioning, retention, and an MCP bridge (`gvsvd`, `gvmcp`, `gvctl`) |
| [`go-projects/ghost-artifact`](go-projects/ghost-artifact) | Artifact sidecar: bare Git repositories over a REST API |
| [`projects/ghost-toolbox`](projects/ghost-toolbox) | Toolbox sidecar image (sandboxed devtools for agents) |
| [`fe-projects/ghost-dashboard`](fe-projects/ghost-dashboard) | Ghost admin dashboard (React + Vite) |
| [`fe-projects/ghostvault-dashboard`](fe-projects/ghostvault-dashboard) | GhostVault admin dashboard |
| [`go-libs/`](go-libs) | Shared Go libraries (`vaultcrypto`, `cloudlog`) |
| [`examples/`](examples) | Example worlds: `world0` (standalone team) and `world6` (Mafia Town) |

Each Go project is its own module and builds on its own. Docker images build from the repository root.

## Quick start

You only need [Docker](https://docs.docker.com/get-docker/).

```sh
make up
```

This starts:

| Service | URL |
|---------|-----|
| Ghost dashboard | http://localhost:5173 |
| Ghost API | http://localhost:2368 |
| GhostVault dashboard | http://localhost:5180 |
| GhostVault API | http://localhost:8080 |

Ghost starts idle. Open the dashboard and load a world (for example `world0-standalone-complex`), or call `POST /api/admin/worlds/load`. The setup flow in the dashboard walks you through LLM provider keys. Example worlds use OpenAI by default, so set `OPENAI_API_KEY` in the dashboard or in [`go-projects/ghost/docker/env.ghost`](go-projects/ghost/docker/env.ghost).

`make up-ghost` and `make up-vault` start each half on its own.

## Documentation

- Ghost: [`go-projects/ghost/docs/design.md`](go-projects/ghost/docs/design.md)
- GhostVault: [`go-projects/ghostvault/README.md`](go-projects/ghostvault/README.md) and [`go-projects/ghostvault/docs/`](go-projects/ghostvault/docs)
- How Ghost uses GhostVault: [`go-projects/ghostvault/docs/ghost-integration.md`](go-projects/ghostvault/docs/ghost-integration.md)

## Development

Go and Node versions are pinned in [`.tool-versions`](.tool-versions).

```sh
make build   # build every Go module
make test    # unit tests for every Go module
make lint    # golangci-lint for every Go module
```

See [`CONTRIBUTING.md`](CONTRIBUTING.md) for how changes flow into this repository.

## History

This repository was previously `Z-Ghostshell/ghost`. GhostVault v1 lived in `Z-Ghostshell/GhostVault`, which is archived; GhostVault v2 here is a redesign with no migration path from v1.

## License

[MIT + NO CLAUDE (`MITNC-1.0`)](LICENSE)
