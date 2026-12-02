---
name: browser-live-reddit
description: >
  Scrape Reddit threads and comments via Ghost Hand (tool.browser_live).
  Hosts: reddit.com, www.reddit.com, old.reddit.com.
  Use when the user names Reddit, r/, or the armed tab is on those hosts.
  Multi-item harvest uses outline / autoscroll / expand / collect.
  Multi-thread crawls keep a rolling ledger at knowledge title
  browse-ledger-reddit.
tools: [tool.browser_live, tool.web_search, tool.web_read, syscall.knowledge.read, syscall.knowledge.write, syscall.knowledge.create, syscall.vault.write]
---

# Browser live Reddit

Site pack for Reddit. **User constraints this turn win** (if they forbid
old.reddit, do not use it). Procedure (sizing, job record, source-before-derived,
retries, resume) is the execution loop. This pack is Reddit facts.

## Match

- Hosts: `reddit.com`, `www.reddit.com`, `old.reddit.com`
- User said Reddit, r/<name>, or pasted a reddit.com URL

## Live tab

Stay on the URL the user named.

- Do **not** rewrite `www.reddit.com` → `old.reddit.com` on the armed tab.
- Do **not** `navigate` to `.json` in Chrome.

## Selectors (www / new Reddit)

`shreddit-comment` and `shreddit-post` are custom elements. Attributes live
on the host tag; the comment body is in light-DOM `[slot="comment"]`.
Shadow-piercing `collect` / `outline` already walk shadow roots.

If `collect` reports `matched_total=0` (or `autoscroll` reports `count=0`):
try `browse-selectors-reddit` for that role key if it exists and is fresh
(≤ 7 days); otherwise `outline` once and retry with the repeating tag it
prints. After an outline-derived selector actually harvests rows, write it
back to `browse-selectors-reddit`. A cached selector that also matches 0 is
deleted, not retried. Pack selectors always win when they match.

### Thread comments

Role key: `thread_comments`.

| Role | Value |
|------|--------|
| Item | `shreddit-comment` |
| Count | `shreddit-comment` |
| Fields | `{name:"author", selector:"", attr:"author"}` ; `{name:"time", selector:"", attr:"created"}` ; `{name:"permalink", selector:"", attr:"permalink"}` ; `{name:"content", selector:"[slot=\"comment\"]", attr:""}` ; `{name:"depth", selector:"", attr:"depth"}` |
| Expand | **Always pass `selector`**: `button, [role="button"], [aria-expanded="false"]`. Then `text_contains` one of: `more replies`, `more comments`, `View more comments`, `View entire discussion`. Do **not** expand with `text_contains` alone — "more replies" / "Continue this thread" are often `<a href>` to another comment URL. |

`@created` is an ISO timestamp on the host. Visible `5h ago` text is also
valid if the attribute is empty — record what the page gave you.

If `@permalink` is a path, prefix `https://www.reddit.com`.

### Listing / feed posts

Role key: `listing_posts`. Use on a subreddit feed (`/r/<sub>/`, hot/new/top),
**not** on `/search/`.

| Role | Value |
|------|--------|
| Item | `shreddit-post` |
| Fields | `{name:"title", selector:"", attr:"post-title"}` ; `{name:"author", selector:"", attr:"author"}` ; `{name:"permalink", selector:"", attr:"permalink"}` ; `{name:"score", selector:"", attr:"score"}` ; `{name:"comments", selector:"", attr:"comment-count"}` ; `{name:"time", selector:"", attr:"created-timestamp"}` |

### Search posts (`type=posts`)

Role key: `search_posts`. Search result cards are **not** `shreddit-post`.
Do not call `state` to recover hrefs — collect from the card that owns the
title link.

| Role | Value |
|------|--------|
| Item | `div[data-testid="search-post-with-content-preview"]` |
| Fields | `{name:"title", selector:"a[data-testid=\"post-title\"]", attr:""}` ; `{name:"permalink", selector:"a[data-testid=\"post-title\"]", attr:"href"}` ; `{name:"snippet", selector:"", attr:""}` |

`snippet` includes votes and comment count as visible text (there is no
comment-count attribute on this card). Those rows are **pointers**:
`navigate` into each matching permalink and harvest with `thread_comments`.
Do **not** treat the snippet as the comment the user asked for.

