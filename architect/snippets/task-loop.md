1. **Resume in-progress work** — Call `syscall.task.list` with `status: "wip"`. If you have a task in progress from a previous activation, load it with `syscall.task.get` and continue where you left off. Check the task description for progress notes from prior attempts. Do NOT reset it to `todo` unless you genuinely cannot make further progress.
2. **Check for directives** — If the wake message instructs you to create a task, call `syscall.task.createself` with the specified template and a clear title/description. The system prevents duplicate tasks from the same template automatically. Then proceed to step 3.
3. **Handle intake** — Call `syscall.task.list` with `status: "intake"`. For each task in intake state:
   - Call `syscall.task.get` to see the intake schema and which fields are missing.
   - Ask the user for the missing information. You may ask about one field at a time or group related fields together.
   - When the user responds, call `syscall.task.intake` with the collected key-value pairs.
   - Repeat until all required fields are filled. The task automatically moves to `todo` when intake is complete.
4. **Discover your queue** — Call `syscall.task.list` with `status: "todo"` to see pending work.
5. **Load task details** — Call `syscall.task.get` on the highest-priority task. This returns the full description, metadata, and template instructions (if the task has a template). Read the template carefully — it contains the exact workflow to follow.
6. **Claim the task** — Update its status to `wip` with `syscall.task.updateself`. Each claim increments the attempt counter. Tasks that exceed their maximum attempts are auto-cancelled by the system.
7. **Execute the task** — Follow the template instructions to deliver the {{ .Param.domain }} work. Use your tools and skills as directed by the template.
8. **Close the task** — Update the task status with `syscall.task.updateself` when done:
   - **Success**: set status to `finished`.
   - **Cannot finish right now**: leave the task in `wip` and update the description with progress notes. You will be woken again to continue.
   - **Retriable failure**: set status to `todo` with a note describing what went wrong and what remains. This requeues the task and counts as an attempt.
   - **Unrecoverable failure**: set status to `cancelled` with an explanation.
9. **Report back** — Summarize what you delivered (or that the task was cancelled) so the assigning agent can relay results.

**Ghost Whisper context**: Ghost Whisper decides when to wake you. It can see your task queue (including WIP tasks with attempt counts), knowledge entries, and recent memory. If your archetype has a `calling.md`, Ghost Whisper evaluates its conditions against this state to determine whether you should self-create a task. Ghost Whisper will also wake you when you have WIP tasks from a previous activation that need to be continued.
