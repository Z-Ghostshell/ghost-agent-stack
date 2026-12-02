---
name: ghostvault-edit
description: >
  Stage vault file edits for user review in Ghost Agent App. Use when the
  user asks to update, create, or delete vault documents conversationally.
  Never commits directly; the user previews diffs and commits in the app.
tools:
  [
    syscall.vault.discover,
    syscall.vault.read,
    syscall.vault.read_draft,
    syscall.vault.propose,
    syscall.vault.list,
  ]
peer_knowledge: []
---

# GhostVault Edit (propose → review → commit)

Use this skill when the user wants to **change existing vault files** or
**create/delete** documents based on natural language ("update notes/foo.md
to add a conclusion", "create inbox/summary.md with ...").

**Do not** use `syscall.vault.write` for conversational edits. That tool
commits immediately and re-indexes. The app cannot show a diff or ask the
user to approve.

## Workflow

1. `syscall.vault.discover` (once per session if needed).
2. For each path you will change:
   - `syscall.vault.read_draft` first (staged content from an earlier turn).
   - If no draft, `syscall.vault.read` (committed content).
   - **Read the source, not the extracted text.** For HTML, code, or any
     non-markdown/plain file, pass `content=raw` so you get the original
     bytes (tags, layout, styling) — not `content=text`, which returns
     stripped prose. Editing from `text` would replace the designed file
     with plain text. Use `content=raw` on both `read_draft` and `read`.
3. Build the **full file body** for create/update ops (v1: no patch/hunk API).
4. `syscall.vault.propose` with one or more ops in a single batch:

```json
{
  "ops": [
    {
      "op": "update",
      "path": "notes/foo.md",
      "content": "# Foo\n\n...full markdown...",
      "mime": "text/markdown",
      "content_format": "markdown"
    }
  ]
}
```

5. Tell the user edits are **staged in Pending edits** for review. They
   commit or discard in the app. **Never** call a commit syscall.

## Op types

| op | When |
|----|------|
| `create` | Path does not exist yet |
| `update` | Replace content at an existing path |
| `delete` | Soft-delete on commit (show user what will be removed) |
| `rename` | Move `path` → `to_path` on commit (re-indexes). Optional `content` / `mime` / `content_format` writes the new body at `to_path` after the move. Prefer this over create+delete when changing extension (e.g. Ghost Touch → `.html`). |

Rename example:

```json
{
  "ops": [
    {
      "op": "rename",
      "path": "notes/draft",
      "to_path": "notes/draft.html",
      "content": "<!DOCTYPE html>\\n...",
      "mime": "text/html",
      "content_format": "html"
    }
  ]
}
```

## Rules

- Requires an active **dialog** (Ghost Agent App chat). `dialog_id` is
  injected automatically on WebSocket turns; pass it explicitly on headless
  channels if needed.
- `syscall.vault.search` reflects **committed** content only; drafts are
  invisible until the user commits.
- If the user saved the file manually while a draft exists, the draft may
  become **stale**; ask them to discard and re-propose.
- Binary files (PDF, etc.) are out of scope; string bodies only.
- Prefer `rename` when the path must change; fall back to create + delete in
  one proposal only if rename is unavailable.

## vs `ghostvault` skill

| Intent | Skill / tool |
|--------|----------------|
| User wants to edit files with review | **ghostvault-edit** + `propose` |
| Brain-friendly reformat of the vault target (Ghost Touch) | **ghost-touch** + `propose` |
| Agent captures notes autonomously | **ghostvault** + `write` |
| Dialog transcript persistence | System (not agent `write`) |

## Note references from Ghost Agent App

Ghost Agent App may prepend structured hints on WebSocket user turns:

- `[Vault target: path (collection: name; …)]` — the file the user has open
  (or is reviewing in Pending). Default propose target for “update this” /
  “add a section” requests.
- `[Note refs: path (collection), …]` — extra vault paths the user `@`-attached
  for context (read-only unless the user asks to edit them).

Rules:

- If the target hint mentions **stale draft**, tell the user to discard in
  Pending before re-proposing. Do not build on stale draft content.
- If the target hint mentions **staged draft exists** (not stale), call
  `syscall.vault.read_draft` on that path before `read`.
- Read the **target** first, then each **note ref**, before answering or
  proposing.
- When there is **no vault target** but exactly **one note ref** and the user
  clearly wants an edit, treat that ref as the propose target.
- When there are **multiple note refs** and edit intent but no target, ask
  which file to edit.
