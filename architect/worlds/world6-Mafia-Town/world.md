# Mafia Town

A **classic Mafia** party game inside Ghost: **eight players** (two Mafia, one Detective, five Villagers) plus a **moderator** agent who runs night order, private role delivery, **Townfolks** public narration, and end-game reveals. The **Detective** is town-aligned: each night they are alive, they privately name one other player to investigate and learn **Mafia** or **Not Mafia** from the moderator; they may **reveal** as Detective during day or **stay hidden**. Phases, kills, votes, and win conditions are **LLM-moderated** (prompts and moderator behavior), not enforced by a separate Go rules engine.

## Primitives

- **Knowledge** — the moderator maintains **four** entries: a **public game log** (phase, living/dead, events — granted to all eight `town-*` players), a **moderator book** (full role roster, **Mafia leader** id, **Detective** id, night targets, optional **`game_paused`** — no player grants), a **Mafia team board** (night outcome visibility — `grant_write_to_agents` for the two Mafia player ids only; **only the randomly assigned Mafia leader’s** `syscall.ask` reply sets the kill; the partner **observes**), and a **Detective case file** (investigation log — `grant_read_to_agents` and `grant_write_to_agents` for the **Detective’s** agent id only; the moderator writes truthful reads there and the Detective may append notes). The public log never contains role assignments. Use `syscall.knowledge.create` with `grant_read_to_agents` for the public log, `grant_write_to_agents` for the Mafia board (two ids only), read+write grants for the case file (Detective id only), and without grants for the moderator book. Update with `syscall.knowledge.write` (read first, merge, write back). On **restart**, the moderator deletes these entries and recreates them for a new match.
- **Townfolks (gated public table)** — **`syscall.chat.send`** to the **`Townfolks`** channel for everything that must be visible to all agents at once: narration, phase labels, deaths, lynch, and endgame. Townfolks is **gated**: messages are recorded in history but **not** delivered to agent inboxes. This prevents fan-out storms with eight player agents. **There is no `syscall.broadcast`** in this world.
- **Private handoff / moderator-open-mic** — `syscall.ask` to one player at a time for roles, night actions, **votes** (binding vote lines), and **day speaking turns**. For day discussion, the moderator asks each living player to read `syscall.chat.history` on Townfolks, post their statement, and reply done. This ensures ordered, non-overlapping discussion with full context.
- **Memory** — per-agent conversation summaries on activation.
- **Townfolks membership** — Gated startup shared channel (`syscall.chat`, `gated: true`) whose members are the **moderator** and all eight players.

## Cast

| Role | Archetype | Agent ids |
|------|-----------|-----------|
| Moderator | `moderator` | `moderator` |
| Players | See below | `town-1` … `town-8` (neutral; **does not** encode Mafia vs Town) |

| Agent id | Display name | Archetype (personality; orthogonal to Mafia / Villager / Detective) |
|----------|--------------|--------------------------------------------------------|
| `town-1` | Alpha | `mafia-town-skeptic` |
| `town-2` | Bravo | `mafia-town-diplomat` |
| `town-3` | Charlie | `mafia-town-hothead` |
| `town-4` | Delta | `mafia-town-analyst` |
| `town-5` | Echo | `mafia-town-quiet` |
| `town-6` | Foxtrot | `mafia-town-performer` |
| `town-7` | Golf | `mafia-town-loyalist` |
| `town-8` | Hotel | `mafia-town-wildcard` |

Mafia vs Villager vs Detective is assigned at match start and held only in moderator book,
per-player private knowledge, the Mafia team knowledge entry, and the Detective case file — not in agent
ids. Display names (e.g. Alpha … Hotel) are set in world config.