If this item matches 0, `outline` and look for `a[data-testid="post-title"]`.
Do not fall back to `div[data-testid="sdui-post-unit"]` as the item — the
title link is not a descendant of that node, so `title` / `permalink` come
back empty.

### Search comments (`type=comments`)

Role key: `search_comments`.

Comment search cards are **not** `shreddit-comment`. Likely item:
`[data-testid="search-sdui-comment-unit"]`. Fields:
`{name:"content", selector:"[data-testid=\"search-comment-content\"]", attr:""}` ;
`{name:"permalink", selector:"a[href*=\"/comments/\"]", attr:"href"}`.

Those rows are **pointers**. `navigate` into each parent thread and harvest
full comments with `thread_comments`.

### Selectors (old.reddit.com)

Only when the armed tab is already on old.reddit, or the user asked for it.

Role key: `old_thread_comments`.

| Role | Value |
|------|--------|
| Item | `.comment` |
| Fields | `{name:"author", selector:".tagline .author", attr:""}` ; `{name:"time", selector:"time", attr:"datetime"}` ; `{name:"permalink", selector:"a.bylink", attr:"href"}` ; `{name:"content", selector:".usertext-body .md", attr:""}` |
| Expand | `selector`: `button, [role="button"], .morecomments a` plus `text_contains`: `more comments` |

## Entry surfaces

Try in order. Order follows what each surface *yields*, not site folklore.
The `name` column is the `surface` key you record in `browse.attempts`.

| # | Surface | name | URL | Yields | Relevance judged on |
|---|---------|------|-----|--------|---------------------|
| 1 | Site post search | `post_search` | `/search/?q=<query>&type=posts&sort=relevance` | Thread candidates with comment counts | Post title |
| 2 | Subreddit post search | `sub_search` | `/r/<sub>/search/?q=<query>&restrict_sr=1&type=link` | Same, narrower | Post title |
| 3 | Site comment search | `comment_search` | `/search/?q=<query>&type=comments` | Single comments scattered across threads | The parent thread, not the card snippet |
| 4 | Off-site | `web_search` | `tool.web_search "<terms> reddit"` | Thread URLs the on-site search ranked away | Title + snippet, then open it |
| leaf | Thread permalink | — | `/r/<sub>/comments/<id>/…` | The comments themselves (content, not pointers) | — |

Surface 1 first for "N comments about X": it returns threads with a comment
count, so you can tell whether a candidate can even supply N. Surface 3 is for
scattered quotes across many threads — its rows are one comment each, so
reaching N from it means opening every parent thread anyway.

Do not bounce through a third-party scrape site. Do not click username /
profile / subreddit chrome to "get" a body.

Collect role by surface: `search_posts` on `/search/?type=posts`,
`listing_posts` on a subreddit feed, `search_comments` on `type=comments`.

## Traps

- **Lazy comments:** a 433-comment thread does not put 433 `shreddit-comment` nodes in the DOM on first paint. `autoscroll` then `expand` then `autoscroll` again. If autoscroll reports `initial count already at target` and the thread is longer, raise `target_count` and call autoscroll again.
- **Collapsed trees:** "more replies" must be `expand`ed with an explicit **button** `selector` or `collect` only sees the visible spine. If the result includes `navigated_to=`, you clicked a permalink — stop expanding on that page.
- **Same-page harvest:** after the first autoscroll/expand/collect on a **thread**, do **not** `navigate` (including back to the same URL). That reloads and drops loaded comments. Moving from a search or listing page into a thread is descent, not this rule.
- **old.reddit vs www:** different DOM. Do not use `shreddit-comment` on old.reddit.
- **Harvest actions missing:** if the tool says the extension does not support `collect` / `expand` / `autoscroll`, fall back to `scroll`/`click`/`extract` and tell the user to update Ghost Hand.
- **Search-rank ≠ relevance:** search hit #1 is often an old thread that merely mentions the query. If `browse-ledger-reddit` already marks a thread as the user's target (or `comments_expanded` / the permalink they named), harvest **that** URL first. Do not burn the budget on search card #1.

## Ledger

