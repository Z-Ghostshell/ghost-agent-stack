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

Business repos follow the `default-business` template:

```
site/
├── index.html           ← main page (HTML with {{"{{PLACEHOLDER}}"}} vars)
├── terms.html
└── privacy.html
common/
├── business-info.yaml   ← structured data: identity, services, about, stats, etc.
├── about.md
├── privacy-policy.md
├── terms-of-service.md
└── MANIFEST.yaml
resource/
└── MANIFEST.yaml        ← media asset references (logo, hero image, favicon)
marketing/
├── planning.md          ← full marketing plan (canonical; not duplicated in knowledge)
├── MANIFEST.yaml
├── lead-gen/            ← 00000-template.md + per-run lead logs (00001.md, 00002.md, …)
├── channel-promotion/   ← 00000-template.md + per-run content batches (00001.md, 00002.md, …)
└── reporting/           ← 00000-template.md + per-run daily reports (00001.md, 00002.md, …)
```

### Commands

| Command | Purpose |
|---------|---------|
| `repo-git checkout <repo_id>` | Clone or pull the repo into `$AGENT_WORKSPACE/artifact-repo` |
| `repo-git commit-push --message "<msg>" --author "<name>"` | Stage all changes, commit, and push back |
| `repo-git status` | Show working copy git status |

### Workflow

1. **Get the slug** — read the `business-profile` knowledge entry (`business_slug` field).
2. **Checkout** — `repo-git checkout <slug>`. This clones the bare repo into your workspace (or pulls if already checked out).
3. **Edit files** — make changes inside `$AGENT_WORKSPACE/artifact-repo/`.
4. **Commit and push** — `repo-git commit-push --message "describe change" --author "<the agent name>"`.

### Error Handling

| Error | Cause | Recovery |
|-------|-------|----------|
| `checkout` — "bare repo not found" | Repo not initialized by the platform | Report as error — do not attempt to create the repo yourself |
| `commit-push` — "No changes to commit" | No files were modified | Investigate why edits were not written; re-run the editing step |
| `commit-push` — push conflict | Another agent pushed concurrently | Automatic rebase retry handles this; if it still fails, report to user |
