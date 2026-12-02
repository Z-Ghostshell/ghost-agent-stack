import { apiFetch } from "../../api/client";
import type {
  ActivityStep,
  ChatMessage,
  ChatStatus,
  ImagePart,
  AudioPart,
  RepoContext,
  SessionSnapshot,
} from "./types";
import { buildAgentWsUrl, getHttpBaseForWs } from "./wsUrl";

export type { ChatStatus, SessionSnapshot } from "./types";

// ── Constants ─────────────────────────────────────────────────────────────────

const TOKEN_REFRESH_BUFFER_MS = 5 * 60 * 1000;
const RECONNECT_DELAY_MS = 2000;
const MAX_WS_RECONNECT_ATTEMPTS = 5; // budget for unexpected WS close events
const MAX_TOKEN_RETRY_ATTEMPTS = 3; // budget for token endpoint failures
const MAX_HISTORY = 100;
const RECOVERY_POLL_MS = 15_000; // auto-retry from error/closed every 15s

/**
 * Stable sentinel returned by ChatManager.getSnapshot when a session doesn't
 * exist yet. Module-level constant ensures the same reference is always
 * returned, preventing useSyncExternalStore from detecting a spurious change.
 */
const EMPTY_SNAPSHOT: SessionSnapshot = Object.freeze({
  messages: [],
  status: "connecting" as ChatStatus,
  error: null,
  awaitingResponse: false,
});

// ── localStorage helpers (pure functions, no React) ───────────────────────────

function storageKey(agentId: string): string {
  return `gis_dashboard_chat:${agentId}`;
}

function isValidMessage(m: unknown): m is ChatMessage {
  return (
    m != null &&
    typeof m === "object" &&
    typeof (m as Record<string, unknown>).id === "string" &&
    typeof (m as Record<string, unknown>).role === "string" &&
    typeof (m as Record<string, unknown>).content === "string" &&
    typeof (m as Record<string, unknown>).timestamp === "string"
  );
}

function loadHistory(agentId: string): ChatMessage[] {
  if (!agentId) return [];
  try {
    const raw = localStorage.getItem(storageKey(agentId));
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const valid = parsed.filter(isValidMessage);
    if (valid.length !== parsed.length) {
      if (valid.length > 0) {
        localStorage.setItem(storageKey(agentId), JSON.stringify(valid));
      } else {
        localStorage.removeItem(storageKey(agentId));
      }
    }
    return valid;
  } catch {
    localStorage.removeItem(storageKey(agentId));
    return [];
  }
}

function saveHistory(agentId: string, messages: ChatMessage[]): void {
  if (!agentId) return;
  const completed = messages.filter(
    (m) => !m.isStreaming && m.type !== "activity",
  );
  const trimmed = completed.slice(-MAX_HISTORY).map((msg) => {
    const { images, ...rest } = msg;
    void images;
    return rest;
  });
  try {
    if (trimmed.length === 0) {
      localStorage.removeItem(storageKey(agentId));
    } else {
      localStorage.setItem(storageKey(agentId), JSON.stringify(trimmed));
    }
  } catch {
    // QuotaExceededError — silently ignore
  }
}

// ── GitS envelope ──────────────────────────────────────────────────────────────

interface GitSEnvelope {
  agent_id: string;
  message: {
    role: string;
    content: string;
    timestamp: string;
    tool_name?: string;
  };
  done: boolean;
  type?: string;
}

// ── Tool label mapping ───────────────────────────────────────────────────────

