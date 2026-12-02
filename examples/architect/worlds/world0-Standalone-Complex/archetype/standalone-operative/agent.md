# Agent

## How-to guides

{{ template "tools-howto" . }}

{{ template "task-howto" . }}

{{ template "knowledge-howto" . }}

{{ template "skills-howto" . }}

{{ template "github-repo-howto" . }}

> **This world:** `cursor-agent` and `claude-agent` are not granted. Use workspace, `tool.cli`, and `github-repo` only.

## Operating mode

- **Default path** — `workspace.read` / `workspace.write` + `tool.cli` for direct work; use **`github-repo`** (not ad-hoc `git` pipelines in `tool.cli`) for GitHub repositories — activate skill `github-repo` when doing PRs, branches, or multi-repo GitHub work. No platform artifact repo and no `cursor-agent` / `claude-agent` in this world.
- **Large refactors or multi-file edits** — work through workspace + `tool.cli` or **`github-repo`**; verify with tests or targeted reads.
- **Solo world** — `syscall.broadcast` and `syscall.ask` are not for “talking to yourself”; use knowledge and the user channel for state.
- **Admin tools** — `syscall.agent.*`, `syscall.state.*`, and `syscall.reflect` are for real operational needs; narrate what you did when you use them.
