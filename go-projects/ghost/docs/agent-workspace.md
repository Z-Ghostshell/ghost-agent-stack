# Agent Workspace

Ghost is a multi-agent hosting platform where multiple agents share the same infrastructure (a Ghost server container and one or more toolbox containers). Each agent needs an isolated, persistent place to store its output — source code, generated images, documents — without interfering with other agents.

## Problem

Without workspace isolation, agents default to writing files inside the Ghost container's local filesystem (e.g. `/app/data/agents/{id}/repos/`). This has several issues:

- **Ephemeral**: container-local storage disappears on restart or redeployment.
- **Not shared**: toolbox containers cannot see files the Ghost container wrote, and vice versa.
- **No multi-tenant isolation**: agents from different users can collide if they write to the same paths.
- **Lexical-only path checks**: previous workspace tools enforced agent-scoped paths in Go code but a `cli` command could bypass this with `cat /mnt/workspace/other-agent/...`.
- **Single OS user**: all agents shared the `agent` Linux user in toolbox containers, so any toolbox command could read/write any agent's workspace.

## Solution: Sandboxed Workspace with Mount Namespace Isolation

Agent workspaces are stored on a PVC mounted at `/mnt/workspace`. The devtools-toolbox container owns all workspace access and enforces per-agent isolation through Linux mount namespaces and per-agent Linux users. The Ghost container acts as a pure control plane with no workspace mount.

### Mount 1 — Agent Workspace (`/mnt/workspace`)

| Property | Value |
|----------|-------|
| Mounted on | **Devtools container only** (not Ghost) |
| Backend | PVC or Docker volume — **not** GCS; agent files stay on block storage mounted at `WORKSPACE_ROOT` |

Each agent gets a directory at `/mnt/workspace/{agent_id}/`. On every exec request, the toolbox-server creates a **mount namespace** that bind-mounts only the requesting agent's directory to `/workspace` inside the namespace, then hides `/mnt/workspace` entirely. The agent process literally cannot see other agents' directories.

### Mount 2 — Ghost Data (`/mnt/data`)

| Property | Value |
|----------|-------|
| Mounted on | Ghost container only |
| GCS prefix | Configurable via `GCSFUSE_OPTIONS_2` (e.g. `--only-dir local/ghost-data`) |
| Env vars | `GCS_BUCKET_2`, `GCS_BUCKET_MOUNT_PATH_2=/mnt/data`, `GCSFUSE_OPTIONS_2` |
| Permissions | `0700` (Ghost engine only) |

Ghost's internal runtime state lives here:

- Agent memory (`/mnt/data/agents/{id}/memory/*.md`)
- Agent skill state (`/mnt/data/agents/{id}/skills.yaml`)
- Event WAL (`/mnt/data/events/events.jsonl`)
- World state (`/mnt/data/world/state.json`)

Toolbox containers never see this mount.

### Mount 3 — Shared Read-Only Resources (`/mnt/shared-readonly`)

| Property | Value |
|----------|-------|
| Mounted on | Devtools container only |
| Sub-directories | `site-templates/`, and other shared resources |
| Permissions | Read-only |

Shared resources (e.g. site templates) are mounted at `/mnt/shared-readonly/` via gcsfuse. Inside each agent's mount namespace, this mount is inherited from the parent namespace and remains accessible at `/mnt/shared-readonly/`. The gcsfuse mount options (`--file-mode=444 --dir-mode=555`) enforce read-only access. The `workspace.read` tool resolves virtual prefixes (e.g. `site-templates/foo.html`) to the shared physical path. `workspace.write` rejects any path targeting a shared prefix.

## How It Works

### Agent Setup (control plane)

When the Ghost engine boots an agent, `control.go` computes the data path and resolves remote services:

```
DataDir = /mnt/data/agents/{agent_id}    (internal state, Ghost-only)
```

The workspace is accessed exclusively through the devtools toolbox-server via HTTP. Ghost resolves a `RemoteWorkspaceClient` and `RemoteExecutor` targeting the devtools container at startup.

### Per-Exec Isolation Flow

