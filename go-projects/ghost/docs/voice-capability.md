# Voice capability (dashboard)

This document describes **voice input** (microphone, VAD, clips to Ghost) and **voice output** (TTS of assistant replies via the LLM router, proxied by Ghost) in the GIS dashboard chat. The running code in `dashboard/` and `internal/` is authoritative; update this file when behavior changes.

---

## Voice input: goals

- Let the user speak **hands-free** in chat: each **phrase** (speech bounded by silence) becomes one user turn.
- Keep **voice activity detection (VAD)** and segmentation **entirely on the client** so the server does not see a raw mic stream, only discrete clips when the user has already paused speaking.
- Send clips to the agent as **inline multimodal** data on the existing chat WebSocket, same channel as text and images.

Non-goals (current design):

- Server-side streaming ASR or continuous mic upload.
- Storing raw audio in the browser message history (only a text label is kept locally).

---

## Voice input: user experience

1. The user opens **Voice mode** from the chat composer (microphone control). A **modal** collects microphone permission, enumerates `audioinput` devices, and lets them pick a device or refresh the list after granting access.
2. On **Start listening**, the app loads `@ricky0123/vad-web` dynamically, constructs **MicVAD** with Silero **v5** ONNX, and starts the detector. The modal closes; the composer shows a **level meter** driven from VAD frame callbacks.
3. While listening, **each time the VAD decides a speech segment has ended** (user paused), the segment PCM is encoded to **WAV (16-bit mono)** and sent as a chat message with **empty text** and an `audio` payload. The local transcript line shows **“Voice message”** when there is no accompanying text.
4. **Stop voice mode** tears down the VAD, stops tracks, and clears metering.

Interaction rules encoded in the UI:

- Voice is disabled while **images are staged** in the composer (same send pipeline; voice and pending images are not combined in one shot from the mic flow).
- **Escape** closes the setup modal unless a start operation is in progress.

---

## Voice input: client architecture

### Stack

| Piece | Role |
|-------|------|
| `navigator.mediaDevices.getUserMedia` | Captures mono audio with echo cancellation, AGC, and noise suppression (`buildMicStreamOptions` in `dashboard/src/lib/voiceAudioHelpers.ts`). |
| `@ricky0123/vad-web` (`MicVAD`) | Loads Silero ONNX via **onnxruntime-web** in the browser; runs the VAD worklet; invokes `onSpeechEnd` with a `Float32Array` of PCM per segment. |
| `encodeFloat32ToWavBase64` (`dashboard/src/lib/voiceWav.ts`) | Converts segment PCM to **WAV** bytes, then standard **base64** for the wire format. |
| `ChatInput` (`dashboard/src/pages/ChatPage.tsx`) | Owns modal state, device selection, VAD lifecycle, metering, and calls `onSend('', undefined, [audioPart])` per segment. |
| `chatManager.send` (`dashboard/src/features/chat/chatManager.ts`) | Appends a local `ChatMessage` (with `isVoice: true` when audio is present), then sends JSON over the WebSocket with optional `images`, `audio`, and `repo_context`. |

### Asset URLs (same origin)

Silero ONNX, the VAD worklet bundle, and ONNX Runtime WASM **must be served from the same origin** as the app (ORT loads worker code with `import()`, which does not work for arbitrary CDN layouts the same way). Paths are derived from `import.meta.env.BASE_URL`:

- `…/vad-web/` — Silero ONNX + `vad.worklet.bundle.min.js`
- `…/onnxruntime-web/` — ORT `.mjs` + `.wasm` bundles

`sileroVadSameOriginPaths()` in `voiceAudioHelpers.ts` returns `baseAssetPath` and `onnxWASMBasePath` for `MicVAD.new({ ... })`.

### Why not Vite `public/`?

ORT loads `.mjs` via **dynamic `import()`**. Vite treats files under `public/` as static copy-only assets and **does not rewrite** those imports for the dev graph, which breaks ORT’s loading model. The project therefore:

