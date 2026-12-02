# GitHub repo management (`github-repo`)

Design recap for external GitHub repositories cloned into agent workspaces: the `devtools.github-repo` tool, HTTPS authentication, Ghost APIs, dashboard UI, and Docker wiring.

**Related:** [Agent workspace](agent-workspace.md) (where repos live), [Tools](tools.md) (tool listing), [GitS HTTP API](api.md) (general API patterns).

---

## Goals

- Let agents (and the dashboard) **clone, pull, push, commit, and list** GitHub repos under each agent’s workspace without using the platform artifact-repo system (`repo-git`).
- Support **HTTPS token auth** in devtools, with optional **per-agent** token injection from the API or dashboard.
- Give operators a **clear place** to configure tokens in Docker without compose accidentally wiping `env_file` values.

---

## Layout on disk

Repos are stored under the agent workspace:

```
$AGENT_WORKSPACE/repos/<name>/
```

`AGENT_WORKSPACE` is set by Ghost on each devtools `/exec` request (and in the sandbox environment). The `github-repo` script requires it.

---

## `github-repo` (devtools binary)

**Location:** `toolbox/devtools/bin/github-repo`
**Tool name:** `devtools.github-repo` (enable via `github-repo` in archetype `config.md` tools list)

### Commands (summary)

| Command | Purpose |
|--------|---------|
| `clone <url> [--name <dir>] [--branch <b>]` | Clone into `repos/<name>/` |
| `pull [<repo>]` | `git pull` |
| `push [<repo>] [--branch <b>]` | `git push` (requires auth) |
| `commit [<repo>] --message <msg>` | Stage all + commit |
| `status [<repo>]` | `git status` |
| `list` | Human-readable table |
| `list --json` | Machine-readable JSON (for Ghost list API) |
| `branch …` | List/create branches |
| `pr create [<repo>] --title … [--body …] [--base …] [--head …]` | `gh pr create` in the repo; on failure prints a `/pull/new/<branch>` URL |
| `pr url [<repo>]` | Print `https://github.com/org/repo/pull/new/<branch>` for the current branch |
| `gh [<repo>] -- <args>…` | Passthrough: run `gh` with that repo as `cwd` |
| `remove <repo>` | Delete `repos/<repo>/` |

**PRs:** Use `pr create` / `pr url` / `gh … --` from this tool so PR work does not depend on `tool.cli` allowlists. For ad-hoc `gh` via `tool.cli`, the shell policy classifies by the first token (`cd … && gh` is denied if `cd` is not allowlisted; use a single `gh …` invocation or `gh -R org/repo …`).

### Authentication modes (priority)

1. **Token (HTTPS)** — If `GITHUB_TOKEN` or `GH_TOKEN` is set, the script exports `GIT_ASKPASS=github-askpass` and uses token mode. If only `GH_TOKEN` is set, `GITHUB_TOKEN` is set from it so `github-askpass` and `git` see a single credential. If only `GITHUB_TOKEN` is set, `GH_TOKEN` is set from it for `gh`.
2. **SSH** — If `/etc/github-ssh/id_ed25519` exists, `GIT_SSH_COMMAND` is set.
3. **Public** — No credential; **public clone/pull** can work; **push** (and private remotes) fail with an explicit error.

**`github-askpass`:** `toolbox/devtools/bin/github-askpass` — returns the token for password prompts; username `x-access-token` for GitHub HTTPS.

**Note:** Cloning a **public** repo succeeds without a token; **push** always needs token or SSH. That distinction matters when debugging “clone works, push doesn’t.”

---

## Toolbox-server (where `github-repo` runs)

`github-repo` does **not** run inside the Ghost container. It runs in the **devtools** toolbox-server process, inside the per-agent sandbox (see [Agent workspace](agent-workspace.md)).

### Environment passthrough

`cmd/toolbox-server/sandbox.go` copies these from the **toolbox-server process** into the sandbox when set (unless the same key is already present in the per-request `env` from Ghost):

- `CURSOR_API_KEY`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `OPENAI_BASE_URL` — coding agents (OpenAI-compatible clients)
- `GITHUB_TOKEN`, `GH_TOKEN` — `devtools.github-repo` / `gh`

Per-request `env` from Ghost (via `RemoteExecutor`) is merged as well; Ghost sends `AGENT_ID`, `AGENT_WORKSPACE`, and decrypted **devtools_secrets** (global / team / agent) plus optional `PATCH` runtime overrides.

### Docker Compose

For the local stack (`docker/docker-compose.yml`), the **`toolbox-devtools`** service must receive the token. The **`ghost`** service does not need `GITHUB_TOKEN` for `devtools.github-repo` itself.

**Important:** Do not set `GITHUB_TOKEN=${GITHUB_TOKEN:-}` in Compose `environment:` if you rely on `env_file` (e.g. `docker/.env.ghost`). Compose interpolates `${…}` from the **host** when parsing the file; an empty host value overrides variables loaded from `env_file` and can **clear** tokens. Prefer defining `GITHUB_TOKEN` / `GH_TOKEN` only in `env_file`, or use host export without empty overrides.

