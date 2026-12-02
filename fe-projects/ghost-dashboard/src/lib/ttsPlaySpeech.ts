/**
 * Play TTS from Ghost `/api/tts/speech` — streaming (Web Audio / MSE) or buffered blob.
 * Patterns aligned with llm-router-gw AudioPage + speechStreamPlayer.
 */

import { apiFetch } from "../api/client";
import {
  attachSpeechLivePlayback,
  OPENAI_TTS_PCM_SAMPLE_RATE_HZ,
  pcm16MonoLeToWavBlob,
  PcmLivePlayer,
  wantsPcmLivePlayback,
  type SpeechLivePlayback,
} from "./speechStreamPlayer";
import { synthesizeSpeech, type SpeechBody } from "./ttsRouter";

function concatUint8Parts(parts: Uint8Array[]): Uint8Array {
  let total = 0;
  for (const p of parts) total += p.byteLength;
  const out = new Uint8Array(total);
  let o = 0;
  for (const p of parts) {
    out.set(p, o);
    o += p.byteLength;
  }
  return out;
}

function speechTimeoutSignal(): AbortSignal | undefined {
  if (
    typeof AbortSignal !== "undefined" &&
    typeof AbortSignal.timeout === "function"
  ) {
    return AbortSignal.timeout(120_000);
  }
  return undefined;
}

function buildJsonPayload(
  body: SpeechBody,
  stream: boolean,
): Record<string, unknown> {
  const o: Record<string, unknown> = {
    model: body.model,
    input: body.input,
    voice: body.voice,
  };
  if (body.response_format) o.response_format = body.response_format;
  if (stream) o.stream = true;
  return o;
}

function waitMediaEndedOrTimeout(
  el: HTMLMediaElement,
  maxMs: number,
): Promise<void> {
  if (el.ended) return Promise.resolve();
  return new Promise((resolve) => {
    const timer = window.setTimeout(() => {
      el.removeEventListener("ended", onEnded);
      el.removeEventListener("error", onErr);
      resolve();
    }, maxMs);
    const done = () => {
      window.clearTimeout(timer);
      el.removeEventListener("ended", onEnded);
      el.removeEventListener("error", onErr);
      resolve();
    };
    const onEnded = () => done();
    const onErr = () => done();
    el.addEventListener("ended", onEnded, { once: true });
    el.addEventListener("error", onErr, { once: true });
  });
}

/**
 * Synthesize and play assistant TTS. When `stream` is true, progressively decode/play when supported.
 */
export async function playTtsSpeech(
  body: SpeechBody,
  stream: boolean,
): Promise<{ error?: string }> {
  if (!stream) {
    const res = await synthesizeSpeech(body);
    if ("error" in res) return { error: res.error };
    const url = URL.createObjectURL(res.blob);
    try {
      const audio = new Audio(url);
      await audio.play().catch(() => {});
      await new Promise<void>((resolve) => {
        audio.onended = () => resolve();
        audio.onerror = () => resolve();
      });
    } finally {
      URL.revokeObjectURL(url);
    }
    return {};
  }

  const payload = buildJsonPayload(body, true);
  let pcmEarly: PcmLivePlayer | null = null;
  if (wantsPcmLivePlayback(payload, "")) {
    pcmEarly = new PcmLivePlayer(OPENAI_TTS_PCM_SAMPLE_RATE_HZ);
    pcmEarly.armFromUserGesture();
  }

  const mseAudioRef: { current: HTMLAudioElement | null } = { current: null };
  const setLiveMseUrl = (url: string | null) => {
    if (!url) {
      mseAudioRef.current?.pause();
      const el = mseAudioRef.current;
      if (el?.parentNode) el.parentNode.removeChild(el);
      mseAudioRef.current = null;
      return;
    }
    let el = mseAudioRef.current;
    if (!el) {
      el = document.createElement("audio");
      el.setAttribute("data-gis-tts-live", "1");
      el.style.display = "none";
      document.body.appendChild(el);
      mseAudioRef.current = el;
    }
    el.src = url;
    void el.play().catch(() => {});
  };

  let live: SpeechLivePlayback | null = null;
  try {
    const res = await apiFetch("/api/tts/speech", {
      method: "POST",
      body: JSON.stringify(payload),
      signal: speechTimeoutSignal(),
    });
    const ct = (res.headers.get("content-type") || "").toLowerCase();
    if (!res.ok) {
      pcmEarly?.dispose();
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
    if (ct.includes("text/event-stream")) {
      pcmEarly?.dispose();
      return {
        error:
          "TTS returned event-stream; use non-streaming mode or adjust upstream.",
      };
    }
    if (!(ct.startsWith("audio/") || ct === "application/octet-stream")) {
      pcmEarly?.dispose();
      const t = await res.text();
      return { error: t.slice(0, 300) || "Unexpected TTS content type" };
    }

    const headerCt = (res.headers.get("content-type") || "").trim();
    const blobType =
      headerCt.startsWith("audio/") || headerCt === "application/octet-stream"
        ? headerCt
        : "audio/mpeg";

    live = await attachSpeechLivePlayback({
      payload,
      contentTypeHeader: headerCt,
      pcmEarly,
      setLiveMseUrl,
    });
    pcmEarly = null;

    if (live.kind === "mse") {
      await new Promise<void>((r) => requestAnimationFrame(() => r()));
    }

    const parts: Uint8Array[] = [];
    const reader = res.body?.getReader();
    if (!reader) {
      const buf = new Uint8Array(await res.arrayBuffer());
      parts.push(buf);
      live.pushDelta(buf);
    } else {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        if (value?.byteLength) {
          parts.push(value);
          live.pushDelta(value);
        }
      }
    }

    await live.finish();

    if (live.kind === "pcm") {
      return {};
    }
    if (live.kind === "mse") {
      const audioEl = mseAudioRef.current;
      if (audioEl && !audioEl.ended) {
        await waitMediaEndedOrTimeout(audioEl, 120_000);
      }
      return {};
    }

    const merged = concatUint8Parts(parts);

    const useWavFinal = wantsPcmLivePlayback(payload, ct);
    const buf = merged.buffer.slice(
      merged.byteOffset,
      merged.byteOffset + merged.byteLength,
    ) as ArrayBuffer;
    const finalBlob = useWavFinal
      ? pcm16MonoLeToWavBlob(merged, OPENAI_TTS_PCM_SAMPLE_RATE_HZ)
      : new Blob([buf], { type: blobType || "audio/mpeg" });

    const url = URL.createObjectURL(finalBlob);
    try {
      const audio = new Audio(url);
      await audio.play().catch(() => {});
      await new Promise<void>((resolve) => {
        audio.onended = () => resolve();
        audio.onerror = () => resolve();
      });
    } finally {
      URL.revokeObjectURL(url);
    }
    return {};
  } catch (e) {
    return { error: e instanceof Error ? e.message : "TTS playback failed" };
  } finally {
    live?.dispose();
    pcmEarly?.dispose();
    const el = mseAudioRef.current;
    if (el?.parentNode) el.parentNode.removeChild(el);
    mseAudioRef.current = null;
  }
}
