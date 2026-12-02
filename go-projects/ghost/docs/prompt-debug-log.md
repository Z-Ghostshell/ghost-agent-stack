# Prompt debug log (LLM and Cursor CLI dumps)

Ghost can persist **JSON debug dumps** of the agent “kernel”: each **LLM chat request/response** in the think–act loop, auxiliary model calls (whisper, consolidation), and each **coding-agent sandbox run** (`*cursor-agent` / `*claude-agent`). These files are the operational equivalent of a **trace or snapshot** of the prompt chain—not an OS kernel core dump, but a reproducible record of what the model saw and returned, plus tool I/O where instrumented.

For storage paths and world scoping, see [storage.md](storage.md). For skill/token analysis using the same files, see [design.md — Skill activation and token discipline](design.md#skill-activation-and-token-discipline).

---

## Enabling dumps

LLM dumps are **disabled by default**. Enable a bounded debugging session explicitly by setting a non-empty **prompt debug root**. Loading a world or setting `world_id` does not enable capture. Ordinary captures may contain private conversation data; use a dedicated private local directory, not a shared/public volume.

| Source | Precedence / notes |
|--------|-------------------|
| `GHOST_PROMPT_DEBUG_DIR` | Environment override; wins over world config for the admin API’s `promptDebugRoot()` |
| `GHOST_PROMPT_DEBUG_RETENTION_DAYS` | Optional; `0`/unset disables GC. When `N>=1`, keep the last **N** local calendar days (today plus N−1 previous days) and delete older `YYYYMMDD` folders plus matching action-env run dirs. Sweeps at most once per 24h. |
| `paths.prompt_debug` in world YAML | Resolved into `Plane.PromptDebugDir` / agent `PromptDebugDir` |
| `world_id` | Does **not** set a prompt-debug directory; explicit YAML/environment opt-in is required |

Implementation: `internal/control/control.go` (`PromptDebugDir` on `Plane` / `Config`), `internal/api/prompts_admin.go` (`promptDebugRoot()`), `internal/config/worldcfg.go` (`ApplyWorldIDStoragePaths`).

### LLM capture security and bounds

`internal/agent/prompt_capture.go` applies to main-loop, whisper, and consolidation dumps:

- New directories use **0700**, new files **0600** with exclusive creation. Existing insecure capture directories or symlink paths are rejected, not chmod-ed. Use a filesystem that enforces these permissions.
- Capture stops **one hour after agent creation**, at **128 files** or **32 MiB** in the configured root's `llm/` tree (including existing files), whichever comes first. A single capture above **2 MiB** is omitted. These are write limits. Historical deletion is a separate retention sweep (below).
- Capture itself does not overwrite files. Existing over-limit trees stop further capture until an operator provisions a fresh private directory or retention GC removes old day folders.
- Password-tool and browser-tool payloads are always omitted from diagnostics. If the request exposes these tools or its history/response invokes them, **all message/response bodies and schemas are withheld**, including sibling prose and tool arguments. Only turn/tool identifiers, status, timing, and usage remain. Provider-native fields and inline media are never dumped, even for ordinary turns; provider-error bodies are also omitted.
- The same sensitivity boundary suppresses provider prompt/completion/error body traces while preserving metadata/usage spans. Ordinary safe tools retain useful event and trace output.
- Sensitive-capable runs do not launch action-env deep-debug bundles. This does not inspect or clean historical bundles, chat, memory, provider retention, or arbitrary secrets pasted into ordinary text. Safe credential workflows and browser observation enforcement remain separate runtime boundaries.

The limits above apply to **LLM files**, not the separate coding-agent writer described below. Do not assume this change sanitizes arbitrary workspace/coding-agent files or historical captures.

---

## Directory layout

Constants live in `internal/promptdebug/promptdebug.go`:

- **`llm/`** — LLM request/response JSON (`LLMSubdir`).
- **`cursor-cli/`** — Coding-agent tool run JSON (`CursorCLISubdir`).
- **`agent-environment/`** — [Action-env](action-env-replay.md) deep-debug bundles (`AgentEnvironmentSubdir`), one directory per run: `db/`, `workspace/`, `manifest.json`, `links.json`, etc.

Canonical layout (current):

```text
{prompt_debug_root}/
  llm/{agent_id}/{YYYYMMDD}/{timestamp}-….json
  cursor-cli/{agent_id}/{YYYYMMDD}/{timestamp}-{SUC|FAILED}.json
  agent-environment/{agent_id}/{run_id}/
    manifest.json
    links.json
    user_input.json
    db/…
    workspace/…
```

A **legacy** three-segment path is still accepted when listing/reading via the admin API: `{agent_id}/{YYYYMMDD}/….json` (treated as LLM). See `listPromptDebugFiles` / `promptDebugResolveReadPath` in `internal/api/prompts_admin.go`.

---

## LLM call chain (`llm/`)

### Main think–act loop

In `internal/agent/agent.go`, each **successful** chat completion triggers `dumpPrompt` with the current iteration index. On failure, limits, or completion, additional dumps record terminal state.

| Filename pattern | Meaning |
|------------------|---------|
| `{runPrefix}-iter{N}.json` | Snapshot after iteration `N` (0-based) **completed** successfully |
| `{runPrefix}-SUC.json` | Final success: model returned **no** tool calls (task finished from the LLM’s perspective) |
| `{runPrefix}-FAILED.json` | Terminal failure: LLM error, iteration limit, action-point limit, etc. |

**Run prefix:** The first dump in a run sets `runPrefix` to a local timestamp `20060102-150405.000000000`. All files for that run share this prefix. The **day directory** (`YYYYMMDD`) is derived from the **first eight characters** of `runPrefix` so a single run stays under one day folder even if it crosses local midnight (`dayKeyFromRunPrefix`).

**No per-run cleanup:** Finalization leaves intermediate `{prefix}-iter*.json` files intact. Exclusive writes and capture limits prevent overwriting historical files. Age-based deletion is the retention sweep below, not capture finalization.

### JSON payload (`promptDump`)

Each LLM file is a pretty-printed JSON object including:

- `agent_id`, `provider`, `model`, `timestamp`, `iteration`, optional `status`
- `max_tokens`, `temperature`
- `messages` — sanitized diagnostic copies of the chat thread; sensitive turns/history contain placeholders, not executable arguments or secret-bearing bodies
- `tools` — tool specs for ordinary turns only
- `response_format` when set on ordinary turns
- `response` — sanitized `content`, `tool_calls`, `usage`, or a constant error placeholder
- On final dumps: `total_input_tokens`, `total_output_tokens` (running sums across iterations)

Types: `promptDump`, `promptResponse`, `dumpPrompt` in `internal/agent/agent.go`.

### Auxiliary LLM calls (same `llm/` tree)

These reuse the same JSON shape but use distinct **filenames** and **agent_id** labels:

| Call site | File pattern | `agent_id` in JSON |
|-----------|--------------|---------------------|
| Ghost Whisper | `{ts}-whisper-SUC.json` / `-whisper-FAILED.json` (and legacy `*-whisper.json`) | `{id}/whisper` |
| Memory consolidation | `{ts}-consolidation.json` | `{id}/consolidation` |

Code: `internal/agent/whisper.go` (`dumpWhisperPrompt`), `internal/agent/consolidate.go` (`dumpConsolidationPrompt`).

---

## Cursor / Claude CLI call chain (`cursor-cli/`)

When a workspace tool whose name ends with **`cursor-agent`** or **`claude-agent`** finishes, `internal/tools/workspace.go` calls `dumpCursorCLIPrompt` (`internal/tools/dump_cursor_cli.go`).

Each file is:

```text
cursor-cli/{agent_id}/{YYYYMMDD}/{timestamp}-{SUC|FAILED}.json
```

`Status` is `FAILED` if the sandbox `exit_code != 0`.

### JSON payload (`cursorCLIPromptDump`)

Notable fields:

- `tool_name`, `input` (copy of params), `user_prompt` (from `args`)
- `stream_raw_lines`, `stream_progress` — parsed streaming or line-split stdout
- `orchestrator_output` — compact output passed back to the LLM as the tool result
- `sandbox`: `exit_code`, `duration_ms`, `stderr`, `stdout` (possibly truncated), `stdout_bytes`
- `sandbox_stdout_truncated` — stdout in the dump is capped at **2 MiB** (`maxCursorCLIPromptDebugStdout`)
- `artifacts` — paths/names from sandbox attachments

The prompt debug root is threaded from the plane into toolbox load (`internal/control/control.go` → `toolbox.Load` → `NewWorkspaceTool`). Only **coding-agent** tools get these dumps (`isCodingAgent`).

---

## Correlating LLM steps with Cursor dumps

There is no shared UUID between an LLM `iter` file and a `cursor-cli` file. Practical approaches:

1. **Time order** — Filename timestamps are local; sort by `updated_at` or name within the same `{agent_id}/{date}`.
2. **Thread contents** — Open the LLM dump: assistant `tool_calls` name the tool; the next `messages` entry with `role: tool` holds the orchestrator output that should match (or summarize) the corresponding `cursor-cli` `orchestrator_output`.
3. **Dashboard** — Debug UI tabs list LLM vs cursor-cli categories (`dashboard/src/pages/DebugPage.tsx`).

---

## Reading dumps via HTTP

When the server can see the same directory:

- `GET /api/admin/prompts` — lists files (`category=llm` default, or `cursor-cli`) using **`ReadDir`-only traversal** (`llm/{agent}/{YYYYMMDD}/`, legacy root `{agent}/{YYYYMMDD}/`, or `cursor-cli/…`): it does **not** walk every file under the prompt-debug root.

  **Rolling window:** if you omit `date`, `date_from`, and `date_to`, Ghost scans only the most recent **`PROMPT_DEBUG_LIST_MAX_DAYS`** calendar days on disk (default **365**). The JSON adds `truncated_recent_window`, and when true also `newest_day_scanned` / `oldest_day_scanned`. Use an explicit **`date`** or **`date_from`+`date_to`** to include older folders (each matching day directory is enumerated; still no recursive walk). `total` counts rows **after filters** within that scanned set.

  **`total_complete`** is true when the client can treat `total` as covering everything on disk for the configured scan (explicit single day or inclusive range), or after a **full tree walk**. **`precise_total=1`** (or `true`) forces a **`filepath.WalkDir` over the entire prompt-debug tree** (`full_scan`: true): slow on gcsfuse but includes all historical paths; filtering by `agent_id` / filename kind still applies after collection.

  **Single-day queries** set `truncated_recent_window=false` because there is no “rolling truncation” ambiguity for that folder set.

- `GET /api/admin/prompts/{path...}` — fetch one JSON body
- `POST /api/admin/prompts/cleanup` — run the retention sweep (admin key). No-op when `GHOST_PROMPT_DEBUG_RETENTION_DAYS` is unset/`0`, or when a sweep already ran in the last 24 hours (`skipped: true`). A daily CronJob can POST this; the engine also runs the same sweep shortly after boot and then at most once per 24h.

### Retention GC

Set **`GHOST_PROMPT_DEBUG_RETENTION_DAYS`** (Helm: `promptDebug.retentionDays`). The sweeper uses `ReadDir` (not a full tree walk) and deletes:

- `llm/{agent}/{YYYYMMDD}/` and `cursor-cli/{agent}/{YYYYMMDD}/` when `YYYYMMDD` is older than today minus N days
- `agent-environment/{agent}/{run_id}/` when `run_id` starts with such a date
- legacy `{agent}/{YYYYMMDD}/` at the root

Symlinked directories are skipped. A `.prompt-debug-gc` stamp in the root enforces the 24h floor. `0` disables deletion.

If `promptDebugRoot()` is empty or the path is missing, the API returns **503** with an explanatory error.

- `GET /api/admin/action-env` — see [action-env replay](action-env-replay.md). Two-level `ReadDir` per agent plus `Stat` on every `manifest.json`; JSON is read only for a capped subset when bundle count is very large (see **partial_manifest_read** / **manifests_read** in the JSON). When **`bundles_scanned`** exceeds **`max(limit×48, 512)`**, **`partial_manifest_read`** is true, **`manifests_read`** is the cap, and **`total`** still equals **`bundles_scanned`**. Sorting by `captured_at` can be imperfect while **`partial_manifest_read`** is true; narrow **`agent_id`** or raise **`limit`**.

---

## CLI and scripts

- **`loop-cli replay`** — Replays a saved **LLM** dump’s tool steps (with toolbox manifests); see [loop-cli.md](loop-cli.md) and `internal/replay` (schema mirrors `promptDump`; implementation shared with `replay-cli`).
- **`replay-cli run`** — Loads an [action-env bundle](action-env-replay.md) and replays the linked (or explicit) LLM JSON; use for operator flows after a deep-debug capture.
- **`scripts/analyze_prompt_debug_skill_activate.py`** — Scans LLM JSON for duplicate `syscall.skill.activate` usage; example in [design.md](design.md#skill-activation-and-token-discipline).

---

## Filename classification (admin / tooling)

`promptDumpKind` in `internal/api/prompts_admin.go` classifies LLM filenames:

- `whisper` — `*-whisper*.json`
- `action` — `*-SUC.json` / `*-FAILED.json` (excluding whisper-specific suffixes)
- `iteration` — `*-iterN.json`
- `other` — e.g. consolidation

This matches how operators filter “final outcome” vs “per-iteration” vs “sidecar model” dumps.
