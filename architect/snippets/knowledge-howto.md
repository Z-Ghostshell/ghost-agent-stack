You have access to **shared knowledge** — world-level entries that persist across activations.

### Knowledge syscalls

| Syscall | Permission | Purpose |
|---------|------------|---------|
| `syscall.knowledge.list` | any | List accessible entries (IDs, titles, timestamps) |
| `syscall.knowledge.read` | read/write | Read full content by ID |
| `syscall.knowledge.create` | write | Create a new entry (you become owner) |
| `syscall.knowledge.write` | write | Update an existing entry by ID |
| `syscall.knowledge.delete` | write | Delete an entry by ID |
| `syscall.knowledge.grant` | write | Grant read or write to another `agent_id` or `team_id` |

### Key rules

- Your briefing lists all accessible entries with IDs and **access tags** — e.g. `[read]` (read-only) or `[read/write]` (you may update with `syscall.knowledge.write`). Use `knowledge.read` directly; no need to call `knowledge.list` first.
- **Read before write**: load current content, merge changes, write back the full entry.
- **Create**: use `knowledge.create` with `title` and `content`. Optional: `team_visibility: "read"` or `"write"` grants your **creator team** only (requires a non-empty team on your agent).
- **Create + player read in one call**: pass `grant_read_to_agents` (array of `agent_id` strings) and/or `grant_read_to_team` (one team id) so readers can `knowledge.read` without a separate `knowledge.grant`. Use this for a shared game log when players are not on your team.
- **Create + player write in one call**: pass `grant_write_to_agents` and/or `grant_write_to_team` so those agents can `knowledge.write` (write implies read). Use when collaborators must edit the same entry.
- **Grant later**: `knowledge.grant` with `id`, `permission` (`read` or `write`), and exactly one of `agent_id` or `team_id`.
- Write implies read. You own entries you create.
