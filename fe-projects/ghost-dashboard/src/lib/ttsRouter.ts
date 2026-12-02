/**
 * OpenAI-compatible TTS discovery via Ghost `/api/tts/*` proxies.
 */

import { apiFetch } from "../api/client";

export type ModelsListRow = {
  id: string;
  inbound_client_apis?: { id: string }[];
  /** Router GET /v1/models — true when primary TTS hop is OpenAI passthrough (streaming body supported). */
  speech_streaming?: boolean;
};

export type SpeechVoiceRow = {
  id: string;
  name: string;
  description?: string;
};

export function parseModelsListRows(j: unknown): ModelsListRow[] {
  const raw =
    j && typeof j === "object" && !Array.isArray(j)
      ? ((j as { data?: unknown[]; models?: unknown[] }).data ??
        (j as { data?: unknown[]; models?: unknown[] }).models ??
        [])
      : Array.isArray(j)
        ? j
        : [];
  if (!Array.isArray(raw)) return [];
  const out: ModelsListRow[] = [];
  for (const row of raw) {
    if (!row || typeof row !== "object" || !("id" in row)) continue;
    const idRaw = (row as { id: unknown }).id;
    if (typeof idRaw !== "string" || !idRaw.trim()) continue;
    const apisRaw = (row as { inbound_client_apis?: unknown })
      .inbound_client_apis;
    const apis: { id: string }[] = [];
    if (Array.isArray(apisRaw)) {
      for (const a of apisRaw) {
        if (!a || typeof a !== "object" || !("id" in a)) continue;
        const aid = (a as { id: unknown }).id;
        if (typeof aid === "string" && aid.trim())
          apis.push({ id: aid.trim() });
      }
    }
    const ssRaw = (row as { speech_streaming?: unknown }).speech_streaming;
    const speech_streaming = ssRaw === true;
    out.push({ id: idRaw.trim(), inbound_client_apis: apis, speech_streaming });
  }
  return out;
}

/** Logical models that advertise POST /v1/audio/speech on the LLM router. */
export function ttsModelIdsFromRows(rows: ModelsListRow[]): string[] {
  const ids = rows
    .filter((r) =>
      (r.inbound_client_apis ?? []).some((a) => a.id === "openai_audio_speech"),
    )
    .map((r) => r.id);
  return [...new Set(ids)].sort((a, b) => a.localeCompare(b));
}

/** Whether the router catalog marks this model for streamed TTS (`speech_streaming`), or has TTS APIs if the field is absent (older routers). */
export function modelSupportsSpeechStreaming(
  rows: ModelsListRow[],
  modelId: string,
): boolean {
  const id = modelId.trim();
  if (!id) return false;
  const row = rows.find((r) => r.id === id);
  if (!row) return false;
  if (row.speech_streaming === true) return true;
  if (row.speech_streaming === false) return false;
  return (row.inbound_client_apis ?? []).some(
    (a) => a.id === "openai_audio_speech",
  );
}

function parseSpeechVoicesResponse(j: unknown): SpeechVoiceRow[] {
  const data =
    j && typeof j === "object" && "data" in j
      ? (j as { data: unknown }).data
      : undefined;
  if (!Array.isArray(data)) return [];
  const out: SpeechVoiceRow[] = [];
  for (const row of data) {
    if (!row || typeof row !== "object" || !("id" in row)) continue;
    const idRaw = (row as { id: unknown }).id;
    const id = typeof idRaw === "string" ? idRaw.trim() : "";
    if (!id) continue;
    const nameRaw = (row as { name?: unknown }).name;
    const descRaw = (row as { description?: unknown }).description;
    out.push({
      id,
      name: typeof nameRaw === "string" ? nameRaw : "",
      description: typeof descRaw === "string" ? descRaw : undefined,
    });
  }
  return out;
}

export async function fetchTtsModels(): Promise<{
  rows: ModelsListRow[];
  error: string | null;
}> {
  try {
    const res = await apiFetch("/api/tts/models", { method: "GET" });
    const text = await res.text();
    if (!res.ok) {
      let msg = text.slice(0, 200);
      try {
        const j = JSON.parse(text) as { error?: string };
        if (typeof j.error === "string") msg = j.error;
      } catch {
        /* ignore */
      }
      return { rows: [], error: msg || `HTTP ${res.status}` };
    }
    try {
      const j: unknown = JSON.parse(text);
      return { rows: parseModelsListRows(j), error: null };
    } catch {
      return { rows: [], error: "Invalid models JSON" };
    }
  } catch (e) {
    return {
      rows: [],
      error: e instanceof Error ? e.message : "Network error",
    };
  }
}

export async function fetchTtsVoices(
  modelId: string,
): Promise<{ voices: SpeechVoiceRow[]; error: string | null }> {
  const mid = modelId.trim();
  if (!mid) return { voices: [], error: null };
  try {
    const q = new URLSearchParams({ model: mid });
    const res = await apiFetch(`/api/tts/voices?${q}`, { method: "GET" });
    const text = await res.text();
    if (!res.ok) {
      return {
        voices: [],
        error: `Voices: HTTP ${res.status} ${text.slice(0, 160)}`.trim(),
      };
    }
    try {
      const j: unknown = JSON.parse(text);
      return { voices: parseSpeechVoicesResponse(j), error: null };
    } catch {
      return { voices: [], error: "Voices: invalid JSON" };
    }
  } catch (e) {
    return {
      voices: [],
      error: e instanceof Error ? e.message : "Network error",
    };
  }
}

export type SpeechBody = {
  model: string;
  input: string;
  voice: string;
  response_format?: "mp3" | "opus" | "aac" | "flac" | "wav" | "pcm";
};

/** POST /api/tts/speech — returns audio blob or error message. */
export async function synthesizeSpeech(
  body: SpeechBody,
): Promise<{ blob: Blob; mime: string } | { error: string }> {
  try {
    const res = await apiFetch("/api/tts/speech", {
      method: "POST",
      body: JSON.stringify(body),
      signal:
        typeof AbortSignal !== "undefined" &&
        typeof AbortSignal.timeout === "function"
          ? AbortSignal.timeout(120_000)
          : undefined,
    });
    if (!res.ok) {
      const text = await res.text();
      let msg = text.slice(0, 400);
      try {
        const j = JSON.parse(text) as { error?: string };
        if (typeof j.error === "string") msg = j.error;
      } catch {
        /* ignore */
      }
      return { error: msg || `HTTP ${res.status}` };
    }
    const mime = res.headers.get("Content-Type") || "audio/mpeg";
    const blob = await res.blob();
    return { blob, mime };
  } catch (e) {
    return { error: e instanceof Error ? e.message : "synthesis failed" };
  }
}