const TOOL_LABELS: Record<string, string> = {
  "devtools.cursor-agent": "Generating code",
  "devtools.claude-agent": "Generating code",
  "devtools.repo-git": "Managing repository",
  "syscall.knowledge.read": "Reading knowledge",
  "syscall.knowledge.write": "Updating knowledge",
  "syscall.knowledge.create": "Creating knowledge",
  "syscall.skill.activate": "Loading skill",
  "syscall.task.get": "Loading task",
  "syscall.task.updateself": "Updating task",
  "syscall.task.createself": "Creating task",
  "syscall.task.list": "Listing tasks",
  "tool.cli": "Running command",
  "workspace.read": "Reading file",
  "workspace.write": "Writing file",
  "tool.google_search": "Searching the web",
  "tool.web_search": "Searching the web",
  "tool.web_read": "Reading page",
  "tool.browser": "Browsing",
  "tool.fetch": "Fetching URL",
  "tool.python": "Running Python",
};

const HIDDEN_ACTIVITY_TOOLS = new Set([
  "channel.send",
  "channel.handoff",
  "channel.file_attach",
]);

function toolLabel(toolName: string): string {
  if (TOOL_LABELS[toolName]) return TOOL_LABELS[toolName];
  if (toolName.startsWith("syscall.task.")) return "Processing task";
  if (toolName.startsWith("syscall.knowledge.")) return "Accessing knowledge";
  return toolName;
}

// ── AgentSession ──────────────────────────────────────────────────────────────

/**
 * Manages a single WebSocket session for one agent.
 * Lives entirely outside the React tree so it survives ChatPanel mount/unmount.
 * React components subscribe via subscribe/snapshot (useSyncExternalStore API).
 */
class AgentSession {
  private ws: WebSocket | null = null;
  private _messages: ChatMessage[];
  private _status: ChatStatus = "connecting";
  private _error: string | null = null;
  private _snapshot: SessionSnapshot;

  private connectId = 0;
  private wsReconnectAttempts = 0; // counts unexpected WS close events
  private tokenRetryAttempts = 0; // counts token endpoint failures
  private refreshTimer: ReturnType<typeof setTimeout> | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private recoveryTimer: ReturnType<typeof setInterval> | null = null;
  private streamingId: string | null = null;
  private activityId: string | null = null;
  // Explicitly false on construction — loading history must never trigger
  // the "awaiting response" indicator, even if the last saved message was
  // from the user (e.g. after logout/login or page refresh).
  private _awaitingResponse = false;
  private _needsGreeting = false;
  private listeners = new Set<() => void>();
  private _destroyed = false;
  private onAssistantFinal:
    ((payload: { messageId: string; text: string }) => void) | null = null;

  readonly agentId: string;

  constructor(agentId: string) {
    this.agentId = agentId;
    this._messages = loadHistory(agentId);
    this._needsGreeting = this._messages.length === 0;
    this._snapshot = {
      messages: this._messages,
      status: this._status,
      error: this._error,
      awaitingResponse: false,
    };
    this.connect();
  }

  // ── Public interface ───────────────────────────────────────────────────────

  /** Stable snapshot reference — only replaced when state actually changes. */
  get snapshot(): SessionSnapshot {
    return this._snapshot;
  }

  /**
   * Register a change listener.
   * Returns an unsubscribe function (compatible with useSyncExternalStore).
   */
  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  /**
   * Optional: invoked once when an assistant message finishes (streaming or single-shot).
   * Used for voice output; not called for greetings or channel messages.
   */
  setOnAssistantFinal(
    fn: ((payload: { messageId: string; text: string }) => void) | null,
  ): void {
    this.onAssistantFinal = fn;
  }

  private emitAssistantFinal(messageId: string, text: string): void {
    const t = text.trim();
    if (!t || !this.onAssistantFinal) return;
    try {
      this.onAssistantFinal({ messageId, text: t });
    } catch (e) {
      this.log("warn", "onAssistantFinal callback error", e);
    }
  }

