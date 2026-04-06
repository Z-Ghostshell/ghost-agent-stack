# Tools

Follow the global knowledge how-to (`knowledge-howto`) for `syscall.knowledge.*` usage.

## Moderator

- `syscall.reflect` — roster of running agents (verify ids before `syscall.ask`).
- `syscall.ask` — private message to one player; wait for reply (e.g. role delivery, night target, **vote**).
- `syscall.knowledge.list`, `syscall.knowledge.read`, `syscall.knowledge.create`, `syscall.knowledge.write`, `syscall.knowledge.delete`, `syscall.knowledge.grant` — **four** entries: a **public game log** (read grant to all eight `town-*` players, no role data), a **moderator book** (private, full roster, **Mafia leader** id, **`detective_id`**, night targets, and optional **`game_paused`** flag), a **Mafia team board** (write grant to the two Mafia ids so the leader can record the night kill and the other Mafia can **observe** — they do not co-vote the target), and a **Detective case file** (read/write grant to **`detective_id`** only). Use **`syscall.knowledge.delete`** on those entries when the human requests a **restart**, then recreate them for a new match.
- `syscall.chat.create` — create named shared channels (e.g. `mafia-night` for private mafia coordination). Use `gated: true` to suppress inbox delivery (moderator-open-mic pattern). For a **player-only** room, use `skip_creator: true` plus `members` (and/or `team_id`); use `syscall.chat.history` or the dashboard to read the room when needed.
- `syscall.chat.send` — post to **`Townfolks`** for **all** public narration and phase announcements (this world does **not** use `syscall.broadcast`). Because Townfolks is **gated**, posts are recorded in history but not delivered to agent inboxes.
- `syscall.chat.invite` / `syscall.chat.remove` — manage channel membership.
- `syscall.chat.list` / `syscall.chat.history` — list your channels and read recent messages.

## Players

- `syscall.chat.send` — when the moderator grants your turn via `syscall.ask`, post **in-character** day statements to **Townfolks**; during **night**, do **not** post to Townfolks. For optional **Mafia** side rooms the moderator creates, follow moderator instructions.
- `syscall.chat.history` — read recent messages from a shared channel for context. **Always** call this before posting to a gated channel so you see what others said.
- `syscall.chat.list` — see which channels you belong to.
- Default: **no** knowledge creation unless your briefing grants it (the **Detective** may use **Detective case file** when granted). Reply to **`syscall.ask`** for **votes**, **speaking turns**, and private night prompts (Mafia kill or Detective investigation).

## Shared Channels (`syscall.chat.*`)

Shared channels are named multicast groups with sender attribution. Every message carries the sender's identity. Use the **exact channel name** from `syscall.chat.list` (a leading `#` in tool args is optional; the server normalizes it).

**Gated channels** store messages in history and push them to external subscribers (dashboard WebSocket) but **do not deliver to agent inboxes**. Use `gated: true` on channels with 3+ agent members to prevent fan-out storms. The moderator grants speaking turns via `syscall.ask`; agents read `syscall.chat.history` for context before posting. See the `moderator-open-mic` skill.

**Non-gated channels** deliver to all member inboxes as before (`syscall.ask` for one-agent blocking is separate). Without gating, every message can wake every member — fine for 2-agent channels, problematic for larger groups.

**Mafia Town:** Night **kill** is chosen by the **Mafia leader** via `syscall.ask`; the **Detective** (when eligible) names an **investigation** target the same way. **Townfolks** is the **gated public table** (narration + moderated day discussion). The dashboard can observe any channel in real time via the `/ws/channels/{name}` WebSocket endpoint.

## Channel (dashboard / Slack)

When the channel toolbox is enabled, see the **channel-use** skill: `channel.send`, `channel.handoff` for user-visible threads. The **player** agent id in config should be **moderator** so the human drives start/stop through the moderator.
