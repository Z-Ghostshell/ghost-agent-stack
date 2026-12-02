# Ghost Whisper

Ghost Whisper is the **heartbeat-stage LLM** that decides whether an agent should **wake**, **sleep**, or **exit** before the main think–act loop runs. Conceptually it is the agent’s **inner voice**: the ghost whispers to itself what to do next on each tick when work may need attention.

This document is the Whisper-specific design. For the full engine overview, see [design.md](design.md). For prompt assembly and data flow, see [prompt-structure.md](prompt-structure.md). For the `loop-cli` tool, see [loop-cli.md](loop-cli.md).

---

## Where it runs

On each `agent.Run` heartbeat, **after** a cheap Go pre-check (`AgentSnapshot.needsEvaluation()`), the runtime may call `evaluateGhostWhisper(ctx, snap)` in [`internal/agent/whisper.go`](../internal/agent/whisper.go). That helper can **skip the LLM** when the evaluation fingerprint is unchanged (see below) or when `whisper_min_interval_sec` throttles; otherwise it runs `ghostWhisper` (the actual chat call). Inbox messages **do not** go through Ghost Whisper; they go straight to `handleMessage` → think–act.

```mermaid
flowchart TD
  hb[heartbeat]
  idle[skip if AgentStatusIdle]
  snap[fetchSnapshot]
  need[needsEvaluation]
  ev[evaluateGhostWhisper]
  wake[handleMessageWithSnapshot AgentID whisper]
  sleep[sleep continue]
  exit[Stop]
  hb --> idle
  idle --> snap
  snap --> need
  need -->|false| hb
  need -->|true| ev
  ev -->|WAKE| wake
  ev -->|SLEEP| sleep
  ev -->|EXIT| exit
  sleep --> hb
```

**One thing per tick:** either the heartbeat branch runs (optionally Ghost Whisper, then maybe think–act) **or** one inbox message is consumed — not both in the same tick iteration.

---

## When the heartbeat runs Ghost Whisper

The pre-filter avoids an LLM call when there is nothing to evaluate. Ghost Whisper runs when **`needsEvaluation()` is true** (at least one task in **INTAKE**, **TODO**, or **WIP** — see [`internal/agent/agent.go`](../internal/agent/agent.go)) **or** when the agent’s `config.md` sets a non-empty **`tick_message`** (after trim). If both are false, the tick skips Ghost Whisper.

---

## Verdict protocol

Ghost Whisper uses a **plain-text** single-line response (not JSON structured output):

```
WAKE <directive message>
SLEEP
EXIT
```

- First token: `WAKE`, `SLEEP`, or `EXIT` (case-insensitive after trim).
- For `WAKE`, the rest of the line (after the first space) is the **`wake_message`** shown to the agent as its user content on wake.

**Request parameters** (in code): model from `EffectiveWhisperModel()` (`whisper_model` in `config.md`, else same as main `model`), `WhisperMaxTokens` (256), `WhisperTemperature` (0.1). The main agent uses its normal provider; only the model and these limits are overridden for the whisper call.

**Parsing:** `ParseWhisperVerdict` in `whisper.go` takes the first line only so a truncated tail does not break the verdict keyword.

**Failure policy:** If the provider is unset, `ghost-whisper.md` is missing, the LLM errors, or parsing fails, the implementation defaults to **wake=true** so agents are never stuck silent due to a transient failure. After a **transport** error (no HTTP response), `lastWhisperCallAt` is not advanced so `whisper_min_interval_sec` does not block immediate retries.

---

## `config.md` options (Ghost Whisper)

Parsed from the agent **`config.md`** (same file as `model`, `interval`, etc.):

| Key | Meaning |
|-----|---------|
| `whisper_model` | Model name for Ghost Whisper only (see `EffectiveWhisperModel()`). Must be a model your **`provider`** supports (e.g. OpenAI IDs for `provider: openai`; Gemini IDs only when using a Gemini-backed provider). |
| `whisper_context` | `full` (default) or `compact`. **Compact** uses stable RFC3339 task timestamps instead of “N ago”, caps **Done** tasks to the last 5, and truncates memory/knowledge to reduce input tokens. |
| `whisper_skip_unchanged` | If `false`, disables **fingerprint skip** (always call the LLM when the heartbeat would run Ghost Whisper, unless other skips apply). Default is to allow skipping. |
| `whisper_min_interval_sec` | Minimum seconds between Ghost Whisper **LLM** calls when the evaluation fingerprint is **unchanged** from the last successful call. `0` disables. |

