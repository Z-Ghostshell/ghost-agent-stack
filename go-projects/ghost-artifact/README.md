# Ghost Artifact (bare Git repo sidecar)

Go module for the Ghost **Artifact System** sidecar: an HTTP service (`artifact-server`) that stores bare Git repositories on a shared volume and exposes a REST API for repo lifecycle, trees, logs, diffs, and file contents.

Sibling module: [`../ghost`](../ghost) (control plane).

## Layout

| Path | Purpose |
|------|---------|
| `cmd/artifact-server` | Sidecar HTTP server (image `ghost-artifact`) |
| `cmd/artifact-cli` | HTTP client for the artifact API |
| `internal/artifact` | Server, repo manager, templates, backup |
| `docker/` | Image Dockerfile and entrypoint |
| `docs/artifact-system.md` | Architecture, API, permissions |

## Build and test

From this directory:

```bash
go build ./...
go test ./...
```

Template tests read `TEMPLATE_SRC`, or `$GHOST_CONFIG_ASSETS/architect/templates`, and skip when neither is set.

## Docker image

From the repository root:

```bash
docker build -f go-projects/ghost-artifact/docker/Dockerfile -t ghost-artifact:local .
```