1. Runs **`npm run sync-vad-assets`** (`dashboard/scripts/sync-vad-assets.mjs`), which copies VAD + ORT files from `node_modules` into **`.vad-assets/`** (gitignored build input).
2. Uses **`vite-plugin-vad-assets.ts`**: dev server middleware serves `.vad-assets/` under `/vad-web/` and `/onnxruntime-web/`; **`closeBundle`** copies them into `dist/` for production.

`dev`, `build`, and `preview` scripts run `sync-vad-assets` first so local and CI builds always have assets before Vite runs.

---

## Voice input: segment → message mapping

- **Trigger:** `MicVAD` `onSpeechEnd(audio: Float32Array)`.
- **Encoding:** WAV mono **16 kHz** PCM16, base64 body, `mime_type: "audio/wav"`.
- **Send:** `onSend('', undefined, [{ data: b64, mime_type: 'audio/wav' }])` — one WebSocket message per finished phrase.

The VAD library determines segment boundaries; the dashboard does not implement custom endpointing beyond that.

---

## Voice input: wire protocol (chat WebSocket)

Inbound JSON from the dashboard (non-greeting) includes:

| Field | Type | Notes |
|-------|------|--------|
| `content` | string | May be empty for pure-audio turns. |
| `images` | optional array | Same shape as multimodal images. |
| `audio` | optional array | `{ "data": "<base64>", "mime_type": "<mime>" }` — see `AudioPart` in `pkg/types/types.go`. |
| `repo_context` | optional object | Optional workspace hint; same as text chat. |

Server-side handling (`internal/api/websocket.go`):

- **`sanitizeAudio`**: caps count and size, allowlists MIME types. Current limits (code): up to **5** clips per message; **10 MiB** max base64 length per clip; MIME allowlist includes `audio/wav` and several other common types.
- Empty **content** with **no** images and **no** audio still triggers the “empty message” branch (e.g. greeting fallback); audio or images satisfy `hasMedia` so the message is forwarded.

---

## Voice input: Ghost agent and LLM providers

- The user `types.Message` carries **`Audio` []AudioPart** alongside text and images.
- **`AgentConfig.AudioDisabled`**: when true, audio parts are not passed to the model; the user content is augmented with a short notice instead (`internal/agent/agent.go`).
- **Gemini** maps each `AudioPart` to `inlineData` with the same base64 and MIME type (`internal/llm/gemini.go`).
- **Anthropic and OpenAI** do not accept inline audio on the chat API (`ErrAudioUnsupported` in `internal/llm/errors.go`). When the agent’s effective provider is not Gemini, Ghost **transcribes voice clips server-side** before the LLM call (`internal/llm/stt.go`, wired from `internal/agent/agent.go`): each clip is sent to **`POST {GIS_TTS_ROUTER_BASE_URL}/v1/audio/transcriptions`** with the same **`GIS_TTS_ROUTER_API_KEY`** used for TTS. Model defaults to **`gpt-4o-mini-transcribe`**; override with **`GIS_STT_MODEL`**. The user turn is forwarded as **text only** (no `Audio` on the chat request). If the router is unset or STT fails, the agent sees a short failure notice instead of crashing the activation.

Telemetry / task descriptions use **`[voice input]`** prefixes without embedding raw audio in spans (`taskDescriptionForTelemetry` in `agent.go`).

---

## Voice input: local message history

- `ChatMessage.isVoice` marks rows that were sent with audio (`types.ts`).
- The UI stores **display text** (e.g. “Voice message”) and does **not** persist base64 audio in `localStorage` history for replay. Audio exists only in flight to the server for that turn.

---

## Voice output (TTS): goals

- Let the user hear **spoken assistant replies** after each completed assistant turn, without replacing or removing text in the thread.
- Use the **multi-model (LLM) router** OpenAI-compatible surface: `GET /v1/models`, `GET /v1/audio/voices`, `POST /v1/audio/speech`.
- Keep **router credentials off the browser bundle**: the dashboard talks **same-origin** to Ghost; Ghost proxies to the router with a server-held API key.

