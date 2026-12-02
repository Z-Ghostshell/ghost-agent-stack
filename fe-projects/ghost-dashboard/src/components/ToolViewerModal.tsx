import { useCallback, useEffect, useMemo, useState } from "react";
import {
  X,
  Copy,
  Check,
  ChevronDown,
  ChevronRight,
  Wrench,
  Loader2,
  Braces,
} from "lucide-react";
import { gits } from "../theme/gitsUi";
import type { LlmDebugData, LlmMessage } from "./LlmViewerModal";

interface ToolLeg {
  assistantIndex: number;
  assistant: LlmMessage;
  toolResults: { index: number; message: LlmMessage }[];
}

/** Linear scan: each assistant with tool_calls pairs with following tool messages matched by call_id. */
function toolLegsFromMessages(messages: LlmMessage[]): ToolLeg[] {
  const legs: ToolLeg[] = [];
  let i = 0;
  while (i < messages.length) {
    const m = messages[i];
    if (m.role === "assistant" && m.tool_calls && m.tool_calls.length > 0) {
      const idSet = new Set(
        m.tool_calls
          .map((tc) => tc.id)
          .filter(
            (id): id is string => typeof id === "string" && id.length > 0,
          ),
      );
      const tools: { index: number; message: LlmMessage }[] = [];
      let j = i + 1;
      if (idSet.size > 0) {
        while (j < messages.length) {
          const t = messages[j];
          if (t.role === "tool" && t.call_id && idSet.has(t.call_id)) {
            tools.push({ index: j, message: t });
            j++;
          } else {
            break;
          }
        }
      } else {
        while (j < messages.length && messages[j].role === "tool") {
          tools.push({ index: j, message: messages[j] });
          j++;
        }
      }
      legs.push({ assistantIndex: i, assistant: m, toolResults: tools });
      i = j;
    } else {
      i++;
    }
  }
  return legs;
}

function truncate(s: string, max: number): string {
  if (s.length <= max) return s;
  return s.slice(0, max) + "…";
}

