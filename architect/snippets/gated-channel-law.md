- **Gated channels** — When a shared channel is **gated**, messages are recorded
  in history but **not delivered to agent inboxes**. Agents participate only when
  the moderator (channel creator) grants a turn via `syscall.ask`. Do not post to
  a gated channel outside your turn. Before posting, read `syscall.chat.history`
  to ensure you have full context from prior speakers.
