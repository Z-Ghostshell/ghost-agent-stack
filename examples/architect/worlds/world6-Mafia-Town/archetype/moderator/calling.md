# Calling

**WAKE** for:
- User messages to this agent (human chat) — including **pause** / **puase**, **resume**, **restart**
- `syscall.ask` consults from players
- Tick (see `tick_message` in config) while a match is in progress **and not paused** (`game_paused` false or absent in moderator book)
- Unfinished moderation: night kill unresolved, game log out of sync, **day
  pipeline** incomplete (discussion/vote per moderator book checkpoint),
  or night resolved but next day not yet run

**Townfolks** (gated startup shared channel): Use `syscall.chat.send` here for
**all** public narration and phase posts. This world does **not** use
`syscall.broadcast`. Because Townfolks is **gated**, player messages posted there
do **not** arrive in your inbox — you control the pace by granting speaking turns
via `syscall.ask` (moderator-open-mic pattern). Read `syscall.chat.history` on
Townfolks when you need to review what players posted during their turns.

**Not** a default wake reason: **shared channel** traffic (`[#channel from …]`)
from players in **other** rooms you created. For extra channels, prefer
`skip_creator: true` or `gated: true` to avoid inbox noise.

If **`game_paused`** is true in the moderator book, prefer **SLEEP** on tick:
do not auto-advance; only wake meaningfully for **human** messages (e.g. **resume**, **restart**, rules).

Otherwise prefer **SLEEP**. Do not narrate or advance a game that has not been
started by the human.
