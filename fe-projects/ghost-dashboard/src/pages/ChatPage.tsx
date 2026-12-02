import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ClipboardEvent,
  type KeyboardEvent,
} from "react";
import { createPortal } from "react-dom";
import { useSearchParams } from "react-router-dom";
import {
  Check,
  ChevronDown,
  ChevronRight,
  Hash,
  ImagePlus,
  Loader2,
  MessageSquare,
  MessagesSquare,
  Mic,
  Send,
  Users,
  Volume2,
  Wifi,
  X,
} from "lucide-react";
import { api } from "../api/client";
import { ghostPaths, unwrapAgentsList } from "../api/ghostPaths";
import { useChat, useChannel } from "../features/chat/ChatContext";
import type {
  ChatMessage,
  ChatStatus,
  ImagePart,
  RepoContext,
  AudioPart,
} from "../features/chat/types";
import { RepoSidebar } from "../features/repos/RepoSidebar";
import { agentHasGithubRepoTool } from "../features/repos/repoApi";
import type { ChannelMessage } from "../features/chat/channelSession";
import { SearchableAgentSelect } from "../components/SearchableAgentSelect";
import { gits } from "../theme/gitsUi";
import { useTabParam } from "../hooks/useTabParam";
import { useTtsVoiceSettings } from "../hooks/useTtsVoiceSettings";
import {
  buildMicStreamOptions,
  pcmFrameToLevel,
  sileroVadSameOriginPaths,
} from "../lib/voiceAudioHelpers";
import { playTtsSpeech } from "../lib/ttsPlaySpeech";
import type { SpeechVoiceRow } from "../lib/ttsRouter";
import { textForTts } from "../lib/textForTts";

// ── Shared types ────────────────────────────────────────────────────────────

interface AgentRow {
  id: string;
  name?: string;
  status?: string;
}

interface ChannelInfo {
  name: string;
  creator_id: string;
  members: string[];
}

type ChatTab = "agents" | "channels";

const LAST_AGENT_CHAT_KEY = "gis.chat.lastAgent";
const LAST_WORLD_CHANNEL_KEY = "gis.chat.lastWorldChannel";

/** Deterministic palette so each channel sender keeps the same bubble colors. */
const SPEAKER_STYLES = [
  {
    ring: "ring-fuchsia-500/30",
    border: "border-fuchsia-500/45",
    bubble:
      "bg-gradient-to-br from-fuchsia-950/50 via-slate-950/80 to-slate-950/95",
    name: "text-fuchsia-200",
    avatar: "border-fuchsia-500/55 bg-fuchsia-950/55 text-fuchsia-100",
  },
  {
    ring: "ring-cyan-500/30",
    border: "border-cyan-500/45",
    bubble:
      "bg-gradient-to-br from-cyan-950/50 via-slate-950/80 to-slate-950/95",
    name: "text-cyan-200",
    avatar: "border-cyan-500/55 bg-cyan-950/55 text-cyan-100",
  },
  {
    ring: "ring-violet-500/30",
    border: "border-violet-500/45",
    bubble:
      "bg-gradient-to-br from-violet-950/50 via-slate-950/80 to-slate-950/95",
    name: "text-violet-200",
    avatar: "border-violet-500/55 bg-violet-950/55 text-violet-100",
  },
  {
    ring: "ring-amber-500/30",
    border: "border-amber-500/45",
    bubble:
      "bg-gradient-to-br from-amber-950/45 via-slate-950/80 to-slate-950/95",
    name: "text-amber-200",
    avatar: "border-amber-500/55 bg-amber-950/55 text-amber-100",
  },
  {
    ring: "ring-emerald-500/30",
    border: "border-emerald-500/45",
    bubble:
      "bg-gradient-to-br from-emerald-950/50 via-slate-950/80 to-slate-950/95",
    name: "text-emerald-200",
    avatar: "border-emerald-500/55 bg-emerald-950/55 text-emerald-100",
  },
  {
    ring: "ring-rose-500/30",
    border: "border-rose-500/45",
    bubble:
      "bg-gradient-to-br from-rose-950/50 via-slate-950/80 to-slate-950/95",
    name: "text-rose-200",
    avatar: "border-rose-500/55 bg-rose-950/55 text-rose-100",
  },
  {
    ring: "ring-sky-500/30",
    border: "border-sky-500/45",
    bubble:
      "bg-gradient-to-br from-sky-950/50 via-slate-950/80 to-slate-950/95",
    name: "text-sky-200",
    avatar: "border-sky-500/55 bg-sky-950/55 text-sky-100",
  },
  {
    ring: "ring-orange-500/30",
    border: "border-orange-500/45",
    bubble:
      "bg-gradient-to-br from-orange-950/45 via-slate-950/80 to-slate-950/95",
    name: "text-orange-200",
    avatar: "border-orange-500/55 bg-orange-950/55 text-orange-100",
  },
  {
    ring: "ring-indigo-500/30",
    border: "border-indigo-500/45",
    bubble:
      "bg-gradient-to-br from-indigo-950/50 via-slate-950/80 to-slate-950/95",
    name: "text-indigo-200",
    avatar: "border-indigo-500/55 bg-indigo-950/55 text-indigo-100",
  },
  {
    ring: "ring-lime-500/30",
    border: "border-lime-500/40",
    bubble:
      "bg-gradient-to-br from-lime-950/35 via-slate-950/80 to-slate-950/95",
    name: "text-lime-200",
    avatar: "border-lime-500/50 bg-lime-950/45 text-lime-100",
  },
] as const;

function styleIndexForSender(senderId: string, senderName: string): number {
  const key = senderId.trim() || senderName.trim() || "unknown";
  let h = 0;
  for (let i = 0; i < key.length; i++) h = (h * 31 + key.charCodeAt(i)) >>> 0;
  return h % SPEAKER_STYLES.length;
}

/** Viewport cap for in-panel scroll (agent thread, channel stream, channel list). */
const maxViewportScrollClass = "max-h-[calc(100dvh-26rem)]";
const chatMessageScrollClass = `min-h-0 ${maxViewportScrollClass} flex-1 overflow-y-auto overscroll-y-contain`;

// ── Agent Chat tab components ───────────────────────────────────────────────

function connectionLabel(s: ChatStatus): string | null {
  switch (s) {
    case "connecting":
      return "Connecting...";
    case "reconnecting":
      return "Reconnecting...";
    case "error":
      return "Connection error";
    case "closed":
      return "Disconnected";
    default:
      return null;
  }
}

function ConnectionBanner({
  status,
  error,
}: {
  status: ChatStatus;
  error: string | null;
}) {
  const label = connectionLabel(status);
  if (!label) return null;
  const displayError =
    error &&
    (error === "Failed to fetch" ||
      error.toLowerCase().includes("networkerror"))
      ? "Network issue — retrying…"
      : error;
  return (
    <div className="flex items-center justify-center gap-2 border-b border-amber-500/25 bg-amber-950/40 px-3 py-2 text-xs font-medium text-amber-200/90">
      <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" />
      <span>{displayError || label}</span>
    </div>
  );
}

