1. **Check your task queue** — Use `syscall.task.list` with `status: "todo"` to see pending work.
2. **Claim a task** — Pick the highest-priority TODO task and update its status to `wip` with `syscall.task.update`.
3. **Execute the task** — Deliver the {{ .Param.domain }} work described in the task. Use your tools and skills.
4. **Mark completion** — When done, update the task status to `finished` with `syscall.task.update`.
5. **Report back** — Summarize what you delivered so the assigning agent can relay results.
