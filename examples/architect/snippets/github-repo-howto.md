## GitHub Repos

Clone and manage external GitHub repositories directly in your workspace using
the `github-repo` tool. Authentication (HTTPS token or SSH) is handled
automatically via environment — you do not configure credentials.

**Prefer `github-repo` for GitHub work** (clone, branch, commit, push, PRs, `gh`) — not raw
`git` in `tool.cli`. The helper sets committer identity and avoids `tool.cli` allowlist issues; long exploratory shell pipelines are often denylisted. **`tool.cli`** classifies by the **first token** — `cd … && gh …` fails when `cd` is not allowlisted; use **`github-repo pr create`** / **`github-repo gh … --`** instead. Workspace root is
`$AGENT_WORKSPACE` (paths like `repos/<name>/file` for `workspace.read` /
`workspace.write` — do not assume `/mnt/workspace/...`).

### Architecture

```
GitHub (github.com)
    ↕  clone / push (HTTPS + token or SSH)
Working copies ($AGENT_WORKSPACE/repos/<name>/)
    ↕  file edits
Agent tools and coding agents work here
```

### Commands

| Command | Purpose |
|---------|---------|
| `github-repo clone <url> [--name <dir>] [--branch <b>]` | Clone a repo into `$AGENT_WORKSPACE/repos/<name>/` |
| `github-repo pull [<repo>]` | Pull latest changes |
| `github-repo push [<repo>] [--branch <b>]` | Push committed changes |
| `github-repo commit [<repo>] --message <msg>` | Stage all + commit |
| `github-repo status [<repo>]` | Show git status |
| `github-repo list` | List all cloned repos |
| `github-repo branch [<repo>] [--create <name>]` | List or create branches |
| `github-repo pr create [<repo>] --title … [--body …]` | Create a PR via `gh` (after push) |
| `github-repo pr url [<repo>]` | Print `/pull/new/…` URL for the current branch |
| `github-repo gh [<repo>] -- <gh-args>…` | Run `gh` in the repo directory |
| `github-repo remove <repo>` | Delete a repo from workspace |

When only one repo is cloned, the `<repo>` argument can be omitted. If user
context already points at a repo under `repos/<name>/`, you may skip clone and
use `status` / `branch` / `commit` / `push` directly.

### Workflow

1. **Clone** — `github-repo clone <url>`. Accepts both HTTPS and SSH URL formats.
2. **Edit files** — use `workspace.write`, `tool.cli`, or delegate to `cursor-agent`/`claude-agent` with `--folder $AGENT_WORKSPACE/repos/<name>`.
3. **Commit** — `github-repo commit <name> --message "describe change"`.
4. **Push** — `github-repo push <name>`.
5. **PR** (optional) — after a successful push, `github-repo pr create <name> --title "…" --body "…"`, or `github-repo pr url <name>` for the browser link. For other `gh` commands: `github-repo gh <name> -- pr view 1`. If using raw `tool.cli`, the first token must be allowlisted (e.g. `gh -R org/repo pr create …`); **never** pass a filesystem path to `gh -R`.

### Error Handling

| Error | Cause | Recovery |
|-------|-------|----------|
| `command not in CLI policy allowlist` | e.g. `cd` or `gh` as first token not on tier list | Use `github-repo pr create` / `github-repo gh … --`; or single `gh -R org/repo …` if `gh` is allowlisted |
| Wrong path under `/mnt/workspace` | Host path assumption | Use `$AGENT_WORKSPACE/repos/...` |
| "Author identity unknown" | Raw `git commit` without identity | Use `github-repo commit` |
| "directory already exists" | Name collision with existing repo | Use `--name <alternate>` for a different directory name |
| "Push requires authentication" | No token or SSH key configured | Report to user — platform configuration issue |
| Clone 404 | Private repo without auth, or wrong URL | Verify URL; check authentication availability |
| "multiple repos exist" | Repo name omitted with 2+ repos | Specify the repo name explicitly |
