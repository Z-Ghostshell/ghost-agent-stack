# Tools

This world grants **one privilege group** (`standalone-root`) covering **all built-in GitS tools** registered for this binary (see `world-config.yaml`). Task, knowledge, and skill syscalls follow the global how-to guides (`task-howto`, `knowledge-howto`, `skills-howto`) included from the archetype’s `agent.md`.

## Surface (summary)

- **User channel** — `channel.send`, `channel.file_attach`, `channel.handoff` (handoff is rarely useful with no peers).
- **Peers** — `syscall.ask`, `syscall.broadcast` (broadcast is a no-op with one agent but remains available).
- **Workspace** — `workspace.read`, `workspace.write`.
- **Shell** — `tool.cli` (tiered by `cli_policy` in world config).
- **Network / research** — `tool.fetch`, `tool.google_search`, `tool.browser` when privileged.
- **Python snippets** — `tool.python` for multi-line or quoted code; prefer over `python3 -c` in `tool.cli`.
- **Coding agents** — `cursor-agent`, `claude-agent` via devtools toolbox; **`repo-git`** for platform artifact repos; **`github-repo`** for GitHub remotes (clone / branch / commit / push — prefer over raw `git` in `tool.cli`; see `github-repo-howto` and skill `github-repo`).
- **Knowledge** — `syscall.knowledge.*` (create, read, write, delete, list, grant).
- **Tasks** — `syscall.task.*` (create, list, get, brief, update, createself, updateself, …) when the task store is enabled.
- **Chat** — `syscall.chat.*` for in-world channels if you create them.
- **Admin / introspection** — `syscall.agent.*`, `syscall.resource.usage`, `syscall.reflect`, `syscall.state.*`.
- **Skills** — `syscall.skill.*` (always on per global rules).

Prefer **CLI + workspace** for quick edits; delegate **large multi-file refactors** to `cursor-agent` or `claude-agent` when that is faster than hand-editing.
