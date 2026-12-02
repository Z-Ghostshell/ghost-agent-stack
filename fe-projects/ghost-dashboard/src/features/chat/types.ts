export type ChatStatus =
  "connecting" | "connected" | "reconnecting" | "error" | "closed";

export interface ActivityStep {
  toolName: string;
  label: string;
  timestamp: string;
}

export interface ImagePart {
  data: string; // base64-encoded
  mime_type: string; // e.g. "image/png"
}

/** Inline audio for WebSocket `audio` field (GIS Ghost). */
export interface AudioPart {
  data: string;
  mime_type: string;
}

/** Matches Ghost `repo_context` WebSocket field / Go `types.RepoContext`. */
export interface RepoContext {
  name: string;
  branch?: string;
  path?: string;
}

export interface ChatMessage {
  id: string;
  role: "user" | "assistant";
  content: string;
  timestamp: string;
  isStreaming?: boolean;
  type?: "channel" | "activity" | "greeting";
  activitySteps?: ActivityStep[];
  isActive?: boolean;
  images?: ImagePart[];
  /** User message sent via voice mode (label only in history; no audio bytes stored). */
  isVoice?: boolean;
}

export interface SessionSnapshot {
  messages: ChatMessage[];
  status: ChatStatus;
  error: string | null;
  awaitingResponse: boolean;
}
