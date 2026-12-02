# Observability

Ghost engine ships with built-in LLM observability via **OpenTelemetry** and **Langfuse**. Every agent conversation, LLM call, and tool execution is traced and exported as structured spans.

## Architecture

```
Agent Loop (handleMessage)
  └─ root span: agent.handle <id>
       ├─ child span: llm.chat <model>      ← TracedProvider
       ├─ child span: tool.execute <name>    ← executeToolTraced
       ├─ child span: llm.chat <model>
       ├─ child span: tool.execute <name>
       └─ ...up to 10 iterations
```

Traces are exported over OTLP/HTTP to any compatible backend. The default target is Langfuse, which maps the [GenAI semantic conventions](https://opentelemetry.io/docs/specs/semconv/gen-ai/) to its Trace/Generation/Span data model automatically.

## How It Works

### TracedProvider (`internal/llm/tracing.go`)

A decorator that wraps any `llm.Provider` with OTel spans. Every `Chat()` and `StreamChat()` call emits a span with:

| Attribute | Description |
|---|---|
| `gen_ai.system` | Provider name (openai, anthropic, gemini) |
| `gen_ai.request.model` | Model used for the request |
| `gen_ai.request.temperature` | Temperature setting |
| `gen_ai.request.max_tokens` | Max token limit |
| `gen_ai.usage.input_tokens` | Prompt tokens consumed |
| `gen_ai.usage.output_tokens` | Completion tokens consumed |
| `gen_ai.prompt` | Last user message (truncated to 4KB) |
| `gen_ai.completion` | Model response text (truncated to 4KB) |
| `gen_ai.response.tool_calls` | JSON array of tool names called |
| `langfuse.observation.type` | Set to `generation` for Langfuse mapping |

All three providers (OpenAI, Anthropic, Gemini) are automatically wrapped in `internal/control/control.go` at startup.

### Agent Root Span (`internal/agent/agent.go`)

Each `handleMessage()` invocation creates a root span (`agent.handle <id>`) that groups all child LLM calls and tool executions into a single trace. Attributes include:

| Attribute | Description |
|---|---|
| `langfuse.trace.name` | Agent ID (becomes the trace name in Langfuse) |
| `langfuse.user.id` | Sender / source agent ID |
| `agent.provider` | LLM provider for this agent |
| `agent.model` | LLM model for this agent |
| `langfuse.observation.input` | Incoming user message |
| `langfuse.observation.output` | Final assistant response |

### Tool Execution Spans

Each tool call within the Think-Act-Observe loop gets its own child span (`tool.execute <name>`) with:

| Attribute | Description |
|---|---|
| `tool.name` | Tool name |
| `tool.call_id` | LLM-assigned call ID |
| `tool.exit_code` | 0 for success, 1 for error |
| `tool.output` | Result text (truncated to 2KB) |
| `tool.error` | Error message if the tool failed |
| `tool.artifact_count` | Number of file artifacts produced |

### OTel Initialization (`internal/otel/otel.go`)

The `Init()` function configures the global `TracerProvider` with an OTLP/HTTP batch exporter. It is called once at startup in `cmd/ghost/main.go` and flushed on shutdown.

When `OTEL_EXPORTER_OTLP_ENDPOINT` is not set, tracing is completely disabled (noop provider) -- zero overhead.

## Configuration

Three environment variables control observability:

```bash
# Required: OTLP endpoint. Leave unset to disable tracing entirely.
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:3000/api/public/otel

# Required for Langfuse: project API keys (used to build Basic Auth header).
LANGFUSE_PUBLIC_KEY=pk-lf-...
LANGFUSE_SECRET_KEY=sk-lf-...
```

See `.env.example` for the full template.

### Endpoint Options

| Target | Endpoint |
|---|---|
| Self-hosted Langfuse | `http://localhost:3000/api/public/otel` |
| Langfuse Cloud (EU) | `https://cloud.langfuse.com/api/public/otel` |
| Langfuse Cloud (US) | `https://us.cloud.langfuse.com/api/public/otel` |
| Any OTLP backend | Standard OTLP/HTTP endpoint (Jaeger, Grafana Tempo, etc.) |

## Self-Hosting Langfuse

The Langfuse compose file lives alongside the other stack files in `docker/langfuse.yml`. You can run it standalone or together with Ghost:

```bash
# Langfuse only
make langfuse-up

# Ghost + Langfuse together
make up LANGFUSE=1
# or equivalently:
make up-all

# Stop everything
make down
```

This starts the full Langfuse v3 stack:

| Service | Purpose | Port |
|---|---|---|
| `langfuse-web` | UI + API + OTel ingestion | 3000 |
| `langfuse-worker` | Async event processing | 3030 (internal) |
| `langfuse-postgres` | Transactional database | 5432 (localhost) |
| `langfuse-clickhouse` | Trace/observation storage | 8123 (localhost) |
| `langfuse-redis` | Queue and cache | 6379 (localhost) |
| `langfuse-minio` | Blob storage (S3-compatible) | 9090 |

### First-Time Setup

1. Start the stack: `make langfuse-up`
2. Open `http://localhost:3000` and create an account
3. Create a project and copy the API keys
4. Add to your `.env`:
   ```
   OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:3000/api/public/otel
   LANGFUSE_PUBLIC_KEY=pk-lf-...
   LANGFUSE_SECRET_KEY=sk-lf-...
   ```
5. Start Ghost -- traces appear in the Langfuse dashboard

### Auto-Seeded Project

To skip manual project creation, set `LANGFUSE_INIT_*` environment variables before first boot. See `docker/langfuse.yml` for the full list.

## What You See in the Dashboard

- **Per-agent traces**: Every conversation shows the full Think-Act-Observe chain as a tree of spans
- **Generation details**: Model, token counts, latency, and cost per LLM call
- **Tool execution spans**: Which tools were called, how long they took, and what they returned
- **Token usage analytics**: Aggregated by agent, model, and time period
- **Cost tracking**: Automatic cost calculation based on model pricing
- **Session grouping**: Group traces by Slack channel, WebSocket session, or custom session ID

## Files

| File | Role |
|---|---|
| `internal/otel/otel.go` | OTel `TracerProvider` initialization and Langfuse auth |
| `internal/llm/tracing.go` | `TracedProvider` wrapper for LLM calls |
| `internal/agent/agent.go` | Root trace span + tool execution spans |
| `internal/control/control.go` | Wires `TracedProvider` around all registered providers |
| `cmd/ghost/main.go` | Calls `otel.Init()` at startup, flushes on shutdown |
| `docker/langfuse.yml` | Self-hosted Langfuse v3 stack |
| `.env.example` | Environment variable template |