```
Ghost → POST /exec {command, agent_id, workdir, env}
    → toolbox-server (running as root)
        → getOrCreate Linux user for agent (deterministic UID from FNV32 hash)
        → unshare(CLONE_NEWNS) → new mount namespace
            → mount --bind /mnt/workspace/{agent_id} /workspace
            → umount -l /mnt/workspace  (hide other agents)
            → /mnt/shared-readonly inherited from parent (gcsfuse, read-only)
            → setpriv --reuid=UID --regid=GID (drop to agent user)
            → bash -c "$command" (runs in /workspace)
        → stdout/stderr/exit_code → JSON response → Ghost
```

### The `/workspace` Virtual Mount Point

`/workspace` does **not** exist as a real directory on the host filesystem — it is a virtual mount point created per-exec by the sandbox's mount namespace. The Dockerfile creates an empty `/workspace` directory as a mount target. On each exec, `unshare --mount` creates an isolated filesystem view where:

- `/mnt/workspace/{agent_id}` is bind-mounted onto `/workspace`
- `/mnt/workspace` is then lazily unmounted (hiding other agents)

The effect is that an agent running `ls /workspace` sees its own files (e.g. `artifact-repo/`, `repos/`), not a directory listing of `/mnt/workspace/`. The env vars `AGENT_WORKSPACE=/workspace` and `HOME=/workspace` are set to match. All tools (`repo-git`, `github-repo`, `cursor-agent`, `claude-agent`) use `/workspace` as the working root.

**Outside the sandbox** (e.g. in `toolbox-server` itself, or `workspace.read`/`workspace.write` handlers), the physical path is `/mnt/workspace/{agent_id}/`. The mapping between the two is:

| Context | Path to agent's `artifact-repo` | Path to agent's GitHub repos |
|---------|------|------|
| Inside sandbox (agent sees) | `/workspace/artifact-repo` | `/workspace/repos/<name>` |
| Outside sandbox (toolbox-server) | `/mnt/workspace/{agent_id}/artifact-repo` | `/mnt/workspace/{agent_id}/repos/<name>` |

### Git Configuration

