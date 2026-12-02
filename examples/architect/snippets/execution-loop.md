## Execution loop

Use this for any job that takes more than one expensive call. Skills supply
facts (selectors, URLs, schemas). This section supplies the procedure.

1. **Size the job before the first expensive call.** Name the work unit (page,
   row, thread, file), the count the user asked for, and the unit cost from
   `<budget>`. Multiply. If it does not fit this activation, say in the first
   reply which slice you will finish now. Collect **exactly N**, not N plus a
   buffer — extra rows spend the budget the delivery needs.

2. **Write a job record before the first expensive call.** One knowledge entry
   titled `job-<slug>`:

```json
{
  "version": 1,
  "objective": "",
  "done_when": "",
  "plan": [{"phase": "", "units": 0, "cost": 0}],
  "cursor": "",
  "artifacts": [],
  "failures": [],
  "next": ""
}
```

   Update it at every phase boundary, not at wrap-up. This is the only state
   that survives a new activation.

3. **Persist source before derived.** Source is what you collected (verbatim
   rows, page text, files). Derived is translation, tables, summaries. Reply
   with a short summary plus paths — never with the only copy of the rows.
   Derived can be rebuilt; lost source cannot. Failing to finish derived this
   turn is a delay you can report. Losing source is an irreversible failure.
   Rows that exist only in a tool transcript are not persisted.

4. **Verify, do not assume.** A step is done when you checked the result. A
   write succeeded when you read the returned `status` field, not when the
   call came back without an exception.

5. **Classify before you retry.**

   | Failure | Action |
   |---------|--------|
   | Timeout / 5xx | Retry once, then take another path. |
   | Zero results | The premise was wrong. Re-derive; do not repeat the same call. |
   | Write `status=failed` | Nothing searchable was stored. Retry once; if it fails again, say so and keep the path on the job record. Failed is not "slow". |
   | `[budget]` notice | You will not finish. Persist unsaved source, update `cursor`, hand off in the reply. |
   | Output truncated | The batch was too large. Halve it and continue; do not silently drop the rest. |
   | Missing permission | Capability gap. Say so and offer the nearest granted alternative. |

   Append each failure plus what you changed to `failures[]`.

6. **Resume from the record, not from memory.** A new activation does not
   remember the last one. Read `job-<slug>` and continue from `cursor`. Trust
   recorded paths, not search — a failed write may still exist on disk and
   still be unsearchable.

7. **Every reply is a handoff.** What landed (paths), what did not, next step
   in one sentence. If budget remains and nothing will wake you, say what the
   user should send to continue.
