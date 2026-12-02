# Action-env deep debug and `replay-cli`

This extends [prompt debug](prompt-debug-log.md) with an **opt-in, per-agent** capture of the **Ghost PostgreSQL** slice relevant to the agent plus a **static workspace** tree, written after an **inbox** think–act run ends (SUC/FAILED, including limits). It does **not** run for Ghost Whisper, tick, consolidation, or per-iteration `*-iterN.json` dumps.

## DreadShot vs Ghost PG

- **In-repo capture** exports the **Ghost** database tables you configure (default: `agents`, `memories`, `agent_skills`, `tasks`, `knowledge`, `knowledge_access`, `schedules`).
- A separate **application** database (sometimes referred to as “DreadShot” in product language) is **out of band**; merge or extend exports there if you need app-level entity rows.

## Enabling and storage

1. **Postgres** must be enabled for the Ghost process (same as other PG-backed features).
2. Set **per-agent** `deep_debug_enabled` (default off) via:
   - `GET/PUT /api/agents/{id}/runtime-debug` (JSON), or
   - Dashboard **Agents** tab → **bug** button next to the gear (read-only view of current JSON in v1).
3. The [prompt debug root](prompt-debug-log.md) must be explicitly set (same as for `llm/` and `cursor-cli/` dumps); `world_id` no longer enables it. Runs exposing/invoking password or browser tools **never launch deep bundles**, because a workspace/database snapshot cannot be treated as secret-free. The agent also stops initiating bundles after its one-hour LLM capture window. Existing bundles are not deleted or sanitized by this change. After a qualifying ordinary run, Ghost writes a directory under that root, **next to** `llm/` and `cursor-cli/`:

```text
{prompt_debug_root}/agent-environment/{agent_id}/{run_id}/
  manifest.json
  user_input.json
  links.json
  db/{table}.json
  workspace/…
```

`run_id` is the same **run prefix** as prompt-debug `llm/.../{run_id}-SUC.json` / `-FAILED.json` so you can line up [prompt dumps](prompt-debug-log.md) with the bundle. `links.json` records the relative path under the prompt-debug root for the final LLM JSON. If the prompt debug root is empty, deep debug is effectively a no-op (nothing is written).

## `replay-cli`

A dedicated binary (see `make build` → `bin/replay-cli`) replays a saved **LLM** dump (same format as `loop-cli replay`) while optionally loading toolbox tools from your manifests. It does **not** rehydrate the database into a live service in v1; the bundle is for inspection and for tooling that consumes `db/*.json` + `workspace/`.

```bash
replay-cli run --bundle /path/to/prompt_debug/.../agent-environment/{agent_id}/20060102-150405.000/ \
  --manifest /path/to/toolbox.yaml --remote http://toolbox:9091
```

- **Default LLM path:** with `--bundle` at `.../agent-environment/{agent_id}/{run_id}/`, you usually **do not need `--llm-dump`**: the CLI takes the parent of the `agent-environment` segment (your prompt debug root) and appends `llm_relative_path` from `links.json` (same tree as the bundle). Use `--llm-dump` only to override (e.g. a copy in another folder) or if the path cannot be derived.
- If the capture machine no longer has the same `prompt_debug` path, pass `--llm-dump /path/to/saved-...-SUC.json` (or keep bundle + dump under a common local prefix so the derived path exists).
- By default the replay result is written as `<llm-dump-basename>-replay.json` **next to the LLM file** (which can fail if that tree is read-only). Use **`--output-dir /path/to/writable-dir`** to write `…/<basename>-replay.json` there instead, or `--output /path/to/file.json` for an explicit path.
- See `internal/replay` (shared with `loop-cli replay`) and `cmd/replay-cli/main.go` for flags.

## Cost and PII

Exports can be large and sensitive. Use **max_bundle_bytes** (per agent) and a **tables** allowlist. Treat bundles as **admin-only**; set **redact** policies before sharing outside trusted environments. Capture runs **asynchronously** after the action completes so the user-facing path is not blocked.

## Fidelity

Replay uses the same JSON dump and toolbox execution path as `loop-cli replay`. Restoring a **live** environment from `db/*.json` is a separate step (not part of v1). Network, secrets, and wall-clock time are not guaranteed to match production.
