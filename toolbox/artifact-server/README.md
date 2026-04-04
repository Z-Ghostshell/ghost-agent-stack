# Artifact Server (container image)

This directory defines the **Docker image** for the GIS **Artifact System** sidecar: a small Go HTTP service (`cmd/artifact-server`) that stores **bare Git repositories** on a shared volume and exposes a **REST API** for creating repos, reading trees, logs, diffs, and file contents. Devtools agents interact with those repos through normal Git over `file://` (see `repo-git`); the service does not replace GitHub for public hosting—it is an **efficient, local-first** way to run **many small repos on one machine** (for example one logical repo per business, or large fan-out “one checkout per agent” workflows) without paying the cost of remote Git hosting per repository.

For architecture, API tables, permissions, and the full `repo-git` workflow, see **[`docs/artifact-system.md`](../../docs/artifact-system.md)**.

## What runs in the image

| Piece | Role |
|--------|------|
| `/app/artifact-server` | Go binary built from `./cmd/artifact-server` (repo root build context). |
| `/usr/local/bin/entrypoint.sh` | Shared entrypoint from `docker/entrypoint.sh`: optional **gcsfuse** mounts, optional **wait-for-sidecar** health gate, then `exec` the main command. |
| `/usr/bin/gcsfuse` | Copied from an Ubuntu stage so the entrypoint can mount GCS when `GCS_BUCKET` and `GCP_KEY_FILE` are set (same pattern as other GIS images). |

Default process: `entrypoint.sh` → `/app/artifact-server`.

## Ports and health

- **HTTP**: listens on **`LISTEN_ADDR`** (default **`:2369`**).
- **Health**: `GET /healthz` (used by Compose/K8s probes).

API base path: `http://<host>:2369/api/v1` — see `docs/artifact-system.md` for routes.

## Build context (important)

The `Dockerfile` expects the **repository root** as build context (`COPY . .` pulls the full Go module). Build from `gis/` root, for example:

```bash
docker build -f toolbox/artifact-server/Dockerfile -t artifact-system:local .
```

Compose in this repo uses `context: ..` with `dockerfile: toolbox/artifact-server/Dockerfile` for that reason.

## Runtime layout

- **`REPOS_DIR`** (default `/mnt/repos`): PVC or bind mount where **bare** repos live, one directory per `repo_id` (e.g. business slug). Must be shared with **toolbox-devtools** so `repo-git` can clone/push via `file:///mnt/repos/...`.
- **`TEMPLATES_DIR`** (default `/app/templates`): read-only tree of template sources; on startup the server seeds `/mnt/repos/templates/{name}.git` from these directories.
- **`RESEED_TEMPLATES`**: if true, existing template bare repos under `REPOS_DIR` are recreated from `TEMPLATES_DIR` on each start (dev / when templates change).

Optional **GCS backup** (inside the Go process): `GCS_BACKUP_BUCKET`, `GCS_BACKUP_INTERVAL` (default `1h`).

Full environment variable list: `docs/artifact-system.md` → Configuration.

## Permissions: `agents` group (GID 1500)

Bare repos are created by this container but **pushed to** by per-agent users in devtools. The image creates group **`agents`** with **GID 1500** and uses `/mnt/repos` so repos can be **group-writable** and match `toolbox/devtools` (same GID). See **Bare Repo Permissions** in `docs/artifact-system.md`.

## Example: local stack

`docker/docker-compose.world9.yml` builds this image as service **`artifact-system`**, publishes **`:2369`**, mounts a named volume on `/mnt/repos`, and mounts `architect/templates` at `/app/templates`. Use that file as a reference for wiring volumes and env vars.

## Related

- **Makefile**: `make build` produces `bin/artifact-server` alongside other binaries.
- **CI image smoke**: `docker/ci-tool-test.yml` references this Dockerfile for toolbox integration tests.
- **Design pointer**: `docs/design.md` (artifact sidecar).
