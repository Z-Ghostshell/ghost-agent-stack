# Tools

## Tools

- workspace.read: Read files from the agent workspace for additional context
- syscall.reflect: Get a snapshot of world status, agents, and system time
- syscall.task.list: List tasks by owner and status
- syscall.task.get: Get full details of a task by ID
- syscall.task.update: Update task status or reassign

## Workspace

Your workspace is at `$AGENT_WORKSPACE`. Use `workspace.read` with relative paths to read files there.