function AssistantLegCard({ leg }: { leg: ToolLeg }) {
  const [expanded, setExpanded] = useState(false);
  const { assistantIndex, assistant: msg } = leg;
  const calls = msg.tool_calls ?? [];
  const summary =
    msg.content?.trim().length > 0
      ? truncate(msg.content.trim(), expanded ? 1_000_000 : 120)
      : "(no text content)";

  return (
    <div className="min-w-0 flex-1 rounded-lg border border-fuchsia-500/30 bg-fuchsia-950/20">
      <button
        type="button"
        onClick={() => setExpanded(!expanded)}
        className="flex w-full items-start gap-2 px-3 py-2.5 text-left transition-colors hover:bg-fuchsia-950/35"
      >
        {expanded ? (
          <ChevronDown className="mt-0.5 h-4 w-4 shrink-0 text-slate-500" />
        ) : (
          <ChevronRight className="mt-0.5 h-4 w-4 shrink-0 text-slate-500" />
        )}
        <div className="min-w-0 flex-1 space-y-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-mono text-[10px] text-slate-500">
              #{assistantIndex}
            </span>
            <span className="rounded border border-fuchsia-500/35 bg-fuchsia-950/50 px-2 py-0.5 text-xs font-medium text-fuchsia-200">
              assistant
            </span>
            <span className="text-[10px] uppercase tracking-wide text-slate-500">
              tool_calls
            </span>
          </div>
          {!expanded && (
            <p className="whitespace-pre-wrap break-words font-mono text-[11px] leading-relaxed text-slate-400">
              {summary}
            </p>
          )}
          {!expanded && (
            <div className="flex flex-wrap gap-1.5">
              {calls.map((tc, k) => (
                <span
                  key={tc.id ?? `${tc.name}-${k}`}
                  className="inline-flex max-w-full items-center gap-1 rounded border border-slate-600/80 bg-slate-900/90 px-2 py-0.5 font-mono text-[10px] text-slate-300"
                  title={tc.id}
                >
                  <Braces className="h-3 w-3 shrink-0 text-slate-500" />
                  <span className="truncate">{tc.name}</span>
                  {tc.id && (
                    <span className="truncate text-slate-500">{tc.id}</span>
                  )}
                </span>
              ))}
            </div>
          )}
          {expanded && (
            <div className="space-y-2 border-t border-slate-700/60 pt-2">
              {msg.content?.trim() && (
                <pre className="whitespace-pre-wrap break-words font-mono text-xs leading-relaxed text-slate-300">
                  {msg.content}
                </pre>
              )}
              {calls.length > 0 && (
                <div className="space-y-1.5">
                  {calls.map((tc, k) => (
                    <div
                      key={tc.id ?? k}
                      className="rounded border border-slate-700/80 bg-slate-900/80 px-2 py-1.5"
                    >
                      <div className="flex flex-wrap items-center gap-2 font-mono text-xs text-slate-200">
                        <span className="font-semibold">{tc.name}</span>
                        {tc.id && (
                          <span className="text-[10px] text-slate-500">
                            {tc.id}
                          </span>
                        )}
                      </div>
                      {tc.params && Object.keys(tc.params).length > 0 && (
                        <pre className="mt-1 whitespace-pre-wrap break-words font-mono text-[11px] text-slate-400">
                          {JSON.stringify(tc.params, null, 2)}
                        </pre>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}
        </div>
      </button>
    </div>
  );
}

function ToolResultCard({
  msg,
  messageIndex,
}: {
  msg: LlmMessage;
  messageIndex: number;
}) {
  const [expanded, setExpanded] = useState(false);
  const line = truncate(
    (msg.content ?? "").replace(/\s+/g, " ").trim(),
    expanded ? 1_000_000 : 100,
  );

  return (
    <div className="min-w-[10rem] max-w-xs flex-1 rounded-lg border border-amber-500/35 bg-amber-950/25">
      <button
        type="button"
        onClick={() => setExpanded(!expanded)}
        className="flex w-full flex-col items-stretch gap-1 px-2.5 py-2 text-left transition-colors hover:bg-amber-950/40"
      >
        <div className="flex items-center gap-1.5">
          {expanded ? (
            <ChevronDown className="h-3.5 w-3.5 shrink-0 text-slate-500" />
          ) : (
            <ChevronRight className="h-3.5 w-3.5 shrink-0 text-slate-500" />
          )}
          <span className="font-mono text-[10px] text-slate-500">
            #{messageIndex}
          </span>
          <span className="rounded border border-amber-500/40 bg-amber-950/50 px-1.5 py-0.5 text-[10px] font-medium text-amber-200">
            tool
          </span>
        </div>
        <div className="pl-5 font-mono text-[11px] text-slate-200">
          <div className="truncate" title={msg.tool_name}>
            {msg.tool_name ?? "—"}
          </div>
          {msg.call_id && (
            <div className="truncate text-[10px] text-slate-500">
              {msg.call_id}
            </div>
          )}
        </div>
        {!expanded && (
          <p className="pl-5 font-mono text-[10px] leading-snug text-slate-400">
            {line || "—"}
          </p>
        )}
        {expanded && (
          <div className="pl-5 pt-1">
            {msg.timestamp && (
              <div className="mb-1 text-[10px] text-slate-500">
                {msg.timestamp}
              </div>
            )}
            <pre className="max-h-[40vh] overflow-auto whitespace-pre-wrap break-words font-mono text-[11px] text-slate-300">
              {msg.content || "—"}
            </pre>
          </div>
        )}
      </button>
    </div>
  );
}

interface ToolViewerModalProps {
  path: string;
  data: LlmDebugData | null;
  rawJson: unknown;
  loading?: boolean;
  onClose: () => void;
}

export default function ToolViewerModal({
  path,
  data,
  rawJson,
  loading,
  onClose,
}: ToolViewerModalProps) {
  const [copied, setCopied] = useState(false);

  const legs = useMemo(() => {
    if (!data?.messages?.length) return [];
    return toolLegsFromMessages(data.messages);
  }, [data]);

  const handleCopy = useCallback(async () => {
    await navigator.clipboard.writeText(JSON.stringify(rawJson, null, 2));
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  }, [rawJson]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  const errMsg =
    rawJson &&
    typeof rawJson === "object" &&
    rawJson !== null &&
    "error" in rawJson &&
    typeof (rawJson as { error: unknown }).error === "string"
      ? (rawJson as { error: string }).error
      : null;

  const messages = data?.messages;

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
      onClick={onClose}
      role="presentation"
    >
      <div
        className={`animate-fade-in flex h-full max-h-[95vh] w-full max-w-5xl flex-col overflow-hidden ${gits.card}`}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex shrink-0 items-center justify-between border-b border-amber-500/25 px-5 py-4">
          <div className="flex min-w-0 items-center gap-2">
            <Wrench className="h-4 w-4 shrink-0 text-amber-400/90" />
            <h3 className="truncate font-mono text-sm text-slate-100">
              {path}
            </h3>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {!loading && rawJson !== undefined && (
              <button
                type="button"
                onClick={() => void handleCopy()}
                className="inline-flex items-center gap-1.5 rounded-md px-2.5 py-1.5 text-xs font-medium text-slate-400 transition-colors hover:bg-slate-800/80 hover:text-slate-100"
              >
                {copied ? (
                  <>
                    <Check className="h-3.5 w-3.5 text-emerald-400" />
                    <span>Copied</span>
                  </>
                ) : (
                  <>
                    <Copy className="h-3.5 w-3.5" />
                    <span>Copy JSON</span>
                  </>
                )}
              </button>
            )}
            <button
              type="button"
              onClick={onClose}
              className="rounded-md p-1.5 text-slate-500 transition-colors hover:bg-slate-800/80 hover:text-slate-200"
              aria-label="Close"
            >
              <X className="h-5 w-5" />
            </button>
          </div>
        </div>

        <div className="min-h-0 flex-1 space-y-3 overflow-y-auto p-5">
          {loading && (
            <div className="flex justify-center py-16 text-slate-400">
              <Loader2 className="h-8 w-8 animate-spin" />
            </div>
          )}
          {!loading && errMsg && (
            <div className="rounded-lg border border-red-500/40 bg-red-950/40 p-3 text-sm text-red-200">
              {errMsg}
            </div>
          )}
          {!loading &&
            !errMsg &&
            data &&
            (!messages || messages.length === 0) && (
              <p className="text-sm text-slate-500">
                No messages in this trace.
              </p>
            )}
          {!loading &&
            !errMsg &&
            data &&
            messages &&
            messages.length > 0 &&
            legs.length === 0 && (
              <p className="text-sm text-slate-500">
                No assistant tool_calls in this trace.
              </p>
            )}
          {!loading && !errMsg && legs.length > 0 && (
            <div className="space-y-6">
              {legs.map((leg, legIdx) => (
                <div
                  key={`${leg.assistantIndex}-${legIdx}`}
                  className="flex flex-col gap-3 rounded-lg border border-slate-700/60 bg-slate-950/40 p-3 md:flex-row md:items-stretch"
                >
                  <AssistantLegCard leg={leg} />
                  <div className="flex min-w-0 flex-[1.2] flex-wrap content-start gap-2 md:justify-end">
                    {leg.toolResults.length === 0 ? (
                      <div className="rounded border border-slate-700/80 bg-slate-900/50 px-3 py-2 text-xs italic text-slate-500">
                        No matching tool result messages (by call_id).
                      </div>
                    ) : (
                      leg.toolResults.map(({ index: idx, message: tm }) => (
                        <ToolResultCard
                          key={`${leg.assistantIndex}-${tm.call_id ?? idx}`}
                          msg={tm}
                          messageIndex={idx}
                        />
                      ))
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