Sandboxed processes receive git config via environment variables. See [Artifact System — Git in the sandbox](artifact-system.md#git-in-the-sandbox) for full details.

- `GIT_CONFIG_COUNT=2` with `core.fileMode=false` and `core.sharedRepository=umask`
- System gitconfig (`/etc/gitconfig`) sets `safe.directory = *` (cannot be set via env)

### workspace.read / workspace.write

These tools route through the toolbox-server's HTTP endpoints:

```
Ghost → POST /workspace/read  {agent_id, path} → toolbox-server → file content
Ghost → POST /workspace/write {agent_id, path, content} → toolbox-server → OK
```

The toolbox-server resolves paths against the agent's workspace (`/mnt/workspace/{agent_id}/`) or shared directories. It validates that paths cannot escape via `../` (defense-in-depth alongside mount namespace isolation).

### Container Mounting

The agent workspace PVC is mounted at `/mnt/workspace` by the Kubernetes volume definition. The Docker entrypoint handles any gcsfuse mounts (shared read-only resources, Ghost data) before starting the application. For each `GCS_BUCKET_{i}` / `GCS_BUCKET_MOUNT_PATH_{i}` pair, the entrypoint runs gcsfuse and waits up to 30 seconds for the mount.

## Filesystem Layout

```
/mnt/workspace/                         ← PVC (devtools only)
├── engineer-acme_corp_12345/
│   ├── artifact-repo/                  ← repo-git working copy (artifact system)
│   ├── repos/                          ← github-repo clones (external GitHub repos)
│   │   ├── frontend-app/
│   │   └── backend-api/
│   ├── artifacts/                      ← generated images, videos, documents
│   └── ...
├── marketing-acme_corp_12345/
│   └── artifacts/
└── assistant-acme_corp_12345/
    └── ...

/mnt/shared-readonly/                   ← read-only shared resources (devtools only)
└── site-templates/
    ├── style/
    │   └── styles.json
    └── ...

/mnt/data/                              ← Ghost internal state (GCS via gcsfuse or local volume, depending on stack)
├── agents/
│   ├── engineer-acme_corp_12345/
│   │   ├── memory/
│   │   │   └── 1709913600.md
│   │   └── skills.yaml
│   └── marketing-acme_corp_12345/
│       └── ...
├── events/
│   └── events.jsonl
└── world/
    └── state.json
```

## Cross-Agent Access

Cross-agent workspace access is **blocked by default**. Each agent's mount namespace only contains their own workspace at `/workspace`. An agent cannot access `/mnt/workspace/other-agent/` because `/mnt/workspace` is unmounted within the namespace.

For collaboration scenarios (e.g., marketing reading a site the engineer built), agents must exchange data through Ghost syscalls (e.g. `syscall.state.read/write`) or shared read-only resources.

## Environment Variables Reference

Agent workspace data lives under `WORKSPACE_ROOT` on a **volume** (Kubernetes PVC or Docker named volume). That path is never a GCS bucket.

Optional **gcsfuse** mounts (separate from workspace storage) may back Ghost’s `/mnt/data` and devtools shared read-only dirs; those use `GCS_BUCKET` / `GCS_BUCKET_MOUNT_PATH` / `GCSFUSE_OPTIONS` (or numbered variants) plus `GCP_KEY_FILE` when enabled.

### Ghost container (pure control plane)

| Variable | Example | Purpose |
|----------|---------|---------|
| `GCP_KEY_FILE` | `/gcp_sa/key.json` | Service account key for gcsfuse when mounting `/mnt/data` from GCS |
| `GCS_BUCKET`, `GCS_BUCKET_MOUNT_PATH`, `GCSFUSE_OPTIONS` (or `GCS_BUCKET_2`, …) | e.g. `/mnt/data`, `--only-dir local/ghost-data` | Optional: ghost internal state at `/mnt/data` |
| `GHOST_DATA_DIR` | `/mnt/data` | Tells the Go engine where internal data lives |

Ghost no longer mounts `/mnt/workspace` or sets `WORKSPACE_DIR`. All workspace access is proxied through devtools.

### Devtools container

| Variable | Example | Purpose |
|----------|---------|---------|
| `WORKSPACE_ROOT` | `/mnt/workspace` | Base directory for all agent workspaces (volume mount) |
| `GCS_BUCKET`, `GCS_BUCKET_MOUNT_PATH`, `GCSFUSE_OPTIONS` | _(optional)_ | Only when shared read-only dirs are gcsfuse-backed (e.g. site templates) |
| `GCP_KEY_FILE` | `/gcp_sa/key.json` | Service account key for gcsfuse when those mounts are used |
| `SHARED_DIRS` | `site-templates:/mnt/shared-readonly/site-templates` | Virtual prefix → physical path mapping for workspace.read |
| `TOOLCHAIN_PATH` | `/opt/toolchain/mise/shims` | Extra PATH for sandboxed agents (mise shims include python3, pnpm, claude-code, ...) |

### Per-request (injected by Ghost into each execution)

| Variable | Value | Purpose |
|----------|-------|---------|
| `AGENT_ID` | `engineer-acme_corp_12345` | Current agent identity |
| `AGENT_WORKSPACE` | `/workspace` | Agent's workspace (namespace-relative) |

## Security

- **Mount namespace isolation**: Each exec creates a new mount namespace where only the requesting agent's workspace is visible at `/workspace`. Other agents' directories are unreachable.
- **Per-agent Linux users**: Deterministic UIDs from FNV32 hash of agent ID. All agent users belong to the `agents` group. Processes run under the agent's UID/GID via `setpriv`.
- **Ghost has no workspace mount**: The Ghost container is a pure control plane with no access to `/mnt/workspace`. All workspace operations go through the devtools HTTP API.
- **Shared directories are read-only**: gcsfuse enforces read-only access via `--file-mode=444 --dir-mode=555`. `workspace.write` rejects any path matching a shared prefix.
- **Path traversal defense**: `workspace.read` and `workspace.write` validate `filepath.Clean` paths and check `isUnderDir` — defense-in-depth alongside namespace isolation.
- **Per-agent cgroups** (optional): Resource limits (memory, CPU, PIDs) at `/sys/fs/cgroup/toolbox/{agent_id}/`.

## Local Development

Local dev always uses docker-compose (ghost + devtools containers). In docker-compose, workspace uses a Docker named volume (ext4). The mount namespace isolation works identically in both environments.

## Related Docs

- [Storage Design](storage.md) — full storage architecture including PostgreSQL
- [Toolbox Containers](toolbox-containers.md) — how Ghost communicates with toolbox containers
- [Artifact System](artifact-system.md) — platform-hosted git repos, `repo-git` tool, sandbox git configuration
- [Tools — GitHub Repos](tools.md#github-repos) — external GitHub repository management via `github-repo` tool
