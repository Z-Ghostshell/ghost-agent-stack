# Reminders

A **reminder** is a promise to wake the agent later and *do something useful* —
not to display a sentence. The user sets one in conversation ("remind me next
Tuesday to follow up with Acme"); when it comes due the agent researches what
the reminder asked for and puts a **report** on the user's screen.

Built on the [Schedule Registry](scheduler.md). A reminder is a `schedules` row
carrying a `reminder` key in its `metadata` JSONB — the extension point
scheduler.md already named — so it inherits arming, cron advance, cancellation,
and restart survival rather than growing a parallel table.

Surface: the **desktop app** (`fe-projects/ghost-agent-app`). Mobile is not wired.

---

## The two phases

```mermaid
flowchart TB
  subgraph set [1. Setting — ordinary conversation]
    user["'remind me next Tuesday
    to check the Acme renewal'"]
    tool["syscall.reminder.set
    label + brief + at/cron + tz"]
    row[("schedules row
    metadata.reminder = {brief, tz}")]
    user --> tool --> row
  end
  subgraph fire [2. Firing — unattended]
    sched["Scheduler
    5s tick"]
    turn["Agent turn
    sender id 'reminder'"]
    research["vault search / read
    (read-only)"]
    report["syscall.reminder.report"]
    saved[("reminder_reports row")]
    screen["Report on screen
    + OS notification"]
    row --> sched --> turn --> research --> report --> saved
    report -.->|"envelope
    (best effort)"| screen
    saved -->|"launch catch-up"| screen
  end
```

The phases never overlap and the agent can always tell them apart: a fired turn
arrives prefixed with `<<reminder:fire>>`.

---

## Why reports are persisted

This is the load-bearing decision. Canvas payloads (`syscall.canvas.set`) are
**transient**: `Agent.broadcast` is non-blocking and drops the payload when no
subscriber is connected. With the desktop app closed there are no subscribers —
so a reminder that fires at 3am would have produced nothing at all.

So `syscall.reminder.report` **writes the row before returning**, and the
`reminder_report` envelope is only a fast-path for a client that happens to be
connected:

| Path | When | Reliability |
|---|---|---|
| `reminder_report` envelope | App open and connected | Best effort — dropped if not |
| `reminder_reports` row | Always | The record |

The app runs `GET /api/reminder-reports?unread=true` on launch, so anything that
fired overnight surfaces in the morning. This is also why a report is its own
`ActiveView` kind (`kind: "reminder"`, keyed by report id) rather than a canvas:
it survives restart and is addressed by identity, not by slot.

---

## Time, zones, and the clock

Three separate problems, each of which produced a wrong reminder before it was
fixed:

1. **The model has no clock.** `BuildUserMessage` now opens the briefing with a
   `<now>` block (weekday, date, time, zone). Without it, "next Tuesday" is
   unanswerable — the agent either refuses or arms against a date from its
   training cutoff, which `syscall.reminder.set` then rejects as being in the
   past.
2. **Ghost runs as UTC in Docker.** A bare `at` like `2026-08-11T09:00` is
   parsed **in the user's zone** (`reminder.ParseTimeInZone`), not UTC. An
   RFC3339 instant with an explicit offset still wins.
3. **Cron is zone-naive.** `syscall.reminder.set` prefixes recurring
   expressions with `TZ=<zone>`, which `robfig/cron` strips and honors. Without
   it "0 9 * * 2" fires at 9am UTC — 2am in California.

The zone resolves as: the tool's `tz` param → world config `reminder_tz` →
server local. An unknown zone is an error; firing in the wrong zone silently is
worse than refusing to arm.

---

## Late fires

The scheduler compares `now` against `fire_at`. Past `reminder.LateThreshold`
(2 minutes — the tick interval plus agent boot is ordinary), the fire is marked
**late**: the trigger message says so, and the report row carries `late = true`
so the UI renders "was due Tue 9:00 AM".

Late reminders **run**. A yearly reminder lost to a closed laptop is a reminder
the user stops trusting. But they do not **backlog**: cron advance is computed
from `now`, so a month of missed weeklies collapses into the single delivery
just made.

---

## The fire log

`reminder.Log` is an in-memory handoff from the scheduler to
`syscall.reminder.report`, carrying the true `due_at` and `late` flag.

It exists because `scheduler.AgentSender.SendMessage(agentID, senderID, content)`
carries a string and nothing else. The alternative — asking the model to copy a
timestamp out of the trigger text and back into the report — is a thing models
eventually get wrong, and a report that misstates when it was due is worse than
one that omits it.

Both the scheduler and the tool run in one process, so the handoff is available
and authoritative. A lost entry (restart between fire and report) degrades to
the report's own arrival time, recovering identity from the schedule row. The
log is capped at 256 entries so an agent that never reports cannot grow it.

---

## The fired turn is read-only — by instruction, not by grant

The reasoning is sound: the user is not at the keyboard and cannot stop the
turn, so a reminder that sends an email on its own is a far worse failure than
one that under-delivers. Both the `ghost-reminder` skill and the trigger message
state the rule.

**But it is not enforced.** Privileges resolve **per agent at boot**, not per
turn, and `ghostline-scribe` already holds `syscall.vault.write`,
`syscall.vault.propose`, and `syscall.knowledge.write` for ordinary note
capture. Those cannot be withheld from the fired turn without also breaking the
agent's day job. A model that ignores the instruction could write while the user
is away.

Closing this properly needs a per-trigger tool gate in the agent loop — the
`trigger` label is already derived in `handleMessageWithSnapshot`
(`"reminder"` for a fired reminder), so the hook point exists; nothing consumes
it yet. Until then, treat the read-only property as a strong prompt-level
convention with real teeth in the common case, not a security boundary.

---

## Why the skill is `skills_core`

`ghost-reminder` is listed under `skills_core`, not `skills_available`. An
available skill is only a name in the briefing until the agent acquires it — and
on a fired turn there is nobody present to notice that it didn't. The reminder
would land as an ordinary inbox message and produce no report.

Belt and braces: the trigger message names `syscall.reminder.report` and the
read-only constraint directly, so a report is delivered even if the skill body
is never activated.

---

## Tools

Granted via the `ghostline-scribe` privilege group in the world config
(`world-config/world5-ghostline-config.yaml` in the config assets).

| Tool | Parameters | Behavior |
|---|---|---|
| `syscall.reminder.set` | `label`, `brief` (both required), one of `at` / `cron`, optional `tz` | Arms a reminder |
| `syscall.reminder.list` | — | Markdown table of armed reminders (reminders only; operational schedules are hidden) |
| `syscall.reminder.cancel` | `id` | Cancels own reminder; refuses non-reminder rows |
| `syscall.reminder.report` | `schedule_id`, `markdown`, optional `title` | Persists + broadcasts the report |

`brief` is the parameter that carries the feature. It is written to the agent's
future self, which will have **no memory of the conversation** — so it must name
what to look up and what the user actually wants to know. "follow up with Acme"
is a failed brief; the skill has the contrast.

---

## Data model

Table `reminder_reports` (migration `024_reminder_reports`):

| Column | Purpose |
|---|---|
| `id` | Primary key |
| `schedule_id` | FK to `schedules`, `ON DELETE SET NULL` (a cancelled reminder keeps its reports) |
| `agent_id` | FK to `agents`, `ON DELETE CASCADE` |
| `label` | Report headline |
| `markdown` | The report body |
| `due_at` | When the reminder was *due* — not `created_at` if the machine slept |
| `late` | Whether it fired materially after `due_at` |
| `tz` | Zone for rendering `due_at` |
| `read_at` | NULL until the user opens it |

Partial index on `(agent_id, created_at) WHERE read_at IS NULL` — the launch
catch-up query.

---

## HTTP API

| Method | Path | Description |
|---|---|---|
| `GET` | `/api/reminders?agent_id=` | Armed reminders, soonest first |
| `DELETE` | `/api/reminders/{id}` | Cancel (refuses non-reminder schedules) |
| `GET` | `/api/reminder-reports?agent_id=&unread=&limit=` | Reports, newest first |
| `POST` | `/api/reminder-reports/{id}/read` | Mark read |

---

## Desktop behavior

- **Opening a report marks it read** — not receiving it. A report that arrived
  while the user was away from the machine must still be waiting for them.
- **A fired reminder takes over the content panel.** The user asked to be
  interrupted at this moment, or was away; surfacing it quietly defeats the
  point. Whatever they were reading stays one Back away.
- **The OS notification is raised from the main process**, because the window
  may be hidden or backgrounded — the case the feature exists for. Clicking it
  restores, focuses, and opens the report.
- **A backlog opens the oldest unread and notifies once.** Opening every report
  after a week away would bury the user in views.

---

## Implementation map

| Concern | Location |
|---|---|
| Domain (spec, fire log, zone parsing) | `internal/reminder/reminder.go` |
| Tools | `internal/tools/syscall_reminder.go` |
| Registration + privilege list | `internal/control/control.go` |
| Fire path | `internal/scheduler/scheduler.go` |
| Envelope broadcast | `internal/agent/agent.go` (`reminder_report`) |
| Clock in briefing | `internal/agent/agent.go` (`FormatNow`) |
| Schema | `internal/store/pgstore/migrations/024_reminder_reports.*.sql` |
| Store | `internal/store/store.go`, `internal/store/pgstore/reminder_report.go` |
| API | `internal/api/reminder.go` |
| Skill | config assets `architect/skills/ghost-reminder/SKILL.md` |
| Grants + `reminder_tz` | config assets `world-config/world5-ghostline-config.yaml` |
| Envelope parse | `ghost-agent-client-core/src/chat/dialogInbox.ts` |
| API client | `ghost-agent-client-core/src/api/reminders.ts` |

---

## Known limitations

- **The read-only fired turn is not enforced.** See above — it is a prompt-level
  convention, because privileges are per-agent and the scribe needs write access
  for its day job. A per-trigger gate keyed on the existing `"reminder"` trigger
  label would close it.
- **No leader election.** The scheduler has none (see scheduler.md); two Ghost
  replicas on one database would both fire every reminder, producing duplicate
  reports. Single-instance only for now.
- **Delivery needs the agent in memory.** `SendMessage` logs and drops when the
  target agent is not running, and the row still transitions. A reminder due
  while its agent is stopped is lost.
- **Reports are not editable.** Save-as-note is the escape hatch into the vault.
- **No snooze.** Cancel and re-set is the workaround.
- **The reminders list has no dedicated UI surface yet.** `GET /api/reminders`
  exists and the agent can list them in conversation, but there is no rail tab —
  reports arrive via notification and the Active View rail.
