---
name: browser-live-scrape
description: >
  Read, quote, or scrape a page in the user's armed Chrome tab via
  tool.browser_live. Activate before a multi-step live-browser loop. After
  activate, look for a more specific browser-live-* site skill whose
  description lists the current host, and prefer that playbook over this
  generic loop. Multi-item harvest uses outline/autoscroll/expand/collect.
  Multi-page crawls keep exploration state on the job record (`browse`) plus
  a selector cache (knowledge index + vault bodies).
tools: [tool.browser_live, syscall.knowledge.read, syscall.knowledge.write, syscall.knowledge.create, syscall.vault.write]
---

# Browser live scrape

Generic playbook for Ghost Hand. **Site-specific packs override this skill.**
User constraints this turn override both. Planning, persistence order, retries,
and resume live in the execution loop (always in context) — this document is
tool facts and schemas.

## Dispatch

Before a long live-browser loop: if a skill **description lists the requested
or current host**, `syscall.skill.acquire` it if needed, then
`syscall.skill.activate` it **once this run**. You may acquire `browser-live-*`
site skills without the user naming them.

Search results are a **menu of sources, not the answer**. A search surface
matched tokens; it did not agree with you.

## Generic loop (no matching site skill)

Use `tool.browser_live`.

**One named URL, a quote or summary:**

1. `navigate` to the URL the user named (do not rewrite it to a "scraper-friendly" mirror or API dump unless they asked).
2. If extract looks empty or like a JS shell, `wait` once, then extract again.
3. `extract` with `scope: full` and optional `query` copied from the user's topic. Default engine `max_chars` is 16000; raise toward 60000 if the page is long.
4. `screenshot` only to verify a click when vision is on. It is not a substitute for extract.

**N items / comments / cards (user named a count, or "who said what"):** follow
**Structured harvest** below. Do not `scroll` + `click` + `extract` one control
at a time.

**Search, a list of posts, or any multi-page crawl:** harvest each page with
Structured harvest; treat listing rows as pointers until you have opened the
pages that hold the content the user asked for. Put crawl progress on the job
record's `browse` object (schema below).

## Structured harvest

Four batch actions run inside the extension (one tool call each, 20s internal budget). Site packs supply the selectors; this skill supplies the loop.

| Action | AP | Purpose |
|--------|----|---------|
| `outline` | 2 | Repeating structures + expand-control labels. Use when selectors are unknown or match 0. |
| `autoscroll` | 8 | Scroll until `count_selector` reaches `target_count`, the page stops growing, or the budget ends. |
| `expand` | 8 | Batch-click collapsed controls (`selector` and/or `text_contains`). |
| `collect` | 4 | Return structured items. **Whole document, not viewport.** Paginate with `offset` / `limit`. |

### Loop

1. If the site pack has a selector table, skip to step 2. Otherwise `outline` once and pick the repeating tag whose sample looks like the item you need. If the pack's selector later matches 0, follow **Selector cache** before spending another `outline`.
2. `autoscroll` with `count_selector` = item selector, `target_count` = the user's N (or 100).
3. `expand` if the site pack lists collapse controls. Then `autoscroll` again if count is still short.
4. `collect` with the pack's `fields` **array**. If `truncated=true`, `collect` again with the printed `offset=`. Repeat until you have **N items** or `truncated=false`.
5. Read the collect header: `matched_total` is how many nodes matched the selector in the DOM; `matched_returned` is how many unique rows this page of `collect` printed. A gap between those two is pagination (`offset` / `limit`) or `dedupe_by`, **not** virtual-list windowing.
6. If a harvest action errors with "does not support" / "unknown action", the extension is old — fall back to `scroll`/`click`/`extract` and say so. `navigate` / `open` / `tabs` print `ext=v<N>`; if that marker is missing entirely, the loaded extension predates structured harvest and the user needs to reload it.

**Same-page harvest: do not `navigate`.** Once `autoscroll` / `expand` /
`collect` have started on a URL, stay on that tab until the quota is met, the
page is exhausted, or `navigated_to` appears — navigating even to the *same*
URL reloads and wipes loaded items. Moving from a listing or search page
**into** an item page is descent and is required; the rule starts again on the
page you land on. Need indexes after a compact navigate confirm? Call `state`,
not another `navigate`.

If `expand` returns `navigated_to=`, the click left the page. Stop expanding.
`collect` whatever is still on the tab, persist it, then decide whether to
continue on the new URL.

### `collect` field syntax

`fields` is an **array of objects**. Every object needs `name`, `selector`, and `attr` (use `""` when unused):

| Example | Meaning |
|---------|---------|
| `{name: "author", selector: "", attr: "author"}` | Attribute `author` on the **item** element itself |
| `{name: "time", selector: "time", attr: "datetime"}` | Descendant `time`, attribute `datetime` |
| `{name: "permalink", selector: "a[href*=\"/comment/\"]", attr: "href"}` | First matching link's `href` |
| `{name: "content", selector: "[slot=\"comment\"]", attr: ""}` | Descendant visible text |

Do not pass a name→spec map. Empty `selector` means the item node; empty `attr` means visible text (scripts/styles stripped).

