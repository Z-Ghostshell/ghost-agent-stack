## Artifact Repo

Each business has a versioned artifact repo identified by its **business slug**.
The slug is in the `business-profile` knowledge entry (fields `business_slug` / `artifact_repo_id` — same value).
Read that entry to get the repo ID before any repo operation.

The repo is pre-created by the platform — you never need to initialize it.

### Architecture

Bare repos live at `/mnt/repos/{business_slug}/`. Multiple agents for the same business all clone and push to the same bare repo. Each agent's working copy is at `$AGENT_WORKSPACE/artifact-repo`.

```
Bare repo (/mnt/repos/{slug}/)
    ↕  clone / push (file:// protocol)
Working copy ($AGENT_WORKSPACE/artifact-repo)
    ↕  file edits
Agent tools write files here
```

### Repo File Structure

New business repos are cloned from the `default-business` **website** template:

```
site/
├── index.html
├── about.html
├── services.html
├── pricing.html
├── blog.html
├── contact.html
├── faq.html
├── terms.html
├── privacy.html
└── style.css
common/
├── business-info.yaml   ← structured data: identity, services, about, stats, etc.
├── about.md
├── privacy-policy.md
├── terms-of-service.md
└── MANIFEST.yaml
resource/
└── MANIFEST.yaml        ← media asset references (logo, hero image, favicon)
```

Marketing files (`marketing/planning.md`, lead-gen logs, and similar) are **not**
in the template. The marketing agent creates them when planning or promotion
tasks run.

### Commands

Ghost exposes these as **`devtools.*` tools** (same CLI as `repo-git` / `cursor-agent` in the devtools sidecar). Prefer the tool names below in function calls.

| Tool / args | Purpose |
|---------------|---------|
| `devtools.repo-git` — `checkout <repo_id>` | Clone or pull the repo into `$AGENT_WORKSPACE/artifact-repo` |
| `devtools.repo-git` — `commit-push --message "<msg>" --author "<name>"` | Stage all changes, commit, and push back |
| `devtools.repo-git` — `status` | Show working copy git status |
| `devtools.cursor-agent` — `--folder /workspace/artifact-repo --rules website-builder --prompt "..."` | Website file edits via Cursor Agent; `/workspace/artifact-repo` is the sandbox path (`$AGENT_WORKSPACE/artifact-repo` works only when shell-expanded). See **`build-business-website`** skill. |

### Workflow

1. **Get the slug** — read the `business-profile` knowledge entry (`business_slug` field).
2. **Checkout** — `devtools.repo-git` with `checkout <slug>`. This clones the bare repo into your workspace (or pulls if already checked out).
3. **Edit files** — make changes inside `$AGENT_WORKSPACE/artifact-repo/`. For site HTML and `common/` copy, prefer **`devtools.cursor-agent`** (with the right `--rules` profile) so edits run in the same devtools sandbox as `repo-git`. **`workspace.write`** targets the same workspace PVC as remote devtools when configured, but if **`repo-git status`** still shows a clean tree after an edit, the write did not land in the git working copy (wrong path, or content identical to `HEAD`) — fix the edit path, then **`commit-push`**.
4. **Commit and push** — `devtools.repo-git` with `commit-push --message "describe change" --author "<the agent name>"`.

> **Path callout (`--folder`)** — `devtools.*` tools run inside the per-exec sandbox where the agent tree is bind-mounted at **`/workspace`** and `/mnt/workspace` is hidden. For `devtools.cursor-agent` / `devtools.claude-agent`, pass the sandbox path **`/workspace/artifact-repo`** (or the shell-expanded `$AGENT_WORKSPACE/artifact-repo`). Never pass a literal `/mnt/workspace/...` path — the wrapper now rewrites the common `artifact-repo` shape and errors clearly on other variants, but host-side paths will never resolve inside the sandbox.

### Error Handling

| Error | Cause | Recovery |
|-------|-------|----------|
| `checkout` — "bare repo not found" | Repo not initialized by the platform | Report as error — do not attempt to create the repo yourself |
| `commit-push` — "No changes to commit" | Staged diff empty — no file changes vs `HEAD`, or edits never hit the clone | Run **`devtools.repo-git status`** first. If clean after you edited, re-save via **`devtools.cursor-agent`** / correct workspace-relative path under `artifact-repo/`; do not assume **`workspace.write`** committed anything until **`status`** shows modifications |
| `commit-push` — push conflict | Another agent pushed concurrently | Automatic rebase retry handles this; if it still fails, report to user |