**Tradeoff:** `whisper_context: compact` may hide knowledge that only appears past the truncation; use `full` or rely on **conditions** for knowledge-heavy wakes.

---

## Fingerprint skip and min interval

`WhisperEvaluationFingerprint` hashes stable snapshot fields: task queues (title, template, priority, attempts, created/updated nanos), `FinishedToday`, goal, calling, memory, knowledge, trimmed `tick_message`, and effective `whisper_context`. It does **not** hash the rendered user message (full mode embeds volatile “time since” strings).

If **`whisper_skip_unchanged`** is not disabled and the last Ghost Whisper outcome was **SLEEP** and the fingerprint equals the previous tick’s, the runtime **skips the LLM** (same as SLEEP, no wake). The first tick after start never skips (`lastWhisperOutcome` is none).

If **`whisper_min_interval_sec` > 0** and the fingerprint matches the last successful Whisper call and not enough time has passed, the runtime skips the LLM (even if the last outcome was **WAKE**), to limit spend when fingerprints are unstable.

OpenTelemetry: skipped ticks emit a short span `ghost.whisper {agentID}` with `whisper.skipped=true` and `whisper.skip_reason` (`unchanged_fingerprint` or `min_interval`).

---

## Prompts

| Role   | Source |
|--------|--------|
| System | World file `ghost-whisper.md` (`WorldContext.GhostWhisperMD` / `WorldConfig.GhostWhisperMD`), loaded by [`internal/config/world.go`](../internal/config/world.go) from `architect/worlds/{world}/ghost-whisper.md`. |
| User   | `BuildWhisperUserMessage` — agent id, kind, goal, task queue (intake/TODO/WIP/done, finished today), optional calling text, recent memory, accessible knowledge. Mode **`compact`** shrinks sections (see table above). |

Ghost Whisper content is **not** part of `BuildSystemPrompt` (world + laws + tools + “How You Operate”). It is only used for this separate chat request.

---

## Wake path

If the verdict is **WAKE**, `Agent.Run` calls `handleMessageWithSnapshot` with `AgentID: "whisper"` and a user message (the whisper `wake_message`, or defaults such as processing the task queue). The same **snapshot** used for Ghost Whisper is passed through so task/knowledge/memory are not fetched twice.

---

## Wiring and observability

- **Control plane** ([`internal/control/control.go`](../internal/control/control.go)): sets `WhisperProvider` on the agent when `GhostWhisperMD` is non-empty; same underlying `llm.Provider` as the agent, different model on the request.
- **Dependencies** ([`internal/agent/agent.go`](../internal/agent/agent.go)): `Deps.WhisperProvider`, field `whisperProvider`.
- **Tracing:** span name `ghost.whisper {agentID}`, attributes `whisper.wake`, `whisper.exit`.
- **Token usage:** recorded under `{agentID}/whisper` with role `whisper`.
- **Prompt debug:** when enabled, dumps under the agent’s prompt debug dir as `*-whisper-SUC.json` or `*-whisper-FAILED.json` (legacy `*-whisper.json` may still exist) with provider label `whisper`.

---

## Not the same as: conditions

**Conditions** (timers, file watches, cron, etc.) are separate: they are meant to be lightweight Go checks that can synthesize a `[whisper]` user message when they fire and drive think–act without the heartbeat LLM. Condition registry integration with the main loop is still incomplete for some tool paths; see [design.md](design.md) § Conditions.

---

## World layout

Under `architect/worlds/{world}/`:

```
├── ghost-whisper.md   — Ghost Whisper system prompt (verdicts, calling rules, response format)
```

Example: `architect/worlds/world6-Mafia-Town/ghost-whisper.md` in the world config assets.

---

## CLI

The **`whisper`** subcommand runs Ghost Whisper on a snapshot JSON; **`tick`** runs whisper then plan-act if wake. See [loop-cli.md](loop-cli.md).

---

## Related code

| Area | Location |
|------|----------|
| Whisper LLM + parse + user message builder | [`internal/agent/whisper.go`](../internal/agent/whisper.go) |
| Tick loop, envelope `whisper`, `Deps` | [`internal/agent/agent.go`](../internal/agent/agent.go) |
| Load `ghost-whisper.md` | [`internal/config/world.go`](../internal/config/world.go) |
| Inject `WhisperProvider` | [`internal/control/control.go`](../internal/control/control.go) |
| Tests | [`internal/agent/whisper_test.go`](../internal/agent/whisper_test.go), [`internal/agent/prompt_test.go`](../internal/agent/prompt_test.go) |