Default uniqueness: `permalink` if present, else a content prefix. Override with `dedupe_by`.

Relative times (`5h ago`) are valid. Convert to absolute only if you want, using briefing `<now>`. Do not invent authors, quotes, or links.

### Reading harvest output

Each harvest result tells you the next call:

| Output | Next call |
|--------|-----------|
| `(more: collect with offset=N)` | `collect` again with **exactly that** `offset`. Do not change `limit` and start over. |
| `Expand … remaining=true timed_out=true` | `expand` again (same args) before `collect` — collapsed items are still hidden. |
| `(initial count already at target …)` | Raise `target_count` and call `autoscroll` again, or move on if the thread really is that short. |
| `collect matched_total=0` or `autoscroll count=0` | Pack selector missed. Follow **Selector cache** (cache, then `outline`). |
| `Expand … navigated_to=<url>` | Stop expanding. `collect` what is on the tab, persist it, then decide about the new URL. |

## Extract budget

The think–act loop keeps every tool result in the message list with **no
mid-run compaction**. Engine default `max_chars` is 16000; the ceiling is
**60000**. Prefer `collect` for item lists so you do not dump a whole page
into context.

When you do use `extract`:

- Default `scope`: **full** for a quote/summary of the current page.
- Use `viewport` only to inspect what is on screen before a click.
- Raise `max_chars` toward 60000 when the page is long; do not default to 6000.
- Prefer a tight `query` header so you can ignore chrome in the returned text.

## Exploration (`browse` on the job record)

Open this for multi-page / multi-target traversal. Skip it for a single-page
quote. Site packs name `kind`, `depth`, and `ttl_hint_h`. Store it as `browse`
on `job-<slug>` (or a site knowledge title the pack names, e.g.
`browse-ledger-reddit`).

Long bodies go to `syscall.vault.write` (`research/<site>/…`); the index
stores only `vault_path`. Timestamps copy briefing `<now>`.

A URL is already explored only when `explored_at + ttl_hint_h` is still in
the future **and** recorded `depth` is ≥ what this task needs. Time alone is
not enough.

Keep the JSON around **8KB** or **40 entries**. `browse-selectors-<site>` is a
separate small doc. Worlds with only `syscall.state.read` (Ghostline) are
single-writer on both docs.

```json
{
  "version": 2,
  "updated_at": "",
  "topics": {
    "<slug>": {
      "question": "",
      "updated_at": "",
      "attempts": [
        { "surface": "", "url": "", "query": "", "at": "", "rows": 0, "relevant": 0, "verdict": "no_match" }
      ],
      "frontier": [{ "url": "", "why": "" }]
    }
  },
  "entries": {
    "<url>": {
      "kind": "",
      "explored_at": "",
      "depth": "",
      "ttl_hint_h": 0,
      "via": "browser_live",
      "summary": "",
      "vault_path": "",
      "signals": {}
    }
  },
  "exhausted": []
}
```

Field meanings (values come from the site pack):

- **`topics` keys** — short slugs from the question. Same question → same slug.
- **`attempts`** — one row per **(topic + surface + query)**. `verdict` is
  `no_match` | `candidates` | `harvested`. Skip a triple already recorded
  `no_match`.
- **`kind` / `depth` / `ttl_hint_h`** — site-defined. Do not invent a generic
  ladder that conflicts with the pack.
- **`via`** — `browser_live` or `web_read`.
- **`signals`** — page facts that justify ttl/depth. Not selectors.
- **`frontier`** — URLs still worth opening, per topic.
- **`exhausted`** — listing/search URLs already harvested into frontier/entries.

On reading `version: 1`, wrap the old `topic` string and top-level `frontier`
into `topics[<slug>]`, set `version: 2`, and write back. Keep ~12 `attempts`
per topic.

## Selector cache

Knowledge title **`browse-selectors-<site>`** (generic:
`browse-selectors-generic`). Role-keyed selectors derived from `outline`.
Site packs name the title and the `templates` keys (must match pack role
names). Default `ttl_hint_h` **168**.

Consult only after a pack miss (`collect matched_total=0` or `autoscroll
count=0`). Missing, stale, or also-zero → `outline` (2 AP). After an
outline-derived selector harvests rows, write it back with `last_verified_at`
from `<now>`. A cache entry that matches 0 is **deleted**. Pack selectors
always win when they match. Do not store whole `outline` snapshots.

```json
{
  "version": 1,
  "site": "",
  "templates": {
    "<role>": {
      "item": "",
      "count_selector": "",
      "fields": [{ "name": "", "selector": "", "attr": "" }],
      "source": "outline",
      "verified_on": "",
      "last_verified_at": "",
      "ttl_hint_h": 168
    }
  }
}
```

## Authoring a site skill

Directory `architect/skills/browser-live-<id>/`. Frontmatter `description`
**must list hosts**. Body: Match, ordered **Entry surfaces** table
(`Order | Surface | name | URL | Yields | Relevance judged on`), Selectors
with a **role key** per table, reveal-click labels, `kind` / `depth` /
`ttl_hint_h`, selector-cache title + role keys. Add the skill name to the
world's `skills_available`. Do not put host lists or parsers in the Ghost
engine or the Chrome extension.
