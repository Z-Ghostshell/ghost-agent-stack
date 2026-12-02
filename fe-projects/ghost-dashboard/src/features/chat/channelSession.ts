import { buildChannelWsUrl, getHttpBaseForWs } from "./wsUrl";

export interface ChannelMessage {
  id: string;
  channel: string;
  sender_id: string;
  sender_name: string;
  content: string;
  timestamp: string;
}

export type ChannelWsStatus =
  "connecting" | "connected" | "reconnecting" | "error" | "closed";

export interface ChannelSnapshot {
  messages: ChannelMessage[];
  status: ChannelWsStatus;
  error: string | null;
}

const RECONNECT_DELAY_MS = 2000;
const MAX_RECONNECT_ATTEMPTS = 5;
const RECOVERY_POLL_MS = 15_000;
const MAX_MESSAGES = 500;

const EMPTY_SNAPSHOT: ChannelSnapshot = Object.freeze({
  messages: [],
  status: "connecting" as ChannelWsStatus,
  error: null,
});

class ChannelSession {
  private ws: WebSocket | null = null;
  private _messages: ChannelMessage[] = [];
  private _status: ChannelWsStatus = "connecting";
  private _error: string | null = null;
  private _snapshot: ChannelSnapshot;

  private connectId = 0;
  private reconnectAttempts = 0;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private recoveryTimer: ReturnType<typeof setInterval> | null = null;
  private listeners = new Set<() => void>();
  private _destroyed = false;

  readonly channelName: string;

  constructor(channelName: string) {
    this.channelName = channelName;
    this._snapshot = { messages: [], status: "connecting", error: null };
    this.connect();
  }

  get snapshot(): ChannelSnapshot {
    return this._snapshot;
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  clearMessages(): void {
    this.commitMessages([]);
  }

  destroy(): void {
    this._destroyed = true;
    this.connectId++;
    if (this.reconnectTimer) clearTimeout(this.reconnectTimer);
    this.stopRecovery();
    this.closeWs(1000, "destroy");
    this.listeners.clear();
  }

  private notify(): void {
    this.listeners.forEach((l) => l());
  }

  private commitMessages(messages: ChannelMessage[]): void {
    this._messages = messages;
    this._snapshot = { messages, status: this._status, error: this._error };
    this.notify();
  }

  private commitStatus(
    status: ChannelWsStatus,
    error: string | null = this._error,
  ): void {
    if (this._status === status && this._error === error) return;
    this._status = status;
    this._error = error;
    this._snapshot = { messages: this._messages, status, error };
    if (status === "error" || status === "closed") {
      this.startRecovery();
    } else {
      this.stopRecovery();
    }
    this.notify();
  }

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
      this.reconnectAttempts = 0;
      this.connect();
    }, RECOVERY_POLL_MS);
  }

  private stopRecovery(): void {
    if (this.recoveryTimer) {
      clearInterval(this.recoveryTimer);
      this.recoveryTimer = null;
    }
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

  private connect(): void {
    if (this._destroyed) return;
    const myId = ++this.connectId;

    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }

    this.closeWs(1000, "reconnect");
    this.commitStatus(
      this._status === "connected" ? "reconnecting" : "connecting",
      null,
    );

    const base = getHttpBaseForWs();
    const url = buildChannelWsUrl(base, this.channelName);

    const ws = new WebSocket(url);
    this.ws = ws;

    ws.onopen = () => {
      if (this._destroyed || this.ws !== ws) {
        ws.close(1000, "superseded");
        return;
      }
      this.commitStatus("connected", null);
      this.reconnectAttempts = 0;
    };

    ws.onmessage = (event) => {
      if (this._destroyed || this.ws !== ws) return;
      try {
        const msg: ChannelMessage = JSON.parse(event.data);
        const next = [...this._messages, msg];
        this.commitMessages(
          next.length > MAX_MESSAGES ? next.slice(-MAX_MESSAGES) : next,
        );
      } catch {
        // ignore malformed messages
      }
    };

    ws.onclose = (event) => {
      if ((this.ws !== ws && this.ws !== null) || this._destroyed) return;
      if (this.connectId !== myId) return;

      if (
        this.reconnectAttempts < MAX_RECONNECT_ATTEMPTS &&
        event.code !== 1000
      ) {
        const delay = RECONNECT_DELAY_MS * 2 ** this.reconnectAttempts;
        this.reconnectAttempts++;
        this.commitStatus("reconnecting");
        this.reconnectTimer = setTimeout(() => {
          if (!this._destroyed) this.connect();
        }, delay);
      } else {
        this.commitStatus(event.code === 1000 ? "closed" : "error");
      }
    };

    ws.onerror = () => {
      // onclose fires after and handles reconnect
    };
  }
}

/**
 * Manages read-only WebSocket sessions for world shared channels.
 * Each channel gets one ChannelSession that streams ChannelMessage objects.
 */
export class ChannelManager {
  private sessions = new Map<string, ChannelSession>();

  openSession(channelName: string): void {
    if (this.sessions.has(channelName)) return;
    this.sessions.set(channelName, new ChannelSession(channelName));
  }

  closeSession(channelName: string): void {
    const s = this.sessions.get(channelName);
    if (!s) return;
    s.destroy();
    this.sessions.delete(channelName);
  }

  subscribe(channelName: string, listener: () => void): () => void {
    this.openSession(channelName);
    return this.sessions.get(channelName)!.subscribe(listener);
  }

  getSnapshot(channelName: string): ChannelSnapshot {
    return this.sessions.get(channelName)?.snapshot ?? EMPTY_SNAPSHOT;
  }

  clearChannelMessages(channelName: string): void {
    this.sessions.get(channelName)?.clearMessages();
  }

  destroy(): void {
    this.sessions.forEach((s) => s.destroy());
    this.sessions.clear();
  }
}
