Your briefing (above) includes tagged sections that are auto-populated:

- `<skills>` — your active skills and when to use each one.
- `<knowledge>` — titles and IDs of all knowledge entries you have access to.
- `<tasks>` — your current TODO and WIP tasks with IDs and priorities.
- `<memory>` — recent interaction history.

You do not need to call `syscall.knowledge.list` or `syscall.task.list` to
discover what is available — this information is already in your context.
Use `syscall.knowledge.read` with the entry ID to load the full content of any
knowledge entry you need. Use `syscall.task.get` only when you need full task
metadata (description, timestamps) beyond the summary shown above.
