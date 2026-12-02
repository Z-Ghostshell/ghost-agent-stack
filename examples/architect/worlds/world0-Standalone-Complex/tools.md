# Tools

This world grants **one privilege group** (`standalone-root`) covering **all built-in GitS tools** registered for this binary (see `world-config.yaml`). Task, knowledge, and skill syscalls follow the global how-to guides (`task-howto`, `knowledge-howto`, `skills-howto`) included from the archetype’s `agent.md`.

## Surface (summary)

- **User channel** — `channel.send`, `channel.file_attach`, `channel.handoff` (handoff is rarely useful with no peers).
- **Peers** — `syscall.ask`, `syscall.broadcast` (broadcast is a no-op with one agent but remains available).
- **Workspace** — `workspace.read`, `workspace.write`.
- **Shell** — `tool.cli` (tiered by `cli_policy` in world config).
- **Network / research** — `tool.fetch`, `tool.google_search`, `tool.browser` when privileged.
- **Live browser** — `tool.browser_live` when privileged; requires Ghost Browser extension with an armed tab (paired with ghost-agent-app). `state` is click indexes; `extract` is visible text. `outline` / `autoscroll` / `expand` / `collect` harvest structured items (site selectors live in `browser-live-*` skills). `tabs` lists captured tabs under auto-capture; `open` creates a tab; `close` with required `tab_id` closes a captured or attached tab. If a catalog skill lists the current host (`browser-live-*`), acquire+activate it and follow that playbook. User constraints this turn win. Generic loop: skill `browser-live-scrape`. Multi-page crawls use that skill's **exploration ledger** (knowledge index + vault bodies) so later turns skip fresh, deep-enough URLs.
- **Python snippets** — `tool.python` for multi-line or quoted code; prefer over `python3 -c` in `tool.cli`.
- **GitHub** — **`github-repo`** for remotes (clone / branch / commit / push — prefer over raw `git` in `tool.cli`; see `github-repo-howto` and skill `github-repo`). No platform artifact repo (`repo-git`, `business-profile`, or `$AGENT_WORKSPACE/artifact-repo`) and no devtools coding agents (`cursor-agent`, `claude-agent`) in this world.
- **Knowledge** — `syscall.knowledge.*` (create, read, write, delete, list, grant) for small facts and pointers.
- **Vault** — `syscall.vault.discover`, `syscall.vault.write`, `syscall.vault.propose`, `syscall.vault.read_draft`, `syscall.vault.search`, `syscall.vault.read`, `syscall.vault.list` for durable documents and semantic retrieval. Use **`ghostvault`** for autonomous note capture (`write` commits immediately). Use **`ghostvault-edit`** when the user asks to change vault files and should review diffs first (`propose` stages; user commits in Ghost Agent App). `syscall.vault.delete` is intentionally not granted to agents.
- **Tasks** — `syscall.task.*` (create, list, get, brief, update, createself, updateself, …) when the task store is enabled.
- **Chat** — `syscall.chat.*` for in-world channels if you create them.
- **Admin / introspection** — `syscall.agent.*`, `syscall.resource.usage`, `syscall.reflect`, `syscall.state.*`.
- **Skills** — `syscall.skill.*` (always on per global rules).

Prefer **CLI + workspace** for edits; use **`github-repo`** when the work targets a GitHub remote.