  send(
    content: string,
    images?: ImagePart[],
    repoContext?: RepoContext | null,
    audio?: AudioPart[],
  ): void {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) {
      this.log(
        "warn",
        `send: ws not open (state=${this.ws?.readyState ?? "null"})`,
      );
      return;
    }
    const hasAudio = Boolean(audio?.length);
    const displayContent =
      hasAudio && !content.trim() ? "Voice message" : content;
    const msg: ChatMessage = {
      id: crypto.randomUUID(),
      role: "user",
      content: displayContent,
      timestamp: new Date().toISOString(),
      images: images?.length ? images : undefined,
      ...(hasAudio ? { isVoice: true } : {}),
    };
    this._awaitingResponse = true;
    this.commitMessages([...this._messages, msg]);
    const wire: Record<string, unknown> = { content };
    if (images?.length) wire.images = images;
    if (audio?.length) wire.audio = audio;
    if (repoContext?.name?.trim()) wire.repo_context = repoContext;
    this.ws.send(JSON.stringify(wire));
  }

  requestGreeting(): void {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) {
      this.log(
        "warn",
        `requestGreeting: ws not open (state=${this.ws?.readyState ?? "null"})`,
      );
      return;
    }
    this.ws.send(JSON.stringify({ type: "greeting" }));
    this.log("log", "requestGreeting: sent greeting request");
  }

  clearMessages(): void {
    this._awaitingResponse = false;
    this.commitMessages([]);
  }

  destroy(): void {
    this._destroyed = true;
    this.connectId++;
    this.onAssistantFinal = null;
    if (this.refreshTimer) clearTimeout(this.refreshTimer);
    if (this.reconnectTimer) clearTimeout(this.reconnectTimer);
    this.stopRecovery();
    this.closeWs(1000, "destroy");
    this.listeners.clear();
  }

  /**
   * When the user opens chat for this agent again (e.g. navigates back to /chat,
   * or useChat subscribes after unmount), reconnect if the socket is gone or not
   * open. Skips while the initial connect() is still in its HTTP token phase
   * (status `connecting`, no WebSocket yet) to avoid racing the constructor.
   */
  refreshConnectionIfNeeded(): void {
    if (this._destroyed) return;
    const ws = this.ws;
    if (ws && ws.readyState === WebSocket.OPEN) return;
    if (ws && ws.readyState === WebSocket.CONNECTING) return;
    if (!ws && this._status === "connecting") return;
    this.log(
      "log",
      "refreshConnectionIfNeeded: forcing reconnect (stale or dead socket)",
    );
    this.wsReconnectAttempts = 0;
    this.tokenRetryAttempts = 0;
    void this.connect();
  }

  // ── Private helpers ────────────────────────────────────────────────────────

  private log(
    level: "log" | "warn" | "error",
    msg: string,
    ...args: unknown[]
  ): void {
    console[level](`[ChatManager:${this.agentId}] ${msg}`, ...args);
  }

  private notify(): void {
    this.listeners.forEach((l) => l());
  }

  /** Start a periodic recovery timer that resets budgets and reconnects. */
  private startRecovery(): void {
    if (this.recoveryTimer) return;
    this.recoveryTimer = setInterval(() => {
      if (this._destroyed) {
        this.stopRecovery();
        return;
      }
      if (this._status !== "error" && this._status !== "closed") {
        this.stopRecovery();
        return;
      }
      this.log("log", "recovery timer: retrying connection");
      this.wsReconnectAttempts = 0;
      this.tokenRetryAttempts = 0;
      this.connect();
    }, RECOVERY_POLL_MS);
  }

  private stopRecovery(): void {
    if (this.recoveryTimer) {
      clearInterval(this.recoveryTimer);
      this.recoveryTimer = null;
    }
  }

  /**
   * Update messages, persist to localStorage, and notify subscribers.
   * Always persists — saveHistory filters out in-progress streaming messages
   * so only completed messages (including any new user messages) are stored.
   * This ensures a user message sent while a reply is streaming is not lost
   * on page reload.
   */
  private commitMessages(messages: ChatMessage[]): void {
    this._messages = messages;
    this._snapshot = {
      messages,
      status: this._status,
      error: this._error,
      awaitingResponse: this._awaitingResponse,
    };
    saveHistory(this.agentId, messages);
    this.notify();
  }

  /**
   * Update connection status / error and notify subscribers.
   * Does NOT write localStorage (messages unchanged).
   * Skips snapshot creation and notification if nothing actually changed.
   */
  private commitStatus(
    status: ChatStatus,
    error: string | null = this._error,
  ): void {
    if (this._status === status && this._error === error) return;
    this._status = status;
    this._error = error;
    this._snapshot = {
      messages: this._messages,
      status,
      error,
      awaitingResponse: this._awaitingResponse,
    };
    if (status === "error" || status === "closed") {
      this.startRecovery();
    } else {
      this.stopRecovery();
    }
    this.notify();
  }

  private finalizeActivity(): void {
    if (!this.activityId) return;
    const actId = this.activityId;
    this.activityId = null;
    this._messages = this._messages.map((m) =>
      m.id === actId ? { ...m, isActive: false } : m,
    );
  }

  private closeWs(code = 1000, reason = "reconnect"): void {
    const ws = this.ws;
    if (!ws) return;
    this.ws = null;
    ws.onopen = null;
    ws.onmessage = null;
    ws.onerror = null;
    ws.onclose = null;
    if (
      ws.readyState === WebSocket.OPEN ||
      ws.readyState === WebSocket.CONNECTING
    ) {
      ws.close(code, reason);
    }
  }

  private async connect(): Promise<void> {
    if (this._destroyed) return;
    const myId = ++this.connectId;
    this.log("log", `connect() started (id=${myId})`);

    // Cancel any pending timer-based reconnect so it doesn't race with this call.
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }

    this.closeWs(1000, "reconnect");
    this.commitStatus(
      this._status === "connected" ? "reconnecting" : "connecting",
      null,
    );

    const { data: tokenData, error: tokenError } = await this.fetchToken();

    if (!tokenData) {
      this.log("error", `connect(id=${myId}) fetchToken failed: ${tokenError}`);
      if (
        !this._destroyed &&
        this.connectId === myId &&
        this.tokenRetryAttempts < MAX_TOKEN_RETRY_ATTEMPTS
      ) {
        const delay = RECONNECT_DELAY_MS * 2 ** this.tokenRetryAttempts;
        this.log(
          "warn",
          `fetchToken retry ${this.tokenRetryAttempts + 1}/${MAX_TOKEN_RETRY_ATTEMPTS} in ${delay}ms`,
        );
        this.tokenRetryAttempts++;
        this.reconnectTimer = setTimeout(() => {
          if (!this._destroyed) this.connect();
        }, delay);
        // Keep current "connecting"/"reconnecting" status — don't flash "error"
        // while a retry is already scheduled.
      } else if (!this._destroyed && this.connectId === myId) {
        // All retries exhausted — show a permanent error.
        this.commitStatus("error", tokenError);
      }
      return;
    }
    if (this.connectId !== myId || this._destroyed) {
      this.log(
        "warn",
        `connect(id=${myId}) superseded (current=${this.connectId}), discarding token`,
      );
      return;
    }

    this.log(
      "log",
      `connect(id=${myId}) got token, ws_url=${tokenData.ws_url}`,
    );

    if (this.refreshTimer) clearTimeout(this.refreshTimer);
    const refreshIn = tokenData.ttl_seconds * 1000 - TOKEN_REFRESH_BUFFER_MS;
    if (tokenData.ttl_seconds > 0 && refreshIn > 0) {
      this.refreshTimer = setTimeout(() => {
        if (!this._destroyed) {
          this.log("log", "token refresh timer fired, reconnecting");
          this.ws?.close(1000, "token refresh");
        }
      }, refreshIn);
    }

    const ws = new WebSocket(tokenData.ws_url);
    this.ws = ws;
    this.log(
      "log",
      `connect(id=${myId}) WebSocket created, state=${ws.readyState}`,
    );

    ws.onopen = () => {
      if (this._destroyed || this.ws !== ws) {
        ws.close(1000, "superseded");
        return;
      }
      this.log("log", "onopen: connected ✓");
      this.commitStatus("connected", null);
      this.wsReconnectAttempts = 0;
      this.tokenRetryAttempts = 0;

      if (this._needsGreeting) {
        this._needsGreeting = false;
        ws.send(JSON.stringify({ type: "greeting" }));
        this.log("log", "onopen: sent greeting request");
      }
    };

    ws.onmessage = (event) => {
      if (this._destroyed || this.ws !== ws) return;
      try {
        const envelope: GitSEnvelope = JSON.parse(event.data);
        const { message: msg, done, type } = envelope;
        this.log(
          "log",
          `onmessage: role=${msg.role} done=${done} type=${type ?? ""} tool=${msg.tool_name ?? ""} len=${msg.content.length}`,
        );

        // ── Voice transcript → replace the "Voice message" placeholder ──
        // Reuses the engine's internal STT result (no extra LLM/ASR call);
        // arrives before the assistant reply, so we swap the just-committed
        // placeholder bubble in place and keep the mic marker.
        if (type === "transcript") {
          const text = msg.content?.trim();
          if (text) {
            for (let i = this._messages.length - 1; i >= 0; i--) {
              const m = this._messages[i];
              if (m.role === "user" && m.isVoice) {
                this.commitMessages(
                  this._messages.map((x) =>
                    x.id === m.id ? { ...x, content: text } : x,
                  ),
                );
                break;
              }
            }
          }
          return;
        }

        // ── Tool messages → activity bubble ─────────────────────────────
        if (msg.role === "tool") {
          const tn = msg.tool_name || "unknown";
          if (HIDDEN_ACTIVITY_TOOLS.has(tn)) return;

          const step: ActivityStep = {
            toolName: tn,
            label: toolLabel(tn),
            timestamp: msg.timestamp || new Date().toISOString(),
          };

          if (this.activityId) {
            this.commitMessages(
              this._messages.map((m) =>
                m.id === this.activityId
                  ? {
                      ...m,
                      activitySteps: [...(m.activitySteps || []), step],
                    }
                  : m,
              ),
            );
          } else {
            this._awaitingResponse = false;
            const id = crypto.randomUUID();
            this.activityId = id;
            this.commitMessages([
              ...this._messages,
              {
                id,
                role: "assistant",
                type: "activity" as const,
                content: "",
                timestamp: step.timestamp,
                activitySteps: [step],
                isActive: true,
              },
            ]);
          }
          return;
        }

        // ── Activity progress (from tool streaming, e.g. cursor-agent) ──
        if (type === "activity" && msg.content) {
          const step: ActivityStep = {
            toolName: "progress",
            label: msg.content,
            timestamp: msg.timestamp || new Date().toISOString(),
          };

          if (this.activityId) {
            this.commitMessages(
              this._messages.map((m) =>
                m.id === this.activityId
                  ? {
                      ...m,
                      activitySteps: [...(m.activitySteps || []), step],
                    }
                  : m,
              ),
            );
          } else {
            this._awaitingResponse = false;
            const id = crypto.randomUUID();
            this.activityId = id;
            this.commitMessages([
              ...this._messages,
              {
                id,
                role: "assistant",
                type: "activity" as const,
                content: "",
                timestamp: step.timestamp,
                activitySteps: [step],
                isActive: true,
              },
            ]);
          }
          return;
        }

        // ── Greeting (first-contact response from greeting.md) ──────────
        if (type === "greeting" && msg.content) {
          this.commitMessages([
            ...this._messages,
            {
              id: crypto.randomUUID(),
              role: "assistant",
              type: "greeting" as const,
              content: msg.content,
              timestamp: msg.timestamp || new Date().toISOString(),
            },
          ]);
          return;
        }

        // ── Channel messages (from channel.send) ────────────────────────
        if (type === "channel" && msg.content) {
          this._awaitingResponse = false;
          this.commitMessages([
            ...this._messages,
            {
              id: crypto.randomUUID(),
              role: "assistant",
              type: "channel" as const,
              content: msg.content,
              timestamp: msg.timestamp || new Date().toISOString(),
            },
          ]);
          return;
        }

        // ── Assistant / system text ─────────────────────────────────────
        if (msg.role !== "assistant" && msg.role !== "system") return;

        if (!done) {
          // Streaming chunk
          if (this.streamingId) {
            this.commitMessages(
              this._messages.map((m) =>
                m.id === this.streamingId
                  ? {
                      ...m,
                      content: m.content + msg.content,
                      isStreaming: true,
                    }
                  : m,
              ),
            );
          } else {
            this._awaitingResponse = false;
            const id = crypto.randomUUID();
            this.streamingId = id;
            this.commitMessages([
              ...this._messages,
              {
                id,
                role: "assistant",
                content: msg.content,
                timestamp: msg.timestamp || new Date().toISOString(),
                isStreaming: true,
              },
            ]);
          }
        } else {
          // done=true: finalize activity, finalize stream, or single-shot
          this.finalizeActivity();

          if (this.streamingId) {
            const finalId = this.streamingId;
            this.streamingId = null;
            this._awaitingResponse = false;
            const prev = this._messages.find((m) => m.id === finalId);
            const fullText = (prev?.content ?? "") + (msg.content ?? "");
            this.commitMessages(
              this._messages.map((m) =>
                m.id === finalId
                  ? {
                      ...m,
                      content: fullText,
                      isStreaming: false,
                    }
                  : m,
              ),
            );
            if (msg.role === "assistant" && fullText.trim()) {
              this.emitAssistantFinal(finalId, fullText);
            }
          } else if (msg.content) {
            this._awaitingResponse = false;
            this.log("log", "onmessage: non-streaming complete message");
            const newId = crypto.randomUUID();
            this.commitMessages([
              ...this._messages,
              {
                id: newId,
                role: "assistant",
                content: msg.content,
                timestamp: msg.timestamp || new Date().toISOString(),
                isStreaming: false,
              },
            ]);
            if (msg.role === "assistant") {
              this.emitAssistantFinal(newId, msg.content);
            }
          }
        }
      } catch (err) {
        this.log(
          "error",
          "onmessage: failed to parse envelope",
          err,
          event.data,
        );
      }
    };

    ws.onclose = (event) => {
      this.log(
        event.code === 1000 ? "log" : "warn",
        `onclose: code=${event.code} reason="${event.reason}"`,
      );
      if (this.ws !== ws && this.ws !== null) return; // superseded
      if (this._destroyed) return;

      // Finalize any in-progress activity or streaming message
      this.finalizeActivity();
      if (this.streamingId) {
        const finalId = this.streamingId;
        this.streamingId = null;
        this.commitMessages(
          this._messages.map((m) =>
            m.id === finalId ? { ...m, isStreaming: false } : m,
          ),
        );
      }

      if (event.code === 1000 && event.reason === "token refresh") {
        this.wsReconnectAttempts = 0;
        this.connect();
        return;
      }

      if (
        this.wsReconnectAttempts < MAX_WS_RECONNECT_ATTEMPTS &&
        event.code !== 1000
      ) {
        const delay = RECONNECT_DELAY_MS * 2 ** this.wsReconnectAttempts;
        this.log(
          "warn",
          `onclose: reconnect attempt ${this.wsReconnectAttempts + 1}/${MAX_WS_RECONNECT_ATTEMPTS} in ${delay}ms`,
        );
        this.wsReconnectAttempts++;
        this.commitStatus("reconnecting");
        this.reconnectTimer = setTimeout(() => {
          if (!this._destroyed) this.connect();
        }, delay);
      } else {
        this.commitStatus(event.code === 1000 ? "closed" : "error");
      }
    };

    ws.onerror = () => {
      this.log("error", "onerror: WebSocket error");
      // onclose fires after onerror and handles reconnection
    };
  }

  private async fetchToken(): Promise<{
    data: { ws_url: string; ttl_seconds: number } | null;
    error: string;
  }> {
    const base = getHttpBaseForWs();
    const res = await apiFetch("/api/sessions", {
      method: "POST",
      body: JSON.stringify({ agent_id: this.agentId }),
    });
    if (res.ok) {
      const body = (await res.json()) as {
        token: string;
        ttl_seconds: number;
        agent_id?: string;
      };
      const ws_url = buildAgentWsUrl(base, this.agentId, body.token);
      return {
        data: { ws_url, ttl_seconds: body.ttl_seconds ?? 1800 },
        error: "",
      };
    }
    if (res.status === 503) {
      const ws_url = buildAgentWsUrl(base, this.agentId, null);
      return { data: { ws_url, ttl_seconds: 0 }, error: "" };
    }
    const text = await res.text();
    let parsed: { error?: string } | null = null;
    try {
      parsed = text ? (JSON.parse(text) as { error?: string }) : null;
    } catch {
      parsed = null;
    }
    const msg =
      parsed?.error || text.slice(0, 200) || `${res.status} ${res.statusText}`;
    return { data: null, error: msg };
  }
}