---

## Ghost control plane

### Remote devtools executor

Ghost builds a `toolbox.RemoteExecutor` per agent (devtools URL, workdir = agent workspace). Env is merged as:

- **Base:** `AGENT_ID`, `AGENT_WORKSPACE`
- **Extras:** decrypted per-agent secrets + `PATCH /api/agents/{id}/env` overrides

Implementation: `internal/control/agent_devtools.go`, `managedAgent` in `internal/control/control.go`, thread-safe `SetEnv` / snapshots in `internal/toolbox/remote.go`.

### Encrypted secrets

When `SESSION_SECRET` is set at Ghost startup, it is also used as `SecretsMasterKey` for AES-GCM blobs under `{DataDir}/agent-secrets/{agent_id}.enc`. Storing `GITHUB_TOKEN` there merges into the devtools env for that agent.

### HTTP API (summary)

| Method | Path | Role |
|--------|------|------|
| `PATCH` | `/api/agents/{id}/env` | Merge runtime env into devtools (e.g. tokens) |
| `GET` | `/api/agents/{id}/secrets` | Masked secret previews |
| `POST` | `/api/agents/{id}/secrets` | Persist encrypted secrets + inject into devtools |
| `GET` | `/api/agents/{id}/workspace/repos` | `github-repo list --json` |
| `POST` | `/api/agents/{id}/workspace/repos` | Clone (`{ url, name?, branch? }`) |
| `POST` | `/api/agents/{id}/workspace/repos/{name}/{action}` | `pull` \| `push` \| `status` \| `remove` |

Agents must exist (or be restorable from Postgres) or these return **404**. Missing secret configuration returns **503**, not 404.

**Implementation:** `internal/api/handler_workspace.go`, `internal/api/handler_secrets.go`, `internal/api/server.go`.

---

## Dashboard

**Module:** `dashboard/src/features/repos/`, `dashboard/src/pages/ConfigPage.tsx` (Repos tab)

- **Repo sidebar** — Shown when `GET /api/agents/{id}/tools` includes `devtools.github-repo`. Expanded: lists repos, clone form, pull/push/status/remove, credentials modal. **Collapsed rail:** repo count, compact selectable repo names (same `repo_context` as expanded), “expand to clone” (+), and load/error affordances without opening the full panel.
- **Config → Repos** — Operator view: short notes on workspace paths, `devtools.github-repo`, and that `GITHUB_TOKEN` / `GH_TOKEN` must reach **toolbox-devtools**; link to **Secrets** for scoped keys; table of agents with per-repo **Delete** (same `remove` action as chat) plus **Open in Chat** (`/chat?agent=…`).
- **Credentials** — `POST …/secrets` when available; falls back to `PATCH …/env` if secrets storage is not configured.
- **Chat context** — Optional `repo_context` on WebSocket messages (`name`, `branch`, `path`). Ghost prepends a short system hint so the model knows which repo directory to use.

**Paths:** `dashboard/src/api/ghostPaths.ts`, `dashboard/src/features/chat/chatManager.ts`, `dashboard/src/pages/ChatPage.tsx`.

---

## WebSocket `repo_context`

Client may send:

```json
{
  "content": "…",
  "repo_context": { "name": "my-repo", "branch": "main", "path": "repos/my-repo" }
}
```

Ghost formats a line like `[Repo context: my-repo (main) at $AGENT_WORKSPACE/repos/my-repo]` before the user text (see `internal/api/websocket.go`).

---

## Operational checklist

1. Enable **`github-repo`** in the agent archetype `config.md` tools list.
2. Ensure **devtools** is reachable (`toolbox-devtools` healthy; Ghost probes `localhost:9090` / `toolbox-devtools:9090`).
3. Provide **GITHUB_TOKEN** or **GH_TOKEN** in **`toolbox-devtools`** (env file or secure host env), **or** per-agent via dashboard / `POST secrets` / `PATCH env`.
4. After changing Compose env, **recreate** the devtools container so the process picks up new variables.

---

## Source index

| Area | Path |
|------|------|
| CLI | `toolbox/devtools/bin/github-repo`, `github-askpass` |
| Sandbox env | `cmd/toolbox-server/sandbox.go` |
| Executor / env merge | `internal/toolbox/remote.go`, `internal/control/agent_devtools.go`, `internal/control/agent_secrets.go` |
| API handlers | `internal/api/handler_workspace.go`, `handler_secrets.go` |
| WS hint | `internal/api/websocket.go` |
| Types | `pkg/types/types.go` (`RepoContext`) |
| Dashboard | `dashboard/src/features/repos/*` |
| Local stack | `docker/docker-compose.yml` (`toolbox-devtools`; optional `GHOST_CONFIG` in `.env.ghost` for boot-time world) |
