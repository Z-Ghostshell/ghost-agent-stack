# Dynamic world loading (idle vs boot-time vs runtime)

This document recaps the **dynamic world loader** design: Ghost can start **without** a world (idle control plane), optionally boot a world from **CLI / env**, and **load or unload** a world at runtime via **admin HTTP APIs**. The high-level bullets also appear under *World lifecycle* in [design.md](design.md).

---

## Goals

- **Fast bring-up**: HTTP server and Postgres can run before any world YAML is chosen.
- **Single active world**: At most one loaded world at a time; switching worlds is **unload → load**, not stack worlds.
- **Same YAML everywhere**: Boot-time file path and runtime `POST /api/admin/worlds/load` both use the same world-config YAML schema (`config.LoadWorldCfg`).
- **Clear client contract**: When idle, world-scoped routes fail predictably; liveness and admin surfaces keep working.

---

## Idle vs loaded

| State | Meaning |
|-------|---------|
| **Idle** | Process started with no world file (`IdleWorldCfg`): no `BootWorld`, no agents, no scheduler. `Plane.WorldLoaded()` is false. |
| **Loaded** | A world is active after **boot-time** `BootWorld` + `MarkWorldRuntimeAfterBoot`, or after **`LoadWorld`** from the admin API. `Plane.WorldLoaded()` is true. |

---

## Boot-time: CLI and environment

Resolution order for the config file path:

1. `--world-config <path>`
2. Deprecated `--config` (alias; mutually exclusive with `--world-config`)
3. `GHOST_CONFIG` env

If none are set, Ghost uses **idle** config (empty `world` / `world_id`, no agents).

After loading YAML, `config.ApplyEnvOverrides` and `config.ApplyWorldIDStoragePaths` run (same as runtime load).

**Boot path** (`cmd/ghost/main.go`): if `cfg.World != ""` **and** `cfg.Paths.Worlds != ""`, the process calls `BootWorld`, `BootFromStore` (restore dynamic agents), `StartScheduler`, and `MarkWorldRuntimeAfterBoot` (records loaded file basename and world name). Otherwise the process stays idle (no scheduler).

---

## Runtime: admin APIs

All paths are under the normal Ghost HTTP server (same port as the rest of the API). Typical dashboard flow: list configs → load by name → optional unload.

| Method | Path | Purpose |
|--------|------|---------|
| `GET` | `/api/admin/worlds/configs` | Lists `*.yaml` / `*.yml` files in the config directory (see below). Returns `config_dir` and `configs`. |
| `GET` | `/api/admin/worlds/status` | Returns `loaded`, `config_file`, `world_name`. |
| `POST` | `/api/admin/worlds/load` | JSON body `{"config":"<relative-file.yaml>"}`. Loads YAML, validates `world` and `paths.worlds`, then `Plane.LoadWorld`. **409** if a world is already loaded. |
| `POST` | `/api/admin/worlds/unload` | `Plane.UnloadWorld`. **409** if already idle. Stops Slack channels first on the server side. |

**Load semantics** (`internal/control/world_lifecycle.go`):

- Fails with `ErrWorldAlreadyLoaded` if a world is already active.
- `applyRuntimeConfig` (skill catalog, task catalog, templates).
- `BootWorld` on failure rolls back config to the previous snapshot.
- `BootFromStore` restores persisted dynamic agents (warnings on error).
- `startSchedulerLocked` starts the schedule poller.

**Unload semantics**:

- Stops scheduler; stops all agents; clears chat hub and world state.
- Re-applies **idle** world config (`IdleWorldCfg` + env overrides + storage paths) so the plane is consistent for the next load.

---

## Config directory and path rules

- **`GHOST_CONFIG_DIR`**: Directory scanned for list-config and for resolving relative paths on load. If unset, the code defaults to **`config`** (relative to the process working directory). In Docker, set it to the mounted tree (e.g. `/app/config`).
- **`ResolveConfigFile`**: Load requests must use a **relative** path under that directory, **`.yaml` or `.yml` only**, no `..`, no absolute paths (prevents traversal).

---

## Slack

- **Boot-time**: Slack is registered at startup only when the boot-time YAML enables Slack **and** `world` / `worlds` roots are set (`main.go`).
- **Runtime load**: After a successful `POST load`, `syncSlackChannelForWorld` may register Slack if the loaded YAML enables it and tokens are present.
- **Unload**: `UnloadWorld` is preceded by stopping Slack channels on the HTTP server.

---

## Scheduler

- Started after **boot-time** world init and after **runtime** `LoadWorld`.
- Stopped inside **`UnloadWorld`** (scheduler goroutine cancelled).

---

## HTTP contract when idle (`world_not_loaded`)

`Plane.WorldLoaded()` gates **world-scoped** handlers via `requireWorld` (`internal/api/world_idle.go`).

- **503** with JSON `{"error":"no world loaded","code":"world_not_loaded"}` and header `X-Ghost-World-Loaded: 0`.
- **`GET /healthz`**: remains **200** (process and DB are up).
- **`GET /api/agents`**: returns an **empty list** when idle (not a hard error), so simple clients can poll.
- **WebSocket** and other world-scoped APIs use the same gate; see usages of `requireWorld` in `internal/api/`.

Admin routes under `/api/admin/worlds/` do **not** require a loaded world (you need them to load one).

---

## Docker and local tooling (summary)

- **Local stack** (`make up` in the gis repo): uses `docker/docker-compose.yml`. Ghost defaults to **idle** unless **`GHOST_CONFIG`** (or `GHOST_CONFIG_DIR` + boot-time path) is set in `docker/.env.ghost`.
- **World9 business stack**: separate compose file and optional Makefile targets in `makefiles/world9.mk` (GCP-backed toolbox build, etc.) — not required for idle + dynamic load on the local compose file.

Storage layout and `world_id` paths are described in [storage.md](storage.md).

---

## Related docs

- [design.md](design.md) — *World lifecycle (idle vs boot-time)* and concept index.
- [control-plane.md](control-plane.md) — control plane and registries.
- [scheduler.md](scheduler.md) — schedule poller and `schedules` table.
- [channels.md](channels.md) — Slack behavior.
- [api.md](api.md) — REST surface (including tasks, agents, admin).