Knowledge title (create if missing): **`browse-ledger-reddit`**. Same JSON
shape as scrape's `browse` object; use the `kind` / `depth` / `ttl_hint_h`
values below.

Vault bodies: `research/reddit/<subreddit>/<post-id>-<short-slug>.md`
(default `notes` collection). Merged topic dumps:
`research/reddit/<slug>-comments.md`.

Selector cache title: **`browse-selectors-reddit`**. Template role keys:
`thread_comments`, `listing_posts`, `search_posts`, `search_comments`,
`old_thread_comments`. Selector `ttl_hint_h`: **168**.

### kind

| `kind` | Page |
|--------|------|
| `search` | Site or subreddit search results |
| `listing` | Subreddit hot/new/top, user profile posts |
| `thread` | A post permalink (OP + comments) |

### depth (thread ladder)

`listing_only` < `thread_top` < `comments_expanded`

- **`listing_only`** — saw title/score/comment-count on a search or listing page. Not enough to quote the thread.
- **`thread_top`** — opened the permalink, collected OP / first comments (`collect` without expand+autoscroll to target).
- **`comments_expanded`** — `autoscroll` + `expand` + `collect` until keywords hit, N items, the thread ended, or count stopped growing.

A search-result hit stored as `listing_only` must be opened if this turn
needs quotes. Do not skip it because the URL is "already in the ledger".

### ttl_hint_h

Set from **page signals**, not from Reddit's archive-month folklore.

| Situation | `ttl_hint_h` |
|-----------|----------------|
| `search` or `listing` | 12 |
| Thread posted within ~48h (still accumulating comments) | 24 |
| Thread older than ~7d, unlocked | 720 |
| Page shows locked / archived / "comments are locked" | 8760 |

If you cannot tell age, use 24 for threads.

## Harvest one thread

Pasted permalink: `navigate` once, then this section until N or the thread is
exhausted. Topic ask: walk **Entry surfaces** in order; search cards are
pointers; N accumulates across threads. Prefer a known target permalink
(`thread_top` / `comments_expanded`) over search hit #1.

1. `wait` if the first action looks empty or chrome-only.
2. `autoscroll` `count_selector=shreddit-comment` `target_count=<N or 100>`.
3. `expand` with `selector=button, [role="button"], [aria-expanded="false"]`
   and `text_contains=more replies` `count_selector=shreddit-comment`. Repeat
   for `View more comments` if remaining. Skip "Continue this thread" (it
   navigates). While `remaining=true`, `expand` again before `collect`.
4. `autoscroll` again if count is still short. Do **not** `navigate`. If
   autoscroll says the initial count already met the target, raise
   `target_count`.
5. `collect` the `thread_comments` `fields` array. Paginate with the printed
   `offset=` while `truncated=true`.

Each row: `author`, `content`, `time` (relative or `created` attr),
`permalink`. Do not invent a field. Collect **exactly N**.

Prefer reusing a fresh `comments_expanded` vault note over another `navigate`.

## HTTP fast path (optional)

Only when Ghost Hand is **not** the point of the turn (no armed session, or
the user asked for a quick public lookup) **and** they did not forbid
old.reddit: `tool.web_read` on the old.reddit HTML of the same thread.

If they said use reddit.com / not old: skip this path; stay on live harvest.

When this path is allowed, prefer it to **backfill a ledger summary**
(`via`: `web_read`) — one `web_read` (2 AP) is cheaper than
`navigate` (8) + harvest. Record `depth` honestly: a single HTML
read is usually `thread_top`, not `comments_expanded`, unless the page
clearly includes the comment thread you needed. `web_read` drops hrefs.

## Budget

Prefer harvest actions over `screenshot` and over per-click `state`/`extract`.
Do not `state` a search page to recover permalinks the right `collect` item
already has.

One comments_expanded thread is about **42 AP / 7 iterations**
(`navigate` 8 + `outline` 2 + `autoscroll` 8 + `expand` 8 + `autoscroll` 8 +
`collect`×2 = 8). Ghostline 220 AP covers ~4–5 threads. Do not raise
archetype caps for this.

If harvest actions are unavailable, `extract` with `scope: full` and
`max_chars` toward 60000 — not 6000.
