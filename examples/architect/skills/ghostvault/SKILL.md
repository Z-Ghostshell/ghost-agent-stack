---
name: ghostvault
description: >
  Store and retrieve important documents through GhostVault, the agent's
  durable long-term document store. Use whenever you want to keep notes,
  meeting summaries, research, or any reference material that you will want
  to find again by semantic search. Pairs the five `syscall.vault.*` tools
  with the small `syscall.knowledge.*` store for tiny coordination facts.
tools: [syscall.vault.discover, syscall.vault.write, syscall.vault.search, syscall.vault.read, syscall.vault.list]
peer_knowledge: []
---

# GhostVault

GhostVault is a chunked, embedded document store: you write text at a
path, the vault indexes it asynchronously, and later you find it again via
hybrid (dense + lexical) search or by reading the exact path. The vault
belongs to a single tenant that the operator wires to this agent; this skill
never creates collections or manages users.

## When to use Vault vs Knowledge

Use the right store for the artifact size and lifetime.

| Need | Use |
|------|-----|
| Notes, meeting minutes, research, drafts, summaries, exported markdown | **Vault** (`syscall.vault.write` — immediate commit) |
| User-requested file edits with review in Ghost Agent App | **ghostvault-edit** skill (`syscall.vault.propose`) |
| Semantic search over accumulated documents | **Vault** (`syscall.vault.search`) |
| Pointer "this exists at path X with title Y" for fast cross-turn recall | **Knowledge** (`syscall.knowledge.write`) |
| Small operational facts (preferences, identifiers, configuration hints) | **Knowledge** (`syscall.knowledge.write`) |
| Anything you want to re-read in full later | **Vault** (`syscall.vault.read`) |

When in doubt: if the artifact is more than a few short lines, store it in
Vault. Knowledge stays small and human-curated.

## Boot: discover your binding

Before the first vault operation in a session, call `syscall.vault.discover`.
It returns the bound tenant, the agent's capabilities, and the collections
the agent can use:

```json
{
  "tenant_id": "5f9d8e7a-...",
  "grants": ["read", "write", "admin"],
  "default_collection": "notes",
  "collections": [{"name": "notes", "id": "...", "capabilities": ["read", "write", "admin"]}]
}
```

- If `collections` is empty, the operator has not bootstrapped a collection.
  Stop and ask the user instead of trying to write.
- If only one writable collection exists, the other vault tools accept an
  empty `collection` and use it automatically.
- If multiple writable collections exist, pass `collection` explicitly on
  every `write` / `read` / `list` call.

## Store a document

Use `syscall.vault.write` with `wait=true` (the default) so you only continue
after the document is indexed and searchable.

Path conventions for the default `notes` collection:

- `inbox/YYYY-MM-DD-short-slug.md` for new captures (meeting notes, raw
  research, dump-from-chat artifacts). Use today's date, lowercase slug
  with hyphens, no leading slash.
- `archive/...` for documents that have been processed but should remain
  searchable.
- Keep paths stable: writing the same path again creates a new version of
  the same document, which is what you want for follow-up edits.

```
syscall.vault.write {
  "path": "inbox/2026-06-01-q3-planning-notes.md",
  "content": "# Q3 planning\n\n...",
  "mime": "text/markdown"
}
```

The write returns `{document, version, status: "ready"}` when indexing
finishes (~30 s cap). v1 supports text content only — `text/markdown`,
`text/html`, `text/plain`, and the common code mimes. Binary originals
(PDF, EPUB) belong on the GhostVault dashboard, not in `syscall.vault.write`.

## Retrieve: search then read

Two-step retrieval is the default pattern.

1. `syscall.vault.search` with a natural-language query. Hybrid mode
   combines dense embeddings with lexical matching. Pass `return: "full"`
   when you need the full chunk text in hits; otherwise the API returns
   snippets, which are usually enough to decide whether to read the source.
2. If a hit looks relevant, `syscall.vault.read` with that hit's `path` to
   get the full extracted text. Use `content: "metadata"` if you only need
   version info.

```
syscall.vault.search { "query": "q3 budget approval", "k": 5, "return": "metadata" }
syscall.vault.read   { "path": "inbox/2026-06-01-q3-planning-notes.md" }
```

When you know the rough location but not the exact slug, `syscall.vault.list`
with a `prefix` (e.g. `inbox/2026-06/`) browses paths directly.

## Optional: Knowledge pointers

After storing a document you want to recall reliably without searching,
write a one-line Knowledge entry as an index card:

```
syscall.knowledge.write {
  "title": "doc:inbox/2026-06-01-q3-planning-notes.md",
  "content": "Q3 planning notes from June 1 meeting; search 'q3 budget' or read the path."
}
```

This is **optional**. Vault remains the source of truth; Knowledge entries
just shortcut "what does the agent know exists." Skip them for routine
captures; use them for documents you expect to reference repeatedly.

## Hard rules

- **Do not** call `syscall.vault.*` to create collections, tenants, users,
  or API keys. Operators handle provisioning; agents only read/write/search.
- **Do not** try to upload binary files (PDF, EPUB) through
  `syscall.vault.write` — content goes through as a string and indexing
  will fail. Extract text first and write that.
- **Do not** delete documents in this skill — `syscall.vault.delete` is
  intentionally not granted in v1.
- **Do not** assume a default collection. Call `discover` first or pass
  `collection` explicitly.

## Note references from Ghost Agent App

When the user `@`-attaches vault paths, the WebSocket turn may include a
`[Note refs: …]` hint. Treat those as explicit paths the user wants in
context: call `syscall.vault.read` on each before answering questions about
them.

## Quick reference

| Tool | Use for |
|------|---------|
| `syscall.vault.discover` | Boot: list tenant + collections + capabilities |
| `syscall.vault.write` | Store text/markdown at a path (auto-indexed) |
| `syscall.vault.search` | Hybrid semantic + lexical search across collections |
| `syscall.vault.read` | Fetch the full extracted text of a specific path |
| `syscall.vault.list` | Browse documents by path prefix |
