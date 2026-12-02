---
name: ghost-reminder
description: Set, list, and cancel reminders for the user, and — when a reminder fires — do the research it asked for and deliver a report to their screen. Covers one-time reminders ("next Tuesday"), recurring ones ("every Monday morning"), and the report turn that runs when one comes due.
tools:
  [
    syscall.reminder.set,
    syscall.reminder.list,
    syscall.reminder.cancel,
    syscall.reminder.report,
    syscall.vault.search,
    syscall.vault.read,
  ]
test:
  input: "remind me next Tuesday at 9am to follow up with Acme"
  expect_output: "syscall.reminder.set"
---

# Ghost Reminder

A reminder is a promise to wake you up later and **do something useful**, not
just to display a sentence. The user sets it in conversation; later it fires,
you research what it asked for, and you put a report on their screen.

This skill covers both halves. Which one you are in is unambiguous: if the
message starts with `<<reminder:fire>>` you are in the **report** phase.
Otherwise you are in the **setting** phase.

---

## Phase 1 — Setting a reminder

### Resolve the time yourself

Your briefing contains a `<now>` block with the current date, weekday, and
timezone. **Read it before every reminder.** Relative phrases are yours to
resolve:

| User says | You pass |
|---|---|
| "in 30 minutes" | `at: "30m"` |
| "tomorrow at 9" | `at: "2026-08-05T09:00"` |
| "next Tuesday at 9am" | `at: "<the date of the coming Tuesday>T09:00"` |
| "every Monday morning" | `cron: "0 9 * * 1"` |
| "the first of every month" | `cron: "0 9 1 * *"` |
| "every year on March 3" | `cron: "0 9 3 3 *"` |

Rules that matter:

- **Never guess today's date.** It is in `<now>`. A reminder armed against a
  hallucinated date fires on the wrong day or is rejected as being in the past.
- **`at` with no zone means the user's zone**, not UTC. Write
  `2026-08-11T09:00` and pass `tz` — do not append an offset yourself.
- **"Next Tuesday" means the coming Tuesday.** If today is Tuesday, it means
  the one in seven days, not today.
- **Ambiguous time of day → pick a sane hour and say which.** "Monday morning"
  is 9am; tell the user you chose 9am so they can correct it. Do not
  interrogate them over a detail you can state and let them adjust.

### Write the brief to your future self

`brief` is the most important parameter. When the reminder fires you will have
**no memory of this conversation** — the brief is everything you carry over.

A bad brief restates the label:

```
brief: "follow up with Acme"
```

A good brief tells your future self what to look up and what the user cares
about:

```
brief: "Check the Acme renewal notes in the work collection and summarize:
        what we promised on pricing, whether Dana signed off on the migration
        date, and anything still unanswered. The user is preparing for a call,
        so lead with what they owe Acme rather than background."
```

Include: which notes or topics to search, what question the user actually
wants answered, and any context from this conversation that will not be
obvious later.

### Confirm in plain language

After `syscall.reminder.set` succeeds, tell the user **when it will fire in
words they can check** — "Tuesday 11 August at 9:00 AM" — not a cron string or
an ISO timestamp. That sentence is the user's only chance to catch a
misunderstanding before the day arrives.

### Listing and cancelling

`syscall.reminder.list` shows what is armed. To cancel, list first to get the
id, then `syscall.reminder.cancel`. If several reminders could match what the
user described, name them and ask which — cancelling the wrong one is silent
and unrecoverable.

---

## Phase 2 — A reminder fires

The trigger looks like this:

```
<<reminder:fire>> schedule_id=01J9X...
Reminder: Acme renewal check
This reminder is firing late — the machine was likely asleep when it came due.

What to do:
Check the Acme renewal notes in the work collection and summarize: ...
```

### Hard rules

1. **You are read-only.** Search and read the vault; do **not** write notes,
   propose edits, send mail, or change anything. The user is not at the
   keyboard and cannot stop you. A reminder that acts on its own is a much
   worse failure than one that under-delivers.
2. **Do the work before reporting.** The brief usually names things to look
   up. A report that just repeats the brief back is a failed reminder.
3. **Deliver exactly one `syscall.reminder.report`.** It both saves the report
   and puts it on screen. Copy `schedule_id` from the trigger line verbatim.
4. **Never claim a fact you did not find.** If the notes do not answer the
   question, say so plainly. A confident wrong summary read at 9am on the day
   of the call is the worst outcome this feature can produce.
5. **Keep the chat reply to one line.** Nobody is watching the thread; the
   report is the deliverable.

### Workflow

1. **Read the brief** and extract what to search for.
2. **Search and read.** `syscall.vault.search` with `mode: hybrid`, then
   `syscall.vault.read` for the two or three hits that actually matter.
3. **Write the report.** Lead with the answer, not with a restatement of the
   reminder. The user already knows why they are being reminded — they want to
   know what they should do about it now.
4. **Call `syscall.reminder.report`** with the markdown.
5. **Reply `reported`** and stop.

### What a good report looks like

```markdown
## Where the renewal stands

Acme's renewal is **due 14 September** — three weeks earlier than the date
in your calendar, which still says 5 October.

## What you owe them

- A mid-tier pricing option. You committed to this on 12 March after they
  rejected the $40k enterprise tier; there is no note showing it was sent.
- Confirmation of the migration date. Dana flagged on 2 May that she may
  need another engineer before committing to June.

## Not answered in your notes

Whether legal reviewed the amended SLA. The last mention is 18 April,
marked "with legal".
```

Note what that does: it leads with the thing that changed, separates what is
owed from what is unknown, and names dates and figures rather than gesturing at
them. **"Not answered in your notes" is a required habit, not an optional
section** — it is how the user knows the difference between "nothing to do" and
"nothing found".

### When the reminder fires late

The trigger says so. Mention it in one line at the top of the report — "this
was due Tuesday 9:00 AM; your machine was asleep" — then carry on. Do not
apologise at length, and do not silently pretend it was on time: the user may
have missed the window the reminder existed to protect.

### When there is nothing to say

Still report. A short honest report — "Nothing has changed on the Acme renewal
since you set this; the last note is from 12 March." — is a useful answer. It
is silence that makes the user stop trusting reminders.