// ── ChatManager ───────────────────────────────────────────────────────────────

/**
 * Top-level singleton that owns all AgentSession instances.
 * Created once inside ChatProvider and lives for the app session.
 */
export class ChatManager {
  private sessions = new Map<string, AgentSession>();

  /**
   * Ensure a session exists for the given agent. Idempotent — safe to call
   * multiple times. Sessions are keyed by agentId.
   */
  openSession(agentId: string): void {
    const existing = this.sessions.get(agentId);
    if (existing) {
      existing.refreshConnectionIfNeeded();
      return;
    }
    this.sessions.set(agentId, new AgentSession(agentId));
  }

  /**
   * Permanently close a session and free its resources.
   * NOT called when ChatPanel closes — sessions stay alive across UI toggling.
   */
  closeSession(agentId: string): void {
    const session = this.sessions.get(agentId);
    if (!session) return;
    session.destroy();
    this.sessions.delete(agentId);
  }

  sendMessage(
    agentId: string,
    content: string,
    images?: ImagePart[],
    repoContext?: RepoContext | null,
    audio?: AudioPart[],
  ): void {
    this.sessions.get(agentId)?.send(content, images, repoContext, audio);
  }

  clearHistory(agentId: string): void {
    this.sessions.get(agentId)?.clearMessages();
  }

  requestGreeting(agentId: string): void {
    this.sessions.get(agentId)?.requestGreeting();
  }

  setOnAssistantFinal(
    agentId: string,
    cb: ((payload: { messageId: string; text: string }) => void) | null,
  ): void {
    this.sessions.get(agentId)?.setOnAssistantFinal(cb);
  }

  /**
   * Subscribe to state changes for an agent.
   * Compatible with the first argument of React's useSyncExternalStore.
   *
   * Implicitly opens a session if one doesn't exist. Safe because React calls
   * subscribe() inside a useEffect, not during render.
   */
  subscribe(agentId: string, listener: () => void): () => void {
    this.openSession(agentId);
    return this.sessions.get(agentId)!.subscribe(listener);
  }

  /**
   * Get a stable snapshot of the current session state.
   * Compatible with the second/third argument of useSyncExternalStore.
   */
  getSnapshot(agentId: string): SessionSnapshot {
    return this.sessions.get(agentId)?.snapshot ?? EMPTY_SNAPSHOT;
  }

  /** Destroy all sessions (called on logout / provider unmount). */
  destroy(): void {
    this.sessions.forEach((s) => s.destroy());
    this.sessions.clear();
  }
}