Non-goals (current design):

- **Streaming TTS** synchronized with token streaming (only final assistant text is synthesized).
- **World channel** tab parity (agent chat only for now).

---

## Voice output (TTS): architecture

```mermaid
flowchart LR
  subgraph browser [Dashboard]
    UI[ChatThread + ChatInput]
    Audio[HTMLAudioElement]
  end
  subgraph ghost [Ghost HTTP API]
    Proxy["/api/tts/models\n/api/tts/voices\n/api/tts/speech"]
  end
  subgraph router [LLM router]
    RGET["GET /v1/models\nGET /v1/audio/voices"]
    RPOST["POST /v1/audio/speech"]
  end
  UI -->|"apiFetch + X-Admin-Key"| Proxy
  Proxy -->|"Bearer GIS_TTS_ROUTER_API_KEY"| RGET
  Proxy --> RPOST
  UI --> Audio
```

Why **not** browser → router directly:

- Router **inbound API keys** must not ship in `VITE_*` client bundles.
- **CORS** and operational alignment favor one Ghost proxy path.

---

## Voice output (TTS): Ghost API

| Method | Path | Upstream |
|--------|------|----------|
| GET | `/api/tts/models` | `GET {base}/v1/models` |
| GET | `/api/tts/voices?model=…` | `GET {base}/v1/audio/voices?model=…` |
| POST | `/api/tts/speech` | `POST {base}/v1/audio/speech` |

Implementation: `internal/api/tts_proxy.go`. Authorization to the router is **`Authorization: Bearer`** using **`GIS_TTS_ROUTER_API_KEY`**. The proxy reads **`os.Getenv` on each request** so updates from devtools secrets apply without restarting Ghost.

**POST `/api/tts/speech`** streams the upstream response body to the client (**`io.Copy`**, with **`Flusher`** when available) so the dashboard can play chunked TTS when the router returns a streaming audio body. A 64 MiB cap per request limits bytes read from the upstream body.

If **`GIS_TTS_ROUTER_BASE_URL`** or **`GIS_TTS_ROUTER_API_KEY`** is unset, TTS routes return **503** with a JSON error body.

**Process env allowlist:** `GIS_TTS_ROUTER_BASE_URL` and `GIS_TTS_ROUTER_API_KEY` are in `ghostProcessEnvAllowlist` (`internal/control/ghost_process_env.go`). Global devtools secrets with those keys are merged into the Ghost process environment on startup and on **`POST /api/secrets`** (same mechanism as LLM provider keys).

---

## Voice output (TTS): dashboard UX

1. **Speaker control** sits **next to** the microphone in `ChatInput` (`ChatPage.tsx`). It opens a **Voice output** modal (model, voice, audio format, **Stream audio** checkbox, enable checkbox).
2. **Refresh catalog** loads TTS-capable models from `/api/tts/models`. The client filters model rows whose `inbound_client_apis` includes **`openai_audio_speech`** (`dashboard/src/lib/ttsRouter.ts`). Router **`GET /v1/models`** includes **`speech_streaming`** on rows that expose TTS (streaming is available for those models).
3. **Voices** load from `/api/tts/voices?model=<logical_model_id>` when the model changes.
4. Settings persist in **`localStorage`** under keys prefixed with `gis.chat.tts.` (`useTtsVoiceSettings.ts`), including **`gis.chat.tts.stream`** (default **on**): user preference for streaming playback.
5. When **Speak assistant replies** is enabled and model + voice are set, **`ChatThread`** registers **`setOnAssistantFinal`**. On each **completed** assistant message, the UI calls **`textForTts`**, then **`playTtsSpeech`** (`dashboard/src/lib/ttsPlaySpeech.ts`, aligned with **llm-router-gw** `speechStreamPlayer`): streaming uses PCM / MediaSource when enabled; otherwise **`synthesizeSpeech`** buffers the full clip and plays via **`Audio`**.
6. **Deduping:** a ref-backed set seeds from existing assistant message IDs so **history restored from `localStorage` is not re-spoken** on load.