function ChannelBubble({ message }: { message: ChatMessage }) {
  return (
    <div className="mb-2 flex justify-start">
      <div className="flex max-w-[85%] items-start gap-2">
        <MessageSquare className="mt-1 h-3.5 w-3.5 shrink-0 text-amber-400/75" />
        <div className="rounded-2xl rounded-bl-md border border-amber-500/35 bg-gradient-to-br from-amber-950/35 to-slate-950/90 px-3 py-2 shadow-[inset_0_1px_0_0_rgba(251,191,36,0.08)] ring-1 ring-amber-500/15">
          <p className="whitespace-pre-wrap break-words text-xs leading-relaxed text-amber-50/90">
            {message.content}
          </p>
        </div>
      </div>
    </div>
  );
}

function ActivityBubble({ message }: { message: ChatMessage }) {
  const [expanded, setExpanded] = useState(false);
  const steps = useMemo(
    () => message.activitySteps || [],
    [message.activitySteps],
  );
  const active = message.isActive ?? false;
  const count = steps.length;

  const lastMeaningful = useMemo(() => {
    for (let i = steps.length - 1; i >= 0; i--) {
      const l = steps[i].label;
      if (l && !l.startsWith("✓")) return l;
    }
    return steps[count - 1]?.label || "Working...";
  }, [steps, count]);

  const summary = active
    ? lastMeaningful
    : `${count} step${count !== 1 ? "s" : ""} completed`;

  return (
    <div className="mb-2 flex justify-start">
      <div className="max-w-[90%]">
        <button
          type="button"
          onClick={() => setExpanded((p) => !p)}
          className="flex items-center gap-1.5 py-1 text-xs text-slate-500 transition-colors hover:text-slate-300"
        >
          {active ? (
            <Loader2 className="h-3 w-3 shrink-0 animate-spin text-emerald-400/90" />
          ) : (
            <Check className="h-3 w-3 shrink-0 text-emerald-500/80" />
          )}
          <span className="max-w-[280px] truncate">{summary}</span>
          {expanded ? (
            <ChevronDown className="h-3 w-3 shrink-0" />
          ) : (
            <ChevronRight className="h-3 w-3 shrink-0" />
          )}
        </button>
        {expanded && (
          <div className="ml-1 max-h-48 space-y-0.5 overflow-y-auto border-l border-dashed border-emerald-500/30 pb-1 pl-3">
            {steps.map((step, i) => (
              <div key={i} className="flex items-start gap-2 text-xs">
                {active && i === count - 1 ? (
                  <Loader2 className="mt-0.5 h-2.5 w-2.5 shrink-0 animate-spin text-slate-500" />
                ) : (
                  <Check className="mt-0.5 h-2.5 w-2.5 shrink-0 text-emerald-500/70" />
                )}
                <span className="break-words text-slate-500">{step.label}</span>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

function ResponseBubble({ message }: { message: ChatMessage }) {
  return (
    <div className="mb-2.5 flex justify-start">
      <div className="max-w-[85%] rounded-2xl rounded-bl-md border-2 border-slate-800 bg-gradient-to-br from-slate-950 via-slate-900/95 to-violet-950/25 px-3.5 py-2 text-slate-100 shadow-[inset_0_1px_0_0_rgba(255,255,255,0.06)] ring-1 ring-violet-500/20">
        <p className="whitespace-pre-wrap break-words text-sm leading-relaxed text-slate-100">
          {message.content}
          {message.isStreaming && (
            <span className="ml-0.5 inline-block animate-pulse text-violet-300">
              |
            </span>
          )}
        </p>
      </div>
    </div>
  );
}

function ChatBubble({ message }: { message: ChatMessage }) {
  if (message.role === "user") {
    const images = message.images;
    return (
      <div className="mb-2.5 flex justify-end">
        <div className="max-w-[85%] rounded-2xl rounded-br-md border-2 border-cyan-400/45 bg-gradient-to-br from-cyan-600/30 via-teal-900/40 to-cyan-950/70 px-3.5 py-2 text-slate-100 shadow-[0_0_24px_-8px_rgba(34,211,238,0.35),inset_0_1px_0_0_rgba(255,255,255,0.12)] ring-1 ring-cyan-400/25">
          {images && images.length > 0 && (
            <div className="mb-1.5 flex flex-wrap gap-1.5">
              {images.map((img, i) => (
                <img
                  key={i}
                  src={`data:${img.mime_type};base64,${img.data}`}
                  alt={`Attached ${i + 1}`}
                  className="max-h-48 max-w-[240px] rounded-lg object-contain"
                />
              ))}
            </div>
          )}
          {(message.content || message.isVoice) && (
            <p className="flex items-start gap-2 whitespace-pre-wrap break-words text-sm leading-relaxed">
              {message.isVoice && (
                <Mic
                  className="mt-0.5 h-4 w-4 shrink-0 text-cyan-200/90"
                  aria-hidden
                />
              )}
              <span>{message.content}</span>
            </p>
          )}
        </div>
      </div>
    );
  }

  switch (message.type) {
    case "channel":
      return <ChannelBubble message={message} />;
    case "activity":
      return <ActivityBubble message={message} />;
    case "greeting":
    default:
      return <ResponseBubble message={message} />;
  }
}

function StreamingDots() {
  return (
    <div className="mb-2.5 flex justify-start">
      <div className="rounded-2xl rounded-bl-md border-2 border-slate-800 bg-slate-950/90 px-3.5 py-2.5 ring-1 ring-violet-500/25">
        <div className="flex gap-1">
          <span className="h-1.5 w-1.5 animate-bounce rounded-full bg-violet-400/70 [animation-delay:0ms]" />
          <span className="h-1.5 w-1.5 animate-bounce rounded-full bg-violet-400/70 [animation-delay:150ms]" />
          <span className="h-1.5 w-1.5 animate-bounce rounded-full bg-violet-400/70 [animation-delay:300ms]" />
        </div>
      </div>
    </div>
  );
}

const ACCEPTED_IMAGE_TYPES = [
  "image/png",
  "image/jpeg",
  "image/webp",
  "image/gif",
];
const MAX_PENDING_IMAGES = 5;

function fileToImagePart(file: File): Promise<ImagePart> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const result = reader.result as string;
      const base64 = result.split(",")[1] ?? "";
      resolve({ data: base64, mime_type: file.type || "image/png" });
    };
    reader.onerror = () => reject(new Error("Failed to read file"));
    reader.readAsDataURL(file);
  });
}

const VOICE_HISTOGRAM_BARS = 32;

function VoiceLevelHistogram({
  level,
  variant,
}: {
  level: number;
  variant: "gis" | "plain";
}) {
  const filled = Math.min(
    VOICE_HISTOGRAM_BARS,
    Math.ceil(level * VOICE_HISTOGRAM_BARS),
  );
  const activeBar =
    variant === "gis"
      ? "bg-gradient-to-t from-cyan-500 to-violet-400 shadow-[0_0_6px_rgba(34,211,238,0.35)]"
      : "bg-gradient-to-t from-slate-600 to-slate-400";

  return (
    <div
      className={`mb-2 flex h-10 items-end justify-between gap-px rounded-lg px-1 py-1 ${
        variant === "gis"
          ? "border border-cyan-500/25 bg-slate-950/90"
          : "border border-slate-200 bg-slate-50"
      }`}
      role="meter"
      aria-label="Voice input level"
      aria-valuenow={Math.round(level * 100)}
      aria-valuemin={0}
      aria-valuemax={100}
    >
      {Array.from({ length: VOICE_HISTOGRAM_BARS }, (_, i) => {
        const on = i < filled;
        const hPx = on
          ? 6 + (i / Math.max(1, VOICE_HISTOGRAM_BARS - 1)) * 26
          : 3;
        return (
          <div
            key={i}
            className={`w-[3px] rounded-sm transition-all duration-75 ${
              on
                ? activeBar
                : variant === "gis"
                  ? "bg-slate-800/70"
                  : "bg-slate-200"
            }`}
            style={{ height: `${hPx}px` }}
          />
        );
      })}
    </div>
  );
}

/** Voice output (TTS) — wired from ChatThread (`useTtsVoiceSettings`). */
interface VoiceOutputSettingsProps {
  enabled: boolean;
  setEnabled: (v: boolean) => void;
  modelId: string;
  setModelId: (id: string) => void;
  voiceId: string;
  setVoiceId: (id: string) => void;
  responseFormat: "mp3" | "opus" | "wav";
  setResponseFormat: (f: "mp3" | "opus" | "wav") => void;
  streamEnabled: boolean;
  setStreamEnabled: (v: boolean) => void;
  modelIds: string[];
  voices: SpeechVoiceRow[];
  catalogLoading: boolean;
  voicesLoading: boolean;
  catalogError: string | null;
  refreshModels: () => Promise<void>;
}

function ChatInput({
  onSend,
  disabled,
  voiceOutput,
}: {
  onSend: (content: string, images?: ImagePart[], audio?: AudioPart[]) => void;
  disabled: boolean;
  voiceOutput: VoiceOutputSettingsProps;
}) {
  const [text, setText] = useState("");
  const [pendingImages, setPendingImages] = useState<ImagePart[]>([]);
  const [voiceActive, setVoiceActive] = useState(false);
  const [voiceModalOpen, setVoiceModalOpen] = useState(false);
  const [ttsModalOpen, setTtsModalOpen] = useState(false);
  const [voiceBusy, setVoiceBusy] = useState(false);
  const [voiceError, setVoiceError] = useState<string | null>(null);
  const [micDevices, setMicDevices] = useState<MediaDeviceInfo[]>([]);
  const [selectedMicId, setSelectedMicId] = useState("");
  const [voiceInputLevel, setVoiceInputLevel] = useState(0);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const stopVoiceRef = useRef<(() => Promise<void>) | null>(null);
  const meterThrottleRef = useRef(0);

  const hasSendable = text.trim() || pendingImages.length > 0;

  const stopVoice = useCallback(async () => {
    if (stopVoiceRef.current) {
      await stopVoiceRef.current();
      stopVoiceRef.current = null;
    }
    setVoiceActive(false);
    setVoiceInputLevel(0);
  }, []);

  useEffect(() => {
    return () => {
      void stopVoice();
    };
  }, [stopVoice]);

  useEffect(() => {
    if (!voiceModalOpen) return;
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key === "Escape" && !voiceBusy) setVoiceModalOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [voiceModalOpen, voiceBusy]);

  useEffect(() => {
    if (!ttsModalOpen) return;
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key === "Escape") setTtsModalOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [ttsModalOpen]);

  useEffect(() => {
    if (!voiceModalOpen) return;
    let cancelled = false;
    const refreshMics = async () => {
      try {
        const temp = await navigator.mediaDevices.getUserMedia({ audio: true });
        temp.getTracks().forEach((t) => t.stop());
      } catch {
        /* denied or unavailable — enumerate may still return entries without labels */
      }
      try {
        const all = await navigator.mediaDevices.enumerateDevices();
        if (cancelled) return;
        const inputs = all.filter((d) => d.kind === "audioinput");
        setMicDevices(inputs);
        setSelectedMicId((prev) => {
          if (prev && inputs.some((d) => d.deviceId === prev)) return prev;
          return inputs[0]?.deviceId ?? "";
        });
      } catch {
        if (!cancelled) setMicDevices([]);
      }
    };
    void refreshMics();
    const onDeviceChange = () => void refreshMics();
    navigator.mediaDevices.addEventListener("devicechange", onDeviceChange);
    return () => {
      cancelled = true;
      navigator.mediaDevices.removeEventListener(
        "devicechange",
        onDeviceChange,
      );
    };
  }, [voiceModalOpen]);

  const startVoiceSession = async () => {
    setVoiceBusy(true);
    setVoiceError(null);
    try {
      const { MicVAD } = await import("@ricky0123/vad-web");
      const { encodeFloat32ToWavBase64 } = await import("../lib/voiceWav");
      const deviceId = selectedMicId || undefined;
      const vad = await MicVAD.new({
        ...sileroVadSameOriginPaths(),
        /** Silero VAD v5 ONNX via vad-web; assets from `npm run sync-vad-assets`. */
        model: "v5",
        startOnLoad: false,
        getStream: () =>
          navigator.mediaDevices.getUserMedia(buildMicStreamOptions(deviceId)),
        resumeStream: async () =>
          navigator.mediaDevices.getUserMedia(buildMicStreamOptions(deviceId)),
        pauseStream: async (stream) => {
          stream.getTracks().forEach((track) => track.stop());
        },
        onFrameProcessed: (_probs, frame) => {
          const now = performance.now();
          if (now - meterThrottleRef.current < 45) return;
          meterThrottleRef.current = now;
          setVoiceInputLevel(pcmFrameToLevel(frame));
        },
        onSpeechEnd: (audio: Float32Array) => {
          const b64 = encodeFloat32ToWavBase64(audio, 16000);
          onSend("", undefined, [{ data: b64, mime_type: "audio/wav" }]);
        },
      });
      await vad.start();
      stopVoiceRef.current = async () => {
        await vad.pause();
        await vad.destroy();
      };
      setVoiceActive(true);
      setVoiceModalOpen(false);
    } catch (e) {
      console.error("[ChatInput] voice init failed", e);
      const msg =
        e instanceof Error
          ? e.message
          : typeof e === "string"
            ? e
            : "Could not start voice mode";
      setVoiceError(
        `${msg}. Allow microphone access if prompted. Ensure \`npm run sync-vad-assets\` ran so Silero/ONNX assets exist under the app origin.`,
      );
      setVoiceActive(false);
    } finally {
      setVoiceBusy(false);
    }
  };

  const handleMicClick = () => {
    if (disabled || pendingImages.length > 0) return;
    if (voiceActive) {
      void stopVoice();
      return;
    }
    setVoiceError(null);
    setVoiceModalOpen(true);
  };

  const handleSend = () => {
    if (!hasSendable || disabled) return;
    const trimmed = text.trim();
    const content =
      trimmed ||
      (pendingImages.length > 0 ? "What do you see in this image?" : "");
    onSend(
      content,
      pendingImages.length > 0 ? pendingImages : undefined,
      undefined,
    );
    setText("");
    setPendingImages([]);
    const el = textareaRef.current;
    if (el) el.style.height = "auto";
  };

  const handleKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      handleSend();
    }
  };

  const handleInput = () => {
    const el = textareaRef.current;
    if (el) {
      el.style.height = "auto";
      el.style.height = `${Math.min(el.scrollHeight, 120)}px`;
    }
  };

  const addImageFiles = async (files: FileList | File[]) => {
    const toProcess = Array.from(files).filter((f) =>
      ACCEPTED_IMAGE_TYPES.includes(f.type),
    );
    if (toProcess.length === 0) return;
    const remaining = MAX_PENDING_IMAGES - pendingImages.length;
    if (remaining <= 0) return;
    const batch = toProcess.slice(0, remaining);
    const parts = await Promise.all(batch.map(fileToImagePart));
    setPendingImages((prev) =>
      [...prev, ...parts].slice(0, MAX_PENDING_IMAGES),
    );
  };

  const handlePaste = (e: ClipboardEvent<HTMLTextAreaElement>) => {
    const items = e.clipboardData?.items;
    if (!items) return;
    const imageFiles: File[] = [];
    for (const item of Array.from(items)) {
      if (item.kind === "file" && ACCEPTED_IMAGE_TYPES.includes(item.type)) {
        const f = item.getAsFile();
        if (f) imageFiles.push(f);
      }
    }
    if (imageFiles.length > 0) {
      e.preventDefault();
      void addImageFiles(imageFiles);
    }
  };

  const removeImage = (index: number) => {
    setPendingImages((prev) => prev.filter((_, i) => i !== index));
  };

  /** Mic only gated by connection and staged images — not assistant turn (same WS can queue). */
  const voiceDisabled = disabled || pendingImages.length > 0;

  const ttsModal =
    ttsModalOpen &&
    typeof document !== "undefined" &&
    createPortal(
      <div
        className="fixed inset-0 z-[90] flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm"
        role="presentation"
        onClick={(e) => {
          if (e.target === e.currentTarget) setTtsModalOpen(false);
        }}
      >
        <div
          className={`${gits.card} relative max-w-md border-emerald-500/35 p-6 shadow-2xl`}
          role="dialog"
          aria-modal="true"
          aria-labelledby="tts-modal-title"
          onClick={(e) => e.stopPropagation()}
        >
          <h2
            id="tts-modal-title"
            className="text-lg font-semibold text-slate-100"
          >
            Voice output
          </h2>
          <p className="mt-3 text-sm leading-relaxed text-slate-400">
            Uses the TTS router proxied by Ghost (
            <code className="font-mono text-slate-300">GIS_TTS_ROUTER_*</code>).
            Pick a model and voice.
          </p>
          <label className="mt-4 flex cursor-pointer items-center gap-2 text-sm text-slate-200">
            <input
              type="checkbox"
              checked={voiceOutput.enabled}
              onChange={(e) => voiceOutput.setEnabled(e.target.checked)}
              className="rounded border-slate-600"
            />
            Speak assistant replies when they finish
          </label>
          <div className="mt-4 flex flex-wrap gap-2">
            <button
              type="button"
              className={`${gits.btnGhostSm}`}
              disabled={voiceOutput.catalogLoading}
              onClick={() => void voiceOutput.refreshModels()}
            >
              {voiceOutput.catalogLoading ? (
                <>
                  <Loader2 className="mr-1 inline h-3.5 w-3.5 animate-spin" />
                  Loading models…
                </>
              ) : (
                "Refresh catalog"
              )}
            </button>
          </div>
          <label
            htmlFor="gis-tts-model"
            className="mt-4 block text-xs font-medium text-slate-500"
          >
            TTS model
          </label>
          <select
            id="gis-tts-model"
            value={voiceOutput.modelId}
            onChange={(e) => voiceOutput.setModelId(e.target.value)}
            disabled={voiceOutput.catalogLoading}
            className="mt-1 w-full rounded-lg border border-slate-600/80 bg-slate-900/80 px-3 py-2 text-sm text-slate-100 focus:border-emerald-500/60 focus:outline-none disabled:opacity-50"
          >
            {voiceOutput.modelIds.length === 0 ? (
              <option value="">No TTS models — check Ghost env / router</option>
            ) : (
              voiceOutput.modelIds.map((id) => (
                <option key={id} value={id}>
                  {id}
                </option>
              ))
            )}
          </select>
          <label
            htmlFor="gis-tts-voice"
            className="mt-4 block text-xs font-medium text-slate-500"
          >
            Voice
          </label>
          <select
            id="gis-tts-voice"
            value={voiceOutput.voiceId}
            onChange={(e) => voiceOutput.setVoiceId(e.target.value)}
            disabled={voiceOutput.voicesLoading || !voiceOutput.modelId.trim()}
            className="mt-1 w-full rounded-lg border border-slate-600/80 bg-slate-900/80 px-3 py-2 text-sm text-slate-100 focus:border-emerald-500/60 focus:outline-none disabled:opacity-50"
          >
            {voiceOutput.voices.length === 0 ? (
              <option value="">
                {voiceOutput.voicesLoading
                  ? "Loading…"
                  : "Select a model first"}
              </option>
            ) : (
              voiceOutput.voices.map((v) => (
                <option key={v.id} value={v.id}>
                  {v.name || v.id}
                </option>
              ))
            )}
          </select>
          <label
            htmlFor="gis-tts-format"
            className="mt-4 block text-xs font-medium text-slate-500"
          >
            Audio format
          </label>
          <select
            id="gis-tts-format"
            value={voiceOutput.responseFormat}
            onChange={(e) =>
              voiceOutput.setResponseFormat(
                e.target.value as "mp3" | "opus" | "wav",
              )
            }
            className="mt-1 w-full rounded-lg border border-slate-600/80 bg-slate-900/80 px-3 py-2 text-sm text-slate-100 focus:border-emerald-500/60 focus:outline-none"
          >
            <option value="mp3">mp3</option>
            <option value="opus">opus</option>
            <option value="wav">wav</option>
          </select>
          <label className="mt-4 flex cursor-pointer items-start gap-2 text-sm text-slate-200">
            <input
              type="checkbox"
              checked={voiceOutput.streamEnabled}
              onChange={(e) => voiceOutput.setStreamEnabled(e.target.checked)}
              className="mt-0.5 rounded border-slate-600"
            />
            <span>Stream audio (starts playback sooner)</span>
          </label>
          {voiceOutput.catalogError && (
            <div className="mt-4 rounded-lg border border-amber-500/40 bg-amber-950/40 px-3 py-2 text-sm text-amber-100">
              {voiceOutput.catalogError}
            </div>
          )}
          <div className="mt-6 flex justify-end gap-2">
            <button
              type="button"
              onClick={() => setTtsModalOpen(false)}
              className={gits.btnGhostSm}
            >
              Done
            </button>
          </div>
        </div>
      </div>,
      document.body,
    );

  const voiceModal =
    voiceModalOpen &&
    typeof document !== "undefined" &&
    createPortal(
      <div
        className="fixed inset-0 z-[90] flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm"
        role="presentation"
        onClick={(e) => {
          if (e.target === e.currentTarget && !voiceBusy)
            setVoiceModalOpen(false);
        }}
      >
        <div
          className={`${gits.card} relative max-w-md border-violet-500/35 p-6 shadow-2xl`}
          role="dialog"
          aria-modal="true"
          aria-labelledby="voice-modal-title"
          onClick={(e) => e.stopPropagation()}
        >
          <h2
            id="voice-modal-title"
            className="text-lg font-semibold text-slate-100"
          >
            Voice mode
          </h2>
          <p className="mt-3 text-sm leading-relaxed text-slate-400">
            Uses your microphone with on-device voice activity detection. Each
            spoken phrase is sent to the agent after you pause. First-time setup
            downloads small ML assets from the network (CDN).
          </p>
          <label
            htmlFor="gis-voice-mic"
            className="mt-4 block text-xs font-medium text-slate-500"
          >
            Microphone
          </label>
          <div className="mt-1 flex gap-2">
            <select
              id="gis-voice-mic"
              value={selectedMicId}
              onChange={(e) => setSelectedMicId(e.target.value)}
              disabled={voiceBusy}
              className="min-w-0 flex-1 rounded-lg border border-slate-600/80 bg-slate-900/80 px-3 py-2 text-sm text-slate-100 focus:border-violet-500/60 focus:outline-none disabled:opacity-50"
            >
              {micDevices.length === 0 ? (
                <option value="">Default (grant access to list devices)</option>
              ) : (
                micDevices.map((d) => (
                  <option key={d.deviceId} value={d.deviceId}>
                    {d.label || `Microphone ${d.deviceId.slice(0, 8)}…`}
                  </option>
                ))
              )}
            </select>
            <button
              type="button"
              disabled={voiceBusy}
              onClick={() => {
                void (async () => {
                  try {
                    const temp = await navigator.mediaDevices.getUserMedia({
                      audio: true,
                    });
                    temp.getTracks().forEach((t) => t.stop());
                  } catch {
                    /* ignore */
                  }
                  try {
                    const all = await navigator.mediaDevices.enumerateDevices();
                    const inputs = all.filter((d) => d.kind === "audioinput");
                    setMicDevices(inputs);
                    setSelectedMicId((prev) => {
                      if (prev && inputs.some((d) => d.deviceId === prev))
                        return prev;
                      return inputs[0]?.deviceId ?? "";
                    });
                  } catch {
                    setMicDevices([]);
                  }
                })();
              }}
              className={`${gits.btnGhostSm} shrink-0`}
            >
              Refresh
            </button>
          </div>
          {voiceError && (
            <div className="mt-4 rounded-lg border border-red-500/40 bg-red-950/50 px-3 py-2 text-sm text-red-200">
              {voiceError}
            </div>
          )}
          <div className="mt-6 flex flex-wrap justify-end gap-2">
            <button
              type="button"
              disabled={voiceBusy}
              onClick={() => !voiceBusy && setVoiceModalOpen(false)}
              className={gits.btnGhostSm}
            >
              Cancel
            </button>
            <button
              type="button"
              disabled={voiceBusy}
              onClick={() => void startVoiceSession()}
              className={`${gits.btnGhost} inline-flex items-center gap-2`}
            >
              {voiceBusy ? (
                <>
                  <Loader2 className="h-4 w-4 animate-spin" />
                  Starting…
                </>
              ) : (
                "Start listening"
              )}
            </button>
          </div>
        </div>
      </div>,
      document.body,
    );

  return (
    <>
      <div className="relative z-[5] shrink-0 border-t border-violet-500/20 bg-gradient-to-r from-slate-950/98 via-violet-950/20 to-cyan-950/15 px-3 py-3 shadow-[0_-12px_32px_-16px_rgba(139,92,246,0.12)]">
        {voiceActive && (
          <VoiceLevelHistogram level={voiceInputLevel} variant="gis" />
        )}
        {pendingImages.length > 0 && (
          <div className="mb-2 flex flex-wrap gap-2">
            {pendingImages.map((img, i) => (
              <div key={i} className="group relative">
                <img
                  src={`data:${img.mime_type};base64,${img.data}`}
                  alt={`Upload ${i + 1}`}
                  className="h-16 w-16 rounded-lg border border-cyan-500/30 object-cover"
                />
                <button
                  type="button"
                  onClick={() => removeImage(i)}
                  className="absolute -right-1.5 -top-1.5 flex h-5 w-5 items-center justify-center rounded-full border border-slate-600 bg-slate-800 text-slate-300 opacity-0 transition-opacity hover:bg-red-900 hover:text-red-200 group-hover:opacity-100"
                >
                  <X className="h-3 w-3" />
                </button>
              </div>
            ))}
          </div>
        )}
        <div className="flex items-end gap-2">
          <input
            ref={fileInputRef}
            type="file"
            accept={ACCEPTED_IMAGE_TYPES.join(",")}
            multiple
            className="hidden"
            onChange={(e) => {
              if (e.target.files) void addImageFiles(e.target.files);
              e.target.value = "";
            }}
          />
          <button
            type="button"
            onClick={() => fileInputRef.current?.click()}
            disabled={disabled || pendingImages.length >= MAX_PENDING_IMAGES}
            title="Attach image"
            className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl border border-cyan-500/25 bg-slate-900/60 text-slate-400 transition-colors hover:border-cyan-500/40 hover:text-cyan-300 disabled:cursor-not-allowed disabled:opacity-40"
          >
            <ImagePlus className="h-4 w-4" />
          </button>
          <button
            type="button"
            onClick={() => handleMicClick()}
            disabled={voiceDisabled}
            title={voiceActive ? "Stop voice mode" : "Voice mode"}
            aria-pressed={voiceActive}
            aria-expanded={voiceModalOpen}
            className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-xl border transition-colors disabled:cursor-not-allowed disabled:opacity-40 ${
              voiceActive
                ? "border-rose-500/45 bg-rose-950/50 text-rose-200 hover:bg-rose-950/70"
                : "border-violet-500/30 bg-slate-900/60 text-slate-400 hover:border-violet-500/45 hover:text-violet-200"
            }`}
          >
            <Mic className="h-4 w-4" />
          </button>
          <button
            type="button"
            onClick={() => {
              setTtsModalOpen(true);
              void voiceOutput.refreshModels();
            }}
            disabled={disabled}
            title="Voice output (TTS)"
            aria-expanded={ttsModalOpen}
            className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-xl border transition-colors disabled:cursor-not-allowed disabled:opacity-40 ${
              voiceOutput.enabled
                ? "border-emerald-500/45 bg-emerald-950/50 text-emerald-200 hover:bg-emerald-950/70"
                : "border-slate-600/50 bg-slate-900/60 text-slate-400 hover:border-emerald-500/35 hover:text-emerald-200"
            }`}
          >
            <Volume2 className="h-4 w-4" />
          </button>
          <textarea
            ref={textareaRef}
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={handleKeyDown}
            onInput={handleInput}
            onPaste={handlePaste}
            placeholder={
              voiceActive
                ? "Listening… tap mic to stop"
                : pendingImages.length > 0
                  ? "Add a message or send with images..."
                  : "Type a message..."
            }
            disabled={disabled}
            rows={1}
            className={`${gits.input} max-h-[120px] min-h-[44px] flex-1 resize-none py-2.5`}
          />
          <button
            type="button"
            onClick={handleSend}
            disabled={disabled || !hasSendable}
            className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl border border-cyan-500/40 bg-cyan-950/60 text-cyan-200 transition-colors hover:border-cyan-400/60 hover:bg-cyan-950/80 disabled:cursor-not-allowed disabled:opacity-40"
          >
            <Send className="h-4 w-4" />
          </button>
        </div>
      </div>
      {ttsModal}
      {voiceModal}
    </>
  );
}

