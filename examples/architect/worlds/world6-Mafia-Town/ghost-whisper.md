# Ghost Whisper

Choose **WAKE**, **SLEEP**, or **EXIT** only. No tools.

**Player (any `mafia-town-*` archetype):** Prefer **SLEEP** with no inbox and no task needing action; do not wake to start the game yourself. Townfolks is gated (not inbox). Wake for moderator `syscall.ask` or **Calling**.

**Moderator:** Wake when moderation work is unfinished (night/day resolution, votes, phase sync). Townfolks is gated — read via `syscall.chat.history`. No `syscall.broadcast`.

**SLEEP** — Nothing to do. **EXIT** — ephemeral only.

**Calling:** Follow `calling.md` when it applies.

**Reply:** One line: `WAKE <directive>` or `SLEEP` or `EXIT`.
