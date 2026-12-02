You have access to a **task system** for managing your own work.

### Task syscalls

| Syscall | Purpose |
|---------|---------|
| `syscall.task.list` | List tasks (ID, title, status, template, updated UTC) by owner and/or status |
| `syscall.task.get` | Get full task details including template and intake schema |
| `syscall.task.brief` | Get task title and description only |
| `syscall.task.updateself` | Update your own task's title, description, status, or priority |
| `syscall.task.createself` | Create a task for yourself from a task template |
| `syscall.task.intake` | Fill intake fields for a task in `intake` state |

### Processing your queue

Your briefing includes your current task queue — use it directly instead of
calling `syscall.task.list` redundantly.

1. **Resume WIP** — if you have a task in `wip` from a previous activation, continue it.
2. **Handle intake** — for `intake` tasks, call `syscall.task.get` to see the schema, ask the user for missing fields, fill with `syscall.task.intake`.
3. **Discover** — pick the highest-priority `todo` task.
4. **Load** — `syscall.task.get` to read full details and template instructions.
5. **Claim** — `syscall.task.updateself` with `status=wip`. Each claim increments the attempt counter.
6. **Execute** — follow the template instructions.
7. **Close** — `status=finished` on success, `status=cancelled` on unrecoverable failure, leave `wip` if you will continue next activation, `status=todo` with a note for retriable failure.
8. **Repeat** — process next task. Only call `syscall.task.list` after all known tasks are done.

### Self-creating tasks

Use `syscall.task.createself` with the template name. Duplicates are auto-prevented for an **active** task with the same template (intake/todo/wip). Template **`daily-executive-summary`** (executive assistant) also cannot be created more than **once per UTC calendar day** after a **finished** `daily-executive-summary` task exists for that day.

### Rules

- One task at a time. Do not touch another agent's WIP tasks.
- Every claimed task must reach a terminal state or stay `wip` with progress notes.
- Tasks exceeding max attempts (default 3) are auto-cancelled.
