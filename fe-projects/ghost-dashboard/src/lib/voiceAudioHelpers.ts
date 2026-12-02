/**
 * Same-origin base URLs for Silero VAD (`@ricky0123/vad-web` ONNX) and ONNX Runtime WASM.
 * Files are produced by `npm run sync-vad-assets` under `.vad-assets/` (served / copied by `vite-plugin-vad-assets`, not `public/`).
 * Voice segmentation stays on the client; a server-side VAD would typically sit next to GIS Ghost,
 * not in llm-router, unless you introduce a dedicated voice gateway product-wide.
 */
export function sileroVadSameOriginPaths(): {
  baseAssetPath: string;
  onnxWASMBasePath: string;
} {
  const base = import.meta.env.BASE_URL || "/";
  const root = base.endsWith("/") ? base : `${base}/`;
  return {
    baseAssetPath: `${root}vad-web/`,
    onnxWASMBasePath: `${root}onnxruntime-web/`,
  };
}

/**
 * Map a float32 PCM frame to a 0..1 level for simple UI metering.
 * Scaled so normal speech moves the meter without maxing out constantly.
 */
export function pcmFrameToLevel(frame: Float32Array): number {
  if (frame.length === 0) return 0;
  let sum = 0;
  for (let i = 0; i < frame.length; i++) {
    const s = frame[i];
    sum += s * s;
  }
  const rms = Math.sqrt(sum / frame.length);
  return Math.min(1, rms * 10);
}

export function buildMicStreamOptions(
  deviceId: string | undefined,
): MediaStreamConstraints {
  const audio: MediaTrackConstraints = {
    channelCount: 1,
    echoCancellation: true,
    autoGainControl: true,
    noiseSuppression: true,
  };
  if (deviceId && deviceId !== "default") {
    audio.deviceId = { exact: deviceId };
  }
  return { audio };
}