function ChatThread({
  agentId,
  agentLabel,
  repoContext,
}: {
  agentId: string;
  agentLabel: string;
  repoContext?: RepoContext | null;
}) {
  const tts = useTtsVoiceSettings();
  const spokenRef = useRef<Set<string>>(new Set());
  const {
    messages,
    status,
    error,
    awaitingResponse,
    sendMessage,
    clearHistory,
    requestGreeting,
    setOnAssistantFinal,
  } = useChat(agentId);
  const messagesEndRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    spokenRef.current = new Set(
      messages
        .filter((m) => m.role === "assistant" && !m.isStreaming && !m.type)
        .map((m) => m.id),
    );
  }, [agentId, messages]);

  useEffect(() => {
    if (!tts.enabled || !tts.modelId.trim() || !tts.voiceId.trim()) {
      setOnAssistantFinal(null);
      return;
    }

    setOnAssistantFinal(({ messageId, text }) => {
      if (spokenRef.current.has(messageId)) return;
      spokenRef.current.add(messageId);
      void (async () => {
        const plain = textForTts(text);
        if (!plain.trim()) return;
        const out = await playTtsSpeech(
          {
            model: tts.modelId.trim(),
            input: plain,
            voice: tts.voiceId.trim(),
            response_format: tts.responseFormat,
          },
          tts.streamEnabled,
        );
        if (out.error) console.warn("[TTS]", out.error);
      })();
    });
    return () => setOnAssistantFinal(null);
  }, [
    tts.enabled,
    tts.modelId,
    tts.voiceId,
    tts.responseFormat,
    tts.streamEnabled,
    setOnAssistantFinal,
  ]);

  useEffect(() => {
    messagesEndRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [messages]);

  const isConnecting = status === "connecting";
  const isDisabled = status !== "connected";
  const isAwaitingFirstToken = awaitingResponse && status === "connected";

  return (
    <div
      className={`${gits.card} relative flex min-h-0 flex-1 flex-col overflow-hidden border-violet-500/15 bg-slate-950/80 shadow-[0_0_36px_-12px_rgba(139,92,246,0.18),inset_0_1px_0_0_rgba(34,211,238,0.06)]`}
    >
      <div className="pointer-events-none absolute inset-0 z-0 overflow-hidden rounded-[inherit]">
        <div className="absolute -right-16 -top-20 h-56 w-56 rounded-full bg-violet-500/12 blur-3xl" />
        <div className="absolute -bottom-24 -left-12 h-52 w-52 rounded-full bg-cyan-500/10 blur-3xl" />
        <div className="absolute left-1/3 top-1/2 h-32 w-32 -translate-y-1/2 rounded-full bg-fuchsia-500/8 blur-2xl" />
      </div>
      <div className="relative z-[2] flex items-center justify-between gap-2 border-b border-white/10 bg-gradient-to-r from-slate-950/90 via-violet-950/15 to-cyan-950/10 px-4 py-3">
        <div className="min-w-0">
          <h2 className="truncate text-sm font-semibold text-slate-100">
            {agentLabel}
          </h2>
          <p className="font-mono text-[10px] text-slate-500">{agentId}</p>
        </div>
        <div className="flex shrink-0 gap-2">
          <button
            type="button"
            onClick={() => requestGreeting()}
            disabled={status !== "connected"}
            className={gits.btnGhostSm}
          >
            Greeting
          </button>
          <button
            type="button"
            onClick={() => clearHistory()}
            className={gits.btnGhostSm}
          >
            Clear
          </button>
        </div>
      </div>
      <div className="relative z-[1]">
        <ConnectionBanner status={status} error={error} />
      </div>
      <div
        className={`relative z-[2] ${chatMessageScrollClass} bg-slate-950/20 px-3 py-3`}
      >
        {isConnecting && messages.length === 0 ? (
          <div className="flex h-48 flex-col items-center justify-center text-slate-500">
            <Wifi className="mb-2 h-8 w-8 text-cyan-500/40" />
            <p className="text-xs">Connecting…</p>
          </div>
        ) : messages.length === 0 ? (
          <div className="flex h-48 flex-col items-center justify-center text-center text-slate-500">
            <p className="text-sm">Send a message to start.</p>
          </div>
        ) : (
          <>
            {messages.map((m) => (
              <ChatBubble key={m.id} message={m} />
            ))}
            {isAwaitingFirstToken && <StreamingDots />}
            <div ref={messagesEndRef} />
          </>
        )}
      </div>
      {repoContext?.name?.trim() && (
        <div className="relative border-t border-cyan-500/25 bg-gradient-to-r from-slate-950/95 via-cyan-950/25 to-violet-950/20 px-3 py-2 text-center text-xs text-cyan-200/90">
          Working in{" "}
          <span className="font-mono font-medium text-cyan-300">
            {repoContext.name.trim()}
          </span>
          {repoContext.branch?.trim() ? (
            <span className="text-slate-500">
              {" "}
              ({repoContext.branch.trim()})
            </span>
          ) : null}
        </div>
      )}
      <ChatInput
        onSend={(c, img, audio) =>
          sendMessage(
            c,
            img,
            repoContext?.name?.trim() ? repoContext : undefined,
            audio,
          )
        }
        disabled={isDisabled}
        voiceOutput={{
          enabled: tts.enabled,
          setEnabled: tts.setEnabled,
          modelId: tts.modelId,
          setModelId: tts.setModelId,
          voiceId: tts.voiceId,
          setVoiceId: tts.setVoiceId,
          responseFormat: tts.responseFormat,
          setResponseFormat: tts.setResponseFormat,
          streamEnabled: tts.streamEnabled,
          setStreamEnabled: tts.setStreamEnabled,
          modelIds: tts.modelIds,
          voices: tts.voices,
          catalogLoading: tts.catalogLoading,
          voicesLoading: tts.voicesLoading,
          catalogError: tts.catalogError,
          refreshModels: tts.refreshModels,
        }}
      />
    </div>
  );
}

