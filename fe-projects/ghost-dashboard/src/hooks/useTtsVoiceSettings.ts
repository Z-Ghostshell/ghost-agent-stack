import { useCallback, useEffect, useState } from "react";
import {
  fetchTtsModels,
  fetchTtsVoices,
  ttsModelIdsFromRows,
  type SpeechVoiceRow,
} from "../lib/ttsRouter";

const LS_ENABLED = "gis.chat.tts.enabled";
const LS_MODEL = "gis.chat.tts.model";
const LS_VOICE = "gis.chat.tts.voice";
const LS_FORMAT = "gis.chat.tts.format";
const LS_STREAM = "gis.chat.tts.stream";

type ResponseFormat = "mp3" | "opus" | "wav";

function loadBool(key: string, defaultVal: boolean): boolean {
  try {
    const v = localStorage.getItem(key);
    if (v === null) return defaultVal;
    return v === "1" || v === "true";
  } catch {
    return defaultVal;
  }
}

function loadStr(key: string, defaultVal: string): string {
  try {
    return localStorage.getItem(key) ?? defaultVal;
  } catch {
    return defaultVal;
  }
}

export function useTtsVoiceSettings() {
  const [enabled, setEnabledState] = useState(false);
  const [modelId, setModelIdState] = useState("");
  const [voiceId, setVoiceIdState] = useState("");
  const [responseFormat, setResponseFormatState] =
    useState<ResponseFormat>("mp3");
  const [streamEnabled, setStreamEnabledState] = useState(true);
  const [modelIds, setModelIds] = useState<string[]>([]);
  const [voices, setVoices] = useState<SpeechVoiceRow[]>([]);
  const [catalogLoading, setCatalogLoading] = useState(false);
  const [voicesLoading, setVoicesLoading] = useState(false);
  const [catalogError, setCatalogError] = useState<string | null>(null);

  useEffect(() => {
    setEnabledState(loadBool(LS_ENABLED, false));
    setModelIdState(loadStr(LS_MODEL, ""));
    setVoiceIdState(loadStr(LS_VOICE, ""));
    const f = loadStr(LS_FORMAT, "mp3");
    if (f === "opus" || f === "wav") setResponseFormatState(f);
    else setResponseFormatState("mp3");
    setStreamEnabledState(loadBool(LS_STREAM, true));
  }, []);

  const setEnabled = useCallback((v: boolean) => {
    setEnabledState(v);
    try {
      localStorage.setItem(LS_ENABLED, v ? "1" : "0");
    } catch {
      /* ignore */
    }
  }, []);

  const setModelId = useCallback((id: string) => {
    setModelIdState(id);
    try {
      localStorage.setItem(LS_MODEL, id);
    } catch {
      /* ignore */
    }
  }, []);

  const setVoiceId = useCallback((id: string) => {
    setVoiceIdState(id);
    try {
      localStorage.setItem(LS_VOICE, id);
    } catch {
      /* ignore */
    }
  }, []);

  const setResponseFormat = useCallback((f: ResponseFormat) => {
    setResponseFormatState(f);
    try {
      localStorage.setItem(LS_FORMAT, f);
    } catch {
      /* ignore */
    }
  }, []);

  const setStreamEnabled = useCallback((v: boolean) => {
    setStreamEnabledState(v);
    try {
      localStorage.setItem(LS_STREAM, v ? "1" : "0");
    } catch {
      /* ignore */
    }
  }, []);

  const refreshModels = useCallback(async () => {
    setCatalogLoading(true);
    setCatalogError(null);
    try {
      const { rows, error } = await fetchTtsModels();
      if (error) {
        setCatalogError(error);
        setModelIds([]);
        return;
      }
      const ids = ttsModelIdsFromRows(rows);
      setModelIds(ids);
      setModelIdState((prev) => {
        const next = prev.trim() && ids.includes(prev) ? prev : (ids[0] ?? "");
        try {
          localStorage.setItem(LS_MODEL, next);
        } catch {
          /* ignore */
        }
        return next;
      });
    } finally {
      setCatalogLoading(false);
    }
  }, []);

  const refreshVoices = useCallback(async () => {
    const mid = modelId.trim();
    if (!mid) {
      setVoices([]);
      return;
    }
    setVoicesLoading(true);
    try {
      const { voices: v, error } = await fetchTtsVoices(mid);
      if (error) {
        setCatalogError(error);
        setVoices([]);
        return;
      }
      setCatalogError(null);
      setVoices(v);
      setVoiceIdState((prev) => {
        const next =
          prev.trim() && v.some((x) => x.id === prev) ? prev : (v[0]?.id ?? "");
        try {
          localStorage.setItem(LS_VOICE, next);
        } catch {
          /* ignore */
        }
        return next;
      });
    } finally {
      setVoicesLoading(false);
    }
  }, [modelId]);

  useEffect(() => {
    void refreshVoices();
  }, [refreshVoices]);

  return {
    enabled,
    setEnabled,
    modelId,
    setModelId,
    voiceId,
    setVoiceId,
    responseFormat,
    setResponseFormat,
    streamEnabled,
    setStreamEnabled,
    modelIds,
    voices,
    catalogLoading,
    voicesLoading,
    catalogError,
    refreshModels,
  };
}
