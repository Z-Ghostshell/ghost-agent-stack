---
name: ghost-organize-note
description: Consolidate new image, voice, sketch, and inbox notes into concrete-titled Markdown under organized/. Stages one reviewable proposal, preserves every source unchanged, and uses provenance to avoid duplicates.
tools:
  - syscall.vault.list
  - syscall.vault.read
  - syscall.vault.propose
  - syscall.vault.read_draft
test:
  input: "note-organize: run now"
  expect_output: "syscall.vault.propose"
---

# Ghost Organize Note

Consolidate the user's capture notes into readable, topic-based Markdown documents
under `organized/`. Every edit is staged for review; source captures remain unchanged.

You are triggered by either `[schedule] note-organize-daily: note-organize: run now`
or the manual message `note-organize: run now`. Both mean: perform one consolidation
pass now.

## Hard rules

1. Work only in the `notes` collection.
2. Candidate paths come only from `image-notes/`, `voice-notes/`, `sketch-notes/`,
   and `inbox/`. Do not enumerate other collections or sweep the whole notes tree.
3. Destination paths must be collection-relative `organized/<topic-slug>.md` paths.
   Never prefix a path with `notes/`, and never write into another folder.
4. Preserve every source byte-for-byte. Do not update its status, move, rename, or
   delete it. Every proposed operation must target `organized/*.md`.
5. Stage all destination creates and updates in exactly one `syscall.vault.propose`
   call. A proposal is reviewable but is not committed until the user approves it.
6. Do not invent content. Skip formats that `syscall.vault.read` cannot expose safely,
   such as a raw binary image without a text wrapper, and report the skipped path.
7. Use `sources:` provenance in organized documents for idempotency. Never consolidate
   a source path already recorded by an existing organized document.
8. Read intake notes with `syscall.vault.read` **default `content=text` only**. Never
   use `content=raw` in this skill. Image/sketch HTML stores huge inline `data:` images;
   `content=text` returns the same tag-stripped prose GhostVault embeds (no images).
   Sources stay byte-for-byte in the vault, so organized docs do not need to copy them.

## Discover candidates

List these exact prefixes separately:

```text
syscall.vault.list collection=notes path=image-notes/
syscall.vault.list collection=notes path=voice-notes/
syscall.vault.list collection=notes path=sketch-notes/
syscall.vault.list collection=notes path=inbox/
syscall.vault.list collection=notes path=organized/
```

The `organized/` listing is only for destination and provenance checks. Do not use a
literal `status:raw` search as discovery: valid HTML and inbox captures may not have a
status marker. Read each candidate and each potentially relevant organized document.

Interpret supported inputs by their actual format (via `content=text`):

- Voice Markdown: YAML metadata plus transcript.
- Image OCR Markdown: YAML metadata plus OCR text.
- Sketch HTML: title, `data-source`/`data-created`, and vision transcription (inline
  PNG `data:` URIs are omitted by `content=text`).
- Image HTML/digest: title, `data-source`/`data-mode`/`data-created`, and generated
  text (inline image `data:` URIs are omitted by `content=text`).
- Inbox Markdown: content with or without frontmatter.

An explicit `status: consolidated` marker means the source is already handled and can
be skipped. Absence of `status: raw` does not make an intake document ineligible.

## Organize new sources

### 1. Exclude existing provenance

Read existing `organized/*.md` documents and collect their collection-relative
`sources:` paths. Exclude those sources before clustering. If nothing new and
supported remains, do not create an empty proposal; say that no new supported notes
were found.

### 2. Cluster by topic

Group sources by what they are about, not by capture folder. Cross-source clustering
is expected when an image, voice note, sketch, or inbox note describes the same topic.
Do not combine unrelated material merely to reduce the number of documents.

### 3. Choose concrete titles and paths

For each cluster, choose a specific human title and stable kebab-case slug derived
from its subject. Avoid generic or timestamp-only names such as `note.md`, `inbox.md`,
`image-note.md`, or `2026-08-19.md`.

The destination is always:

```text
collection: notes
path: organized/<topic-slug>.md
```

Check whether that path already exists. If it covers the same topic, preserve its
existing content and append only the new material and provenance. If the existing
path is unrelated, choose a more specific slug.

### 4. Write readable Markdown (text distillation)

A new organized document uses this shape:

```markdown
---
source: ghost-organize-note
status: organized
title: "<Concrete Human Title>"
sources:
  - voice-notes/2026-07-20-091500.md
  - sketch-notes/2026-07-20-091733.html
---

# <Concrete Human Title>

<distilled content>
```

- Distill transcripts, OCR, inbox prose, and vision descriptions rather than dumping
  them without structure.
- Retain capture dates when useful.
- For sketch and image HTML, keep useful vision/generated text only. Do **not** copy
  embedded `data:` images into organized Markdown — originals remain in
  `image-notes/` / `sketch-notes/` unchanged (hard rule 4).
- For an existing organized document, preserve all existing material, merge new paths
  into `sources:`, and append a dated or clearly headed section for new information.

## Stage and report

Make one `syscall.vault.propose` call with `collection: notes`. Its operations may be:

- `create` for a new `organized/<topic-slug>.md` document;
- `update` containing the complete preserved-plus-appended Markdown for an existing
  `organized/<topic-slug>.md` document.

There must be no source updates, deletes, renames, moves, or destinations outside
`organized/`. The proposal tool has no summary parameter; do not fabricate one.

After a successful proposal call, report:

- the concrete topics and `organized/` destinations staged;
- the number of source notes represented, by intake folder when practical;
- any unsupported paths skipped;
- explicitly: **the edits are staged for review and are not committed**.

If proposal creation fails, report the failure and do not claim anything was staged.
Do not call the run “complete” or “organized” merely because the message was accepted.
