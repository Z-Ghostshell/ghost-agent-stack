# LLM Providers

Ghost is LLM-agnostic. The engine doesn't care which model thinks — Gemini, OpenAI, or Anthropic. All three are first-class citizens behind a single interface. Each agent picks its own provider and model via `agent.md`.

---

## Architecture

```
              ┌───────────────────────────┐
              │       llm.Registry        │
              │  map[string]Provider       │
              └────────────┬──────────────┘
                           │ Get(name)
            ┌──────────────┼──────────────┐
            │              │              │
            ▼              ▼              ▼
     ┌────────────┐ ┌────────────┐ ┌────────────┐
     │  Traced     │ │  Traced     │ │  Traced     │
     │  (Gemini)   │ │  (OpenAI)   │ │  (Anthropic)│
     └──────┬─────┘ └──────┬─────┘ └──────┬─────┘
            │              │              │
            ▼              ▼              ▼
     ┌────────────┐ ┌────────────┐ ┌────────────┐
     │  Gemini     │ │  OpenAI     │ │  Anthropic  │
     │  Provider   │ │  Provider   │ │  Provider   │
     └────────────┘ └────────────┘ └────────────┘
            │              │              │
            ▼              ▼              ▼
     generativelanguage   api.openai.com  api.anthropic.com
     .googleapis.com
```

Every provider is wrapped in a `TracedProvider` at registration time. All LLM calls automatically get OpenTelemetry spans. The agent never knows tracing exists.

---

## The Provider Interface

```go
type Provider interface {
    Name() string
    Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error)
    StreamChat(ctx context.Context, req *ChatRequest) (<-chan ChatChunk, error)
}
```

Three methods. `Chat` for synchronous request-response. `StreamChat` for token-by-token streaming via a Go channel. Both accept the same `ChatRequest` and return compatible types.

The `Registry` maps provider names to instances. The control plane registers all three at startup. Each agent resolves its provider by name from the registry.

---

## Request / Response Types

Shared across all providers — defined in `pkg/types`:

**ChatRequest:**

| Field | Type | Description |
|-------|------|-------------|
| `Model` | string | Model override (provider default if empty) |
| `Messages` | []Message | Conversation history |
| `Tools` | []ToolSpec | Available tools for function calling |
| `Temperature` | float64 | Sampling temperature |
| `MaxTokens` | int | Output token limit |
| `ResponseFormat` | *ResponseFormat | Optional JSON schema for text-only responses (when used without tools) |
| `StrictToolParams` | bool | When true, tool-call arguments must exactly match Parameters schema |

**ResponseFormat** constrains the model to return schema-valid JSON in `Content`. Used when there are no tools and you want structured JSON in `Content`. When set, providers send a JSON schema to the API; `Content` is valid JSON. Ghost Whisper (`internal/agent/whisper.go`) does **not** use `ResponseFormat`; it uses plain-text verdicts.

**StrictToolParams** enables strict tool parameter validation. Providers add `strict: true` to each tool so arguments conform exactly to the schema. Call sites: agent THINK loop (`internal/agent/agent.go`), `chatLoop` in loop-cli and skill-cli.

**ChatResponse:**

| Field | Type | Description |
|-------|------|-------------|
| `Content` | string | Text response |
| `ToolCalls` | []ToolCall | Function calls requested by the model |
| `Usage` | Usage | Token counts (input + output) |
| `RawModelTurn` | json.RawMessage | Provider-specific payload for faithful replay |

**ChatChunk (streaming):**

| Field | Type | Description |
|-------|------|-------------|
| `Content` | string | Text delta |
| `ToolCall` | *ToolCall | Incremental tool call |
| `Done` | bool | Stream complete |
| `Err` | error | Stream error |
| `Usage` | *Usage | Final token counts (on last chunk) |

---

## JSON Structured Output

Two mechanisms improve response quality and enable standard `encoding/json` parsing:

1. **ResponseFormat** (text JSON): For LLM calls that expect a JSON object in `Content` with no tools. Set `ResponseFormat: &types.ResponseFormat{JSONSchema: schema}` where `schema` is a JSON Schema object. The model returns valid JSON.

2. **StrictToolParams**: For tool-using calls. Set `StrictToolParams: true` so tool-call arguments strictly match each tool's `Parameters` schema. Reduces invalid or hallucinated fields.

Providers that do not support these options ignore them; existing fallback parsing remains. Ghost Whisper uses a plain-text verdict format (WAKE/SLEEP/EXIT), not JSON.

---

## Model Selection

Each agent declares its provider and model in `agent.md`:

```markdown
provider: gemini
model: gemini-2.5-flash
temperature: 0.7
max_tokens: 8192
```

The control plane reads this at agent creation via `ParseAgentMD`, then resolves the provider from the registry. If `model` is set in the request, it overrides the provider's default — so an agent configured for `gemini-2.5-flash` can still make one-off calls with a different model.

---

## Router Fallback (llm-router)

Each provider resolves its endpoint and credential independently at request time. When a provider's individual settings are empty, Ghost falls back to a single shared `llm-router` config so one endpoint + key can power every provider (and TTS/STT).

**Precedence (per provider): individual > router > public default.**