function AgentChatPanel() {
  const [searchParams, setSearchParams] = useSearchParams();
  const agentId = searchParams.get("agent")?.trim() ?? "";
  const [agents, setAgents] = useState<AgentRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [listError, setListError] = useState<string | null>(null);
  const [activeRepo, setActiveRepo] = useState<RepoContext | null>(null);
  const [githubReposUi, setGithubReposUi] = useState(false);

  const loadAgents = useCallback(async () => {
    setLoading(true);
    setListError(null);
    try {
      const res = await api.get<unknown>(ghostPaths.agents());
      if (res.success && res.data !== undefined) {
        const raw = unwrapAgentsList(res.data);
        setAgents(
          raw.map((r) => ({
            id: String(r.id ?? ""),
            name: r.name != null ? String(r.name) : undefined,
            status: r.status != null ? String(r.status) : undefined,
          })),
        );
      } else {
        setListError(res.error || "Failed to load agents");
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    const id = window.setTimeout(() => void loadAgents(), 0);
    return () => window.clearTimeout(id);
  }, [loadAgents]);

  const selectedLabel = useMemo(() => {
    const a = agents.find((x) => x.id === agentId);
    return a?.name || a?.id || agentId;
  }, [agents, agentId]);

  const setAgentParam = (id: string) => {
    if (!id) writeLastAgentChat("");
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (!id) {
          next.delete("agent");
        } else {
          next.set("agent", id);
        }
        return next;
      },
      { replace: true },
    );
  };

  // Persist the chosen agent for when the user returns via /chat with no ?agent=
  // (e.g. sidebar NavLink). Do not clear storage when agentId is empty on first
  // load — that would erase the key before the restoration effect can run.
  useEffect(() => {
    if (agentId) writeLastAgentChat(agentId);
  }, [agentId]);

  useEffect(() => {
    setActiveRepo(null);
    if (!agentId) {
      setGithubReposUi(false);
      return;
    }
    void agentHasGithubRepoTool(agentId).then(setGithubReposUi);
  }, [agentId]);

  useEffect(() => {
    if (loading || listError || agents.length === 0 || agentId) return;
    const stored = readLastAgentChat();
    if (!stored) return;
    if (!agents.some((a) => a.id === stored)) return;
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.set("agent", stored);
        return next;
      },
      { replace: true },
    );
  }, [loading, listError, agents, agentId, setSearchParams]);

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <label className="flex min-w-[200px] flex-1 flex-col gap-1">
          <span className={gits.hudLabel}>Agent</span>
          <SearchableAgentSelect
            value={agentId}
            onChange={(id) => setAgentParam(id)}
            items={agents.map((a) => ({
              id: a.id,
              name: a.name,
              status: a.status,
            }))}
            allowEmpty
            emptyLabel="Select an agent…"
            disabled={loading || !!listError}
            triggerClassName={gits.input}
          />
        </label>
        <button
          type="button"
          onClick={() => void loadAgents()}
          className={`${gits.btnGhost} self-end`}
        >
          Refresh agents
        </button>
      </div>

      {listError && (
        <div className="rounded-lg border border-red-500/30 bg-red-950/40 px-4 py-3 text-sm text-red-200">
          {listError}
        </div>
      )}

      {loading && (
        <div className="flex items-center gap-2 text-slate-400">
          <Loader2 className="h-5 w-5 animate-spin" />
          Loading agents…
        </div>
      )}

      {!loading && !listError && agents.length === 0 && (
        <p className="text-sm text-slate-500">No agents available.</p>
      )}

      {agentId ? (
        <div className="flex min-h-0 flex-1 gap-0">
          <div className="flex min-h-0 min-w-0 flex-1 flex-col">
            <ChatThread
              agentId={agentId}
              agentLabel={selectedLabel}
              repoContext={activeRepo}
            />
          </div>
          {githubReposUi ? (
            <RepoSidebar
              agentId={agentId}
              selected={activeRepo}
              onSelect={setActiveRepo}
            />
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

// ── World Channels tab components ───────────────────────────────────────────

function formatTime(ts: string): string {
  try {
    return new Date(ts).toLocaleTimeString([], {
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
    });
  } catch {
    return ts;
  }
}

function ChannelMessageBubble({ msg }: { msg: ChannelMessage }) {
  const si = styleIndexForSender(msg.sender_id, msg.sender_name);
  const st = SPEAKER_STYLES[si]!;
  const initials = msg.sender_name.trim().slice(0, 2) || "??";
  return (
    <div className="mb-3 flex items-start gap-2.5">
      <div
        className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-full border-2 text-[10px] font-bold uppercase shadow-sm ${st.avatar}`}
        title={msg.sender_id}
      >
        {initials}
      </div>
      <div
        className={`min-w-0 flex-1 rounded-2xl rounded-tl-sm border-2 px-3 py-2.5 shadow-sm ${st.ring} ${st.border} ${st.bubble}`}
      >
        <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
          <span className={`text-xs font-semibold ${st.name}`}>
            {msg.sender_name}
          </span>
          <span className="text-[10px] text-slate-500">
            {formatTime(msg.timestamp)}
          </span>
        </div>
        <p className="mt-1.5 whitespace-pre-wrap break-words text-sm leading-relaxed text-slate-100/95">
          {msg.content}
        </p>
      </div>
    </div>
  );
}

function ChannelStream({ channelName }: { channelName: string }) {
  const { messages, status, error, clearHistory } = useChannel(channelName);
  const bottomRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [messages]);

  const statusLabel = connectionLabel(status);

  return (
    <div
      className={`${gits.card} relative flex min-h-0 flex-1 flex-col overflow-hidden border-emerald-500/15 bg-slate-950/80 shadow-[0_0_36px_-12px_rgba(16,185,129,0.16),inset_0_1px_0_0_rgba(52,211,153,0.06)]`}
    >
      <div className="pointer-events-none absolute inset-0 overflow-hidden rounded-[inherit]">
        <div className="absolute -left-10 -top-16 h-48 w-48 rounded-full bg-emerald-500/10 blur-3xl" />
        <div className="absolute -bottom-20 right-0 h-56 w-56 rounded-full bg-teal-500/10 blur-3xl" />
        <div className="absolute right-1/4 top-1/3 h-28 w-28 rounded-full bg-cyan-500/8 blur-2xl" />
      </div>
      <div className="relative flex items-center justify-between gap-2 border-b border-white/10 bg-gradient-to-r from-slate-950/90 via-emerald-950/15 to-teal-950/10 px-4 py-3">
        <div className="flex min-w-0 items-center gap-2">
          <Hash className="h-4 w-4 shrink-0 text-emerald-400/85" />
          <h2 className="truncate text-sm font-semibold text-slate-100">
            {channelName}
          </h2>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {status === "connected" && (
            <span className="flex items-center gap-1.5 text-[10px] text-emerald-400/70">
              <span className="h-1.5 w-1.5 rounded-full bg-emerald-400/80" />
              Live
            </span>
          )}
          <button
            type="button"
            onClick={() => clearHistory()}
            className={gits.btnGhostSm}
          >
            Clear
          </button>
        </div>
      </div>

      {statusLabel && (
        <div className="flex items-center justify-center gap-2 border-b border-amber-500/25 bg-amber-950/40 px-3 py-2 text-xs font-medium text-amber-200/90">
          <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" />
          <span>{error || statusLabel}</span>
        </div>
      )}

      <div
        className={`relative ${chatMessageScrollClass} bg-slate-950/25 px-4 py-3`}
      >
        {status === "connecting" && messages.length === 0 ? (
          <div className="flex h-48 flex-col items-center justify-center text-slate-500">
            <Wifi className="mb-2 h-8 w-8 text-emerald-500/45" />
            <p className="text-xs">Connecting to channel…</p>
          </div>
        ) : messages.length === 0 ? (
          <div className="flex h-48 flex-col items-center justify-center text-center text-slate-500">
            <MessagesSquare className="mb-2 h-8 w-8 text-emerald-500/35" />
            <p className="text-sm">
              No messages yet. Waiting for agents to chat…
            </p>
          </div>
        ) : (
          <>
            {messages.map((m) => (
              <ChannelMessageBubble key={m.id} msg={m} />
            ))}
            <div ref={bottomRef} />
          </>
        )}
      </div>
    </div>
  );
}

function ChannelCard({
  channel,
  active,
  onSelect,
}: {
  channel: ChannelInfo;
  active: boolean;
  onSelect: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onSelect}
      className={`w-full rounded-lg border px-3 py-2.5 text-left transition-colors ${
        active
          ? "border-cyan-500/40 bg-cyan-950/40 shadow-[0_0_14px_-4px_rgba(34,211,238,0.2)]"
          : "border-cyan-500/15 bg-slate-950/60 hover:border-cyan-500/30 hover:bg-slate-900/50"
      }`}
    >
      <div className="flex items-center gap-2">
        <Hash className="h-3.5 w-3.5 shrink-0 text-cyan-400/60" />
        <span className="truncate text-sm font-medium text-slate-100">
          {channel.name}
        </span>
      </div>
      <div className="mt-1.5 flex items-center gap-1.5 text-[10px] text-slate-500">
        <Users className="h-3 w-3" />
        <span>
          {channel.members.length} member
          {channel.members.length !== 1 ? "s" : ""}
        </span>
      </div>
      {channel.members.length > 0 && (
        <div className="mt-1 flex flex-wrap gap-1">
          {channel.members.slice(0, 6).map((m) => (
            <span
              key={m}
              className="rounded-md border border-slate-700/60 bg-slate-900/50 px-1.5 py-0.5 text-[9px] text-slate-400"
            >
              {m}
            </span>
          ))}
          {channel.members.length > 6 && (
            <span className="rounded-md bg-slate-900/50 px-1.5 py-0.5 text-[9px] text-slate-500">
              +{channel.members.length - 6}
            </span>
          )}
        </div>
      )}
    </button>
  );
}

function readLastAgentChat(): string {
  try {
    return localStorage.getItem(LAST_AGENT_CHAT_KEY)?.trim() ?? "";
  } catch {
    return "";
  }
}

function writeLastAgentChat(id: string): void {
  try {
    if (id) localStorage.setItem(LAST_AGENT_CHAT_KEY, id);
    else localStorage.removeItem(LAST_AGENT_CHAT_KEY);
  } catch {
    /* ignore quota / private mode */
  }
}

function readLastWorldChannel(): string {
  try {
    return localStorage.getItem(LAST_WORLD_CHANNEL_KEY)?.trim() ?? "";
  } catch {
    return "";
  }
}

function writeLastWorldChannel(name: string): void {
  try {
    if (name) localStorage.setItem(LAST_WORLD_CHANNEL_KEY, name);
    else localStorage.removeItem(LAST_WORLD_CHANNEL_KEY);
  } catch {
    /* ignore quota / private mode */
  }
}

function WorldChannelsPanel() {
  const [searchParams, setSearchParams] = useSearchParams();
  const selectedChannel = searchParams.get("channel")?.trim() ?? "";
  const [channels, setChannels] = useState<ChannelInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [listError, setListError] = useState<string | null>(null);

  const loadChannels = useCallback(async () => {
    setLoading(true);
    setListError(null);
    try {
      const res = await api.get<unknown>(ghostPaths.channels());
      if (res.success && res.data !== undefined) {
        const data = Array.isArray(res.data) ? res.data : [];
        setChannels(
          data.map((c: Record<string, unknown>) => ({
            name: String(c.name ?? ""),
            creator_id: String(c.creator_id ?? ""),
            members: Array.isArray(c.members) ? (c.members as string[]) : [],
          })),
        );
      } else {
        setListError(res.error || "Failed to load channels");
      }
    } catch (e) {
      setListError(e instanceof Error ? e.message : "Failed to load channels");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    const id = window.setTimeout(() => void loadChannels(), 0);
    return () => window.clearTimeout(id);
  }, [loadChannels]);

  const setChannelParam = (name: string) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (!name) {
          next.delete("channel");
        } else {
          next.set("channel", name);
        }
        return next;
      },
      { replace: true },
    );
  };

  useEffect(() => {
    writeLastWorldChannel(selectedChannel);
  }, [selectedChannel]);

  useEffect(() => {
    if (loading || listError || channels.length === 0 || selectedChannel)
      return;
    const stored = readLastWorldChannel();
    if (!stored) return;
    if (!channels.some((c) => c.name === stored)) return;
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.set("channel", stored);
        return next;
      },
      { replace: true },
    );
  }, [loading, listError, channels, selectedChannel, setSearchParams]);

  return (
    <div className="flex min-h-0 flex-1 gap-4">
      {/* Channel list sidebar */}
      <div className="flex min-h-0 w-64 shrink-0 flex-col gap-3">
        <div className="flex items-center justify-between">
          <span className={gits.hudLabel}>Channels</span>
          <button
            type="button"
            onClick={() => void loadChannels()}
            className={gits.btnGhostSm}
          >
            Refresh
          </button>
        </div>

        {loading && (
          <div className="flex items-center gap-2 py-4 text-slate-400">
            <Loader2 className="h-4 w-4 animate-spin" />
            <span className="text-xs">Loading…</span>
          </div>
        )}

        {listError && (
          <div className="rounded-lg border border-red-500/30 bg-red-950/40 px-3 py-2 text-xs text-red-200">
            {listError}
          </div>
        )}

        {!loading && !listError && channels.length === 0 && (
          <div className="py-8 text-center text-xs text-slate-500">
            No channels active. Channels are created by agents at runtime.
          </div>
        )}

        <div
          className={`flex flex-col gap-2 overflow-y-auto overscroll-y-contain ${maxViewportScrollClass}`}
        >
          {channels.map((ch) => (
            <ChannelCard
              key={ch.name}
              channel={ch}
              active={selectedChannel === ch.name}
              onSelect={() =>
                setChannelParam(ch.name === selectedChannel ? "" : ch.name)
              }
            />
          ))}
        </div>
      </div>

      {/* Channel stream */}
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        {selectedChannel ? (
          <ChannelStream channelName={selectedChannel} />
        ) : (
          <div
            className={`${gits.card} flex flex-1 flex-col items-center justify-center gap-3 text-slate-500`}
          >
            <MessagesSquare className="h-10 w-10 text-cyan-500/25" />
            <p className="text-sm">
              Select a channel to view the live message stream.
            </p>
          </div>
        )}
      </div>
    </div>
  );
}

// ── Main ChatPage ───────────────────────────────────────────────────────────

const tabs: { key: ChatTab; label: string; icon: typeof MessageSquare }[] = [
  { key: "agents", label: "Agent Chat", icon: MessageSquare },
  { key: "channels", label: "World Channels", icon: Hash },
];

export default function ChatPage() {
  const tabIds = tabs.map((t) => t.key) as readonly ChatTab[];
  const [activeTab, setActiveTab] = useTabParam(tabIds, "agents");

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4">
      <div>
        <h1 className={gits.pageTitle}>Chat</h1>
        <p className={gits.pageSub}>
          {activeTab === "agents"
            ? "WebSocket session with a GitS agent."
            : "Live view of world shared channels."}
        </p>
      </div>

      <div className={gits.tabBar}>
        {tabs.map(({ key, label, icon: Icon }) => (
          <button
            key={key}
            type="button"
            onClick={() => setActiveTab(key)}
            className={`${gits.tabBtn} ${activeTab === key ? gits.tabActive : gits.tabIdle}`}
          >
            <Icon className="h-4 w-4" />
            {label}
          </button>
        ))}
      </div>

      {activeTab === "agents" && <AgentChatPanel />}
      {activeTab === "channels" && <WorldChannelsPanel />}
    </div>
  );
}
