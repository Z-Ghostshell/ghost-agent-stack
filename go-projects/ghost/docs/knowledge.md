# Knowledge

World-level shared knowledge with per-agent access control.

---

## What It Is

Knowledge entries are structured information that belongs to the world, not to any individual agent. Unlike agent memory (conversation summaries that get pruned), knowledge is dynamic shared state that operators create and agents consume — with explicit permissions.

Examples: a company handbook, a project specification, compliance rules, an org chart, a product catalog.

### Comparison with Other Context Mechanisms

| Mechanism | Scope | Volatility | Who writes | Who reads | Use for |
|-----------|-------|-----------|------------|-----------|---------|
| **Knowledge** | World | Updated by operators or agents with write access | Operators, agents (write perm) | Agents (any perm) | Shared facts, specs, policies |
| Memory | Agent | Pruned when full | Agent (automatic) | Same agent | Recent conversation summaries |
| Skills | Agent | Acquired/dropped at runtime | Agent (via syscall) | Same agent | Tool patterns, procedures |
| Goal | Archetype | Permanent, static | Architect (human) | Agents of that archetype | Objectives, purpose |

---

## Data Model

Two PostgreSQL tables, created by migration `004_create_knowledge`.

### `knowledge`

| Column | Type | Description |
|--------|------|-------------|
| `id` | TEXT PK | Human-readable slug (e.g. `company-handbook`) |
| `world_id` | TEXT NOT NULL | Associates the entry with a world |
| `title` | TEXT NOT NULL | Display name |
| `content` | TEXT NOT NULL | The knowledge body (markdown) |
| `created_at` | TIMESTAMPTZ | Auto-set on creation |
| `updated_at` | TIMESTAMPTZ | Auto-updated on modification |

### `knowledge_access`

| Column | Type | Description |
|--------|------|-------------|
| `knowledge_id` | TEXT FK | References `knowledge(id)` CASCADE |
| `agent_id` | TEXT | The agent granted access |
| `permission` | TEXT | `read` or `write` |
| `granted_at` | TIMESTAMPTZ | Auto-set on grant |

Primary key: `(knowledge_id, agent_id, permission)`.

### Permissions

- **read** — agent can view the knowledge content. It appears in the agent's system prompt and can be read via `syscall.knowledge.read`.
- **write** — agent can update or delete the knowledge entry. Write implies read — an agent with write access automatically has read access.

The `agent_id` column does not have a foreign key to the `agents` table because access can be configured before an agent exists (e.g. pre-provisioning access for agents that will be created later).

---

## Operator Workflow (ghostctl)

### Create knowledge

```bash
ghostctl knowledge create '{"id":"company-handbook","world_id":"world0-Standalone-Complex","title":"Company Handbook","content":"# Handbook\n\nWelcome to Acme..."}'
```

### List all knowledge

```bash
ghostctl knowledge list
```

### Get knowledge with access list

```bash
ghostctl knowledge get company-handbook
```

### Update knowledge

```bash
ghostctl knowledge update company-handbook '{"content":"# Updated Handbook\n\n..."}'
```

### Grant access

```bash
ghostctl knowledge grant company-handbook assistant-acme read
ghostctl knowledge grant company-handbook ops-admin write
```

### Revoke access

```bash
ghostctl knowledge revoke company-handbook assistant-acme
```

### Replace full access list

```bash
ghostctl knowledge access company-handbook '[{"agent_id":"assistant-acme","permission":"read"},{"agent_id":"ops-admin","permission":"write"}]'
```

### Delete knowledge

```bash
ghostctl knowledge delete company-handbook
```

---

## REST API

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/api/knowledge` | Create a knowledge entry |
| `GET` | `/api/knowledge` | List all (optional `?world_id=` filter) |
| `GET` | `/api/knowledge/{id}` | Get entry + access list |
| `PUT` | `/api/knowledge/{id}` | Update title/content |
| `DELETE` | `/api/knowledge/{id}` | Delete entry (cascades access) |
| `PUT` | `/api/knowledge/{id}/access` | Replace full access list |
| `POST` | `/api/knowledge/{id}/access` | Grant one agent access |
| `DELETE` | `/api/knowledge/{id}/access/{agent_id}` | Revoke all access for agent |

---

## Agent Integration

### Prompt Injection

Every time an agent handles a message, the system fetches all knowledge entries the agent has any permission on and injects them into the system prompt:

```
world.md → laws.md → identity → soul → goal → knowledge → static skills → acquired skills → agent → user → memory
```

Knowledge appears as:

```markdown
# Knowledge

## Company Handbook
(content here)

## Project Alpha Spec
(content here)
```

Knowledge is re-fetched on every message, so updates take effect on the next agent activation.

### Syscall Tools

Every agent has four knowledge syscall tools registered unconditionally (like skill syscalls). Permission is enforced at query time.

| Tool | Description | Permission |
|------|-------------|-----------|
| `syscall.knowledge.list` | List accessible knowledge (titles + IDs) | any |
| `syscall.knowledge.read` | Read full content by ID | read or write |
| `syscall.knowledge.write` | Update content by ID | write |
| `syscall.knowledge.delete` | Delete entry by ID | write |

Some runtimes inject a compact `<knowledge>` block listing titles and IDs. Each line ends with an access tag: **`[own]`** if the agent is the entry’s `owner_id` (full control; read/write implied), **`[read]`** for read-only grants when not the owner, or **`[read/write]`** for write grants when not the owner.

An agent without any knowledge access will see an empty list and get "access denied" on read/write/delete attempts.

---

## Implementation

| File | Purpose |
|------|---------|
| `internal/store/pgstore/migrations/004_create_knowledge.up.sql` | Schema migration |
| `internal/store/store.go` | `Knowledge`, `KnowledgeAccess`, `KnowledgeStore` interface |
| `internal/store/pgstore/knowledge.go` | PostgreSQL implementation |
| `internal/tools/syscall_knowledge.go` | Agent syscall tools |
| `internal/agent/agent.go` | Knowledge injection in `buildSystemPrompt` |
| `internal/api/knowledge.go` | REST API handlers |
| `internal/control/control.go` | Wiring: store, tools, fetcher |
| `cmd/ghostctl/main.go` | CLI subcommands |