| Provider | Endpoint resolution | Credential resolution |
|----------|--------------------|----------------------|
| OpenAI | `OPENAI_BASE_URL` → `LLM_ROUTER_BASE_URL` + `/v1` → public default; then append `/chat/completions` | `OPENAI_API_KEY` → `LLM_ROUTER_API_KEY` (sent as `Authorization: Bearer`) |
| Anthropic | `ANTHROPIC_BASE_URL` → `LLM_ROUTER_BASE_URL` + `/v1` → public default; then build `/v1/messages` | `ANTHROPIC_API_KEY` → `LLM_ROUTER_API_KEY` (sent as `x-api-key`) |
| Gemini | `GEMINI_API_BASE` → `GEMINI_BASE_URL` → `LLM_ROUTER_BASE_URL` + `/v1beta/models` → public default | `GOOGLE_API_KEY` → `LLM_ROUTER_API_KEY` |
| TTS / STT | `GIS_TTS_ROUTER_BASE_URL` → `LLM_ROUTER_BASE_URL` | `GIS_TTS_ROUTER_API_KEY` → `LLM_ROUTER_API_KEY` (Bearer) |

**Gemini auth note:** the direct-Google path authenticates with a `?key=` query parameter, but the router's inbound auth only accepts `Authorization: Bearer` / `x-api-key` / `?api_key=`. So when the Gemini key comes from the router (`GOOGLE_API_KEY` empty, router key set), Ghost drops the `?key=` query and sends the router key as a Bearer header instead.

Resolution helpers live in `internal/llm/router.go` (`RouterBaseURL`, `RouterAPIKey`) and the per-provider files. The router env keys are on the global devtools-secrets allowlist (`internal/control/ghost_process_env.go`), so they can be set from the dashboard Config → LLM tab.

> Caveat: a deduced Gemini model id must exist as a logical model in the router's YAML, or the router returns a vendor 4xx.

---

## Provider Implementations

### Gemini

- **API:** `generativelanguage.googleapis.com/v1beta`
- **Auth:** `GOOGLE_API_KEY` query parameter
- **System prompt:** Sent as `systemInstruction` (separate from conversation)
- **Tool format:** `functionDeclarations` with JSON Schema parameters
- **Special handling:** `RawModelTurn` preserves Gemini's native response format for faithful replay (e.g. thought signatures in thinking models)

### OpenAI

- **API:** `api.openai.com/v1/chat/completions`
- **Auth:** `Authorization: Bearer $OPENAI_API_KEY`
- **System prompt:** `role: system` message
- **Tool format:** `tools` array with `type: "function"`
- **Streaming:** SSE with `delta.content` and `delta.tool_calls`

### Anthropic

- **API:** `api.anthropic.com/v1/messages`
- **Auth:** `x-api-key` header, `anthropic-version: 2023-06-01`
- **System prompt:** Separate `system` field (not in messages array)
- **Tool format:** `name`, `description`, `input_schema`
- **Content format:** Block array — `type: "text"` and `type: "tool_use"`
- **Default max_tokens:** 4096 if not specified

### Differences Abstracted Away

Each provider has its own wire format for messages, tools, and responses. The provider implementations handle all translation:

- System messages → provider-specific system prompt mechanism
- `types.ToolSpec` → provider-specific tool declaration format
- Provider-specific response → `types.ChatResponse` with unified `Content`, `ToolCalls`, `Usage`
- Streaming → `chan ChatChunk` regardless of underlying SSE format

The agent loop sees only `ChatRequest` → `ChatResponse`. It never touches HTTP, JSON, or provider-specific types.

---

## Tracing Integration

Every provider is wrapped by `TracedProvider` at registration. It creates an OpenTelemetry span around each `Chat` / `StreamChat` call with attributes following the GenAI semantic conventions. This is invisible to the agent — zero behavioral changes, only spans. When `OTEL_EXPORTER_OTLP_ENDPOINT` is unset, the tracer is a no-op.

See [observability.md](observability.md) for the full tracing architecture, span attributes, and Langfuse integration.

---

## Token Usage Tracking

Each `ChatResponse` includes `Usage` (input + output token counts). The control plane aggregates this in a `usage.Tracker` — per-agent and per-model token consumption, queryable via `syscall.resource.usage`.

Token tracking is separate from tracing. Tracing exports to Langfuse for visualization; the tracker keeps in-process counters for agent self-awareness and system monitoring.

---

## Adding a New Provider

1. Implement the `Provider` interface (`Name`, `Chat`, `StreamChat`).
2. Handle message format translation (system prompt, tools, content blocks).
3. Return `ChatResponse` with unified `Content`, `ToolCalls`, `Usage`.
4. Register with `TracedProvider` wrapper in the control plane.

The agent loop, tool system, memory, and channels all stay unchanged.

---

## Files

| File | Role |
|------|------|
| `internal/llm/provider.go` | `Provider` interface, `Registry` |
| `internal/llm/gemini.go` | Gemini provider |
| `internal/llm/openai.go` | OpenAI provider |
| `internal/llm/anthropic.go` | Anthropic provider |
| `internal/llm/tracing.go` | `TracedProvider` (OTel wrapper) |
| `pkg/types/types.go` | `ChatRequest`, `ChatResponse`, `ChatChunk`, `Usage` |
| `internal/usage/` | Token usage tracker |