Greetings and typed assistant messages with `type` set (e.g. channel) are out of scope for the callback path; normal assistant bubbles trigger speech.

---

## Voice output (TTS): chat manager hook

- **`AgentSession`** invokes an optional callback when `done=true` completes an **assistant** turn (`setOnAssistantFinal` / `emitAssistantFinal` in `dashboard/src/features/chat/chatManager.ts`).
- **`useChat`** exposes **`setOnAssistantFinal`** (`ChatContext.tsx`).
- Only **`ChatThread`** wires playback; channel sessions do not yet.

---

## Voice output (TTS): configuration (dashboard Config)

The **Config** page includes a **Multi-model config** tab (`ConfigPage.tsx`) with placeholders and save flow aligned with **LLM Provider**:

- **`GIS_TTS_ROUTER_BASE_URL`** — router origin (no `/v1` suffix).
- **`GIS_TTS_ROUTER_API_KEY`** — inbound router key.

Values are stored as **global devtools secrets** (requires PostgreSQL and **GIS admin API key** for `/api/secrets`, same as other config tabs).

---

## Operational checklist

### Voice input

1. **Dependencies:** `@ricky0123/vad-web`, `onnxruntime-web` (see `dashboard/package.json`).
2. **Before dev or build:** `npm run sync-vad-assets` (also invoked by `dev` / `build` / `preview`).
3. **Deploy:** Ensure built `dist/` includes `vad-web/` and `onnxruntime-web/` (handled by the Vite plugin’s `closeBundle`).
4. **Agent:** Use a **Gemini**-capable model configuration for true multimodal voice; otherwise expect audio to be disabled or unsupported depending on config and provider.

### Voice output (TTS)

1. Set **`GIS_TTS_ROUTER_BASE_URL`** and **`GIS_TTS_ROUTER_API_KEY`** on Ghost (compose/env) **or** via **Config → Multi-model config** (global secrets + allowlist).
2. **Base URL:** use **`https://`** (TLS). For example **`https://llm-router.example.com`** (no `/v1` path; trailing slash optional). Saving **`http://`** will fail or behave badly against TLS endpoints.
3. **Where it runs:** the hostname must resolve and be reachable **from the Ghost container** (not only from your laptop). After saving secrets in the dashboard, Ghost applies allowlisted keys to its process environment on that instance (restart may be needed if you run multiple replicas so each picks up DB-backed overlay).
4. Ensure the dashboard can reach **`GET/POST /api/tts/*`** (same auth as other `/api` calls: **`X-Admin-Key`** when `GIS_ADMIN_API_KEY` is set).
5. In chat, open **Voice output**, refresh catalog, pick model/voice, enable **Speak assistant replies**.

**If `/api/tts/models` returns 503 `tts router not configured`:** Ghost’s process still has an empty **`GIS_TTS_ROUTER_BASE_URL`** or **`GIS_TTS_ROUTER_API_KEY`** (verify spelling of secret keys, redeploy a Ghost build that includes those keys on the allowlist, or set both vars in compose).

---

## Possible extensions (not implemented)

### Voice input

- **Server-side VAD or ASR** next to Ghost for clients that cannot run ORT (thin clients, mobile WebViews with limits).
- **Audit retention** of raw audio alongside STT text (today only the transcript reaches the LLM).
- **Combining** staged images with a voice segment in one user message (would require product rules and UI changes).

### Voice output

- **World channels** tab: reuse `setOnAssistantFinal` pattern with `ChannelManager` when product requires it.
- **Streaming TTS** aligned with assistant token streaming.
- **Interrupt / pause** current playback when a new reply arrives.
