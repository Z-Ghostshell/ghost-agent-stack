# Contributing

Thanks for helping improve the Ghost Agent Stack. Use [issues](https://github.com/Z-Ghostshell/ghost-agent-stack/issues) for bugs and ideas, and pull requests for changes.

## How changes flow

This repository is published from the maintainers' private monorepo. Each sync lands as one commit titled `Sync from upstream <sha>`.

- Pull requests are reviewed and merged here as usual.
- After merging, a maintainer ports the change upstream, so the next sync carries it forward instead of overwriting it.
- If a sync ever drops your change, open an issue and link the PR.

## Layout

| Path | Role |
|------|------|
| `go-projects/ghost` | Ghost agent server and CLIs |
| `go-projects/ghostvault` | GhostVault server, MCP bridge, operator CLI |
| `go-projects/ghost-artifact` | Artifact (bare Git repo) sidecar |
| `projects/ghost-toolbox` | Toolbox sidecar image |
| `fe-projects/*-dashboard` | Admin dashboards (React + Vite) |
| `go-libs/` | Shared Go libraries |
| `examples/` | Example worlds and architect assets |

## Local development

- **Go** and **Node.js**: versions in [`.tool-versions`](.tool-versions) (`asdf install` or `mise install`).
- **npm**: pinned per dashboard in `package.json`. Run `corepack enable` once so `npm` resolves to the pinned version; each dashboard's `.npmrc` sets `engine-strict=true`.
- **Optional**: `golangci-lint` and `goimports`.

From the repository root:

```sh
make build test lint       # every Go module
make up                    # full stack in Docker
```

Each Go module also works on its own (`cd go-projects/ghost && go test ./...`).

## Pull requests

1. Keep each PR focused on one change.
2. Describe what changed and why, and link issues (`Fixes #123`).
3. Run `make test` and `make lint` for Go changes, and `npm run build` in the dashboard you touched.
4. Update the docs under the component's `docs/` folder when behavior changes.
