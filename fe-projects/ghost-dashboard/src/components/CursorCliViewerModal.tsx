import { useCallback, useEffect, useState, type ReactNode } from "react";
import {
  X,
  Copy,
  Check,
  ChevronDown,
  ChevronRight,
  Terminal,
  Loader2,
} from "lucide-react";
import { gits } from "../theme/gitsUi";

export interface CursorCliDebugData {
  agent_id?: string;
  tool_name?: string;
  timestamp?: string;
  status?: string;
  input?: Record<string, unknown>;
  user_prompt?: string;
  stream_raw_lines?: string[];
  stream_progress?: string[];
  sandbox?: {
    exit_code?: number;
    duration_ms?: number;
    stderr?: string;
    stdout?: string;
    stdout_bytes?: number;
  };
  orchestrator_output?: string;
  sandbox_stdout_truncated?: boolean;
  artifacts?: {
    path?: string;
    file_name?: string;
    mime_type?: string;
    size?: number;
  }[];
}

function formatTimestamp(ts: string | undefined): string {
  if (!ts) return "—";
  try {
    const d = new Date(ts);
    if (isNaN(d.getTime())) return ts;
    return d.toLocaleString(undefined, {
      year: "numeric",
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
    });
  } catch {
    return ts;
  }
}

function CollapsibleSection({
  title,
  count,
  defaultOpen = false,
  borderOverride,
  children,
}: {
  title: string;
  count?: number;
  defaultOpen?: boolean;
  borderOverride?: string;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(defaultOpen);
  const borderCls = borderOverride ?? "border-slate-700/80";
  return (
    <div className={`overflow-hidden rounded-lg border ${borderCls}`}>
      <button
        type="button"
        onClick={() => setOpen(!open)}
        className="flex w-full items-center gap-2 bg-slate-900/90 px-4 py-2.5 text-left transition-colors hover:bg-slate-800/90"
      >
        {open ? (
          <ChevronDown className="h-4 w-4 shrink-0 text-slate-500" />
        ) : (
          <ChevronRight className="h-4 w-4 shrink-0 text-slate-500" />
        )}
        <span className="text-xs font-semibold uppercase tracking-wider text-slate-400">
          {title}
        </span>
        {count !== undefined && (
          <span className="text-xs font-normal text-slate-500">({count})</span>
        )}
      </button>
      {open && (
        <div className="border-t border-slate-700/80 p-4">{children}</div>
      )}
    </div>
  );
}

interface CursorCliViewerModalProps {
  path: string;
  data: CursorCliDebugData | null;
  rawJson: unknown;
  loading?: boolean;
  onClose: () => void;
}

export default function CursorCliViewerModal({
  path,
  data,
  rawJson,
  loading,
  onClose,
}: CursorCliViewerModalProps) {
  const [copied, setCopied] = useState(false);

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
        <div className="flex shrink-0 items-center justify-between border-b border-cyan-500/20 px-5 py-4">
          <div className="flex min-w-0 items-center gap-2">
            <Terminal className="h-4 w-4 shrink-0 text-cyan-400/80" />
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
          {!loading && data && (
            <>
              <CollapsibleSection title="Metadata" defaultOpen>
                <div className="grid grid-cols-1 gap-x-8 gap-y-2 sm:grid-cols-2">
                  {(
                    [
                      ["agent_id", data.agent_id],
                      ["tool_name", data.tool_name],
                      ["status", data.status],
                      ["timestamp", formatTimestamp(data.timestamp)],
                    ] as const
                  ).map(([label, value]) => (
                    <div
                      key={label}
                      className="flex items-baseline gap-2 py-0.5"
                    >
                      <span className="min-w-[90px] shrink-0 text-xs text-slate-500">
                        {label}
                      </span>
                      <span className="break-all font-mono text-xs text-slate-200">
                        {value !== undefined && value !== null
                          ? String(value)
                          : "—"}
                      </span>
                    </div>
                  ))}
                </div>
              </CollapsibleSection>

              {(data.user_prompt || data.input) && (
                <CollapsibleSection title="Prompt & input" defaultOpen>
                  {data.user_prompt ? (
                    <div className="mb-3">
                      <span className="text-[10px] font-semibold uppercase tracking-wider text-slate-500">
                        user_prompt
                      </span>
                      <pre className="mt-1 max-h-48 overflow-auto whitespace-pre-wrap break-words font-mono text-xs text-cyan-200/90">
                        {data.user_prompt}
                      </pre>
                    </div>
                  ) : null}
                  {data.input && Object.keys(data.input).length > 0 ? (
                    <div>
                      <span className="text-[10px] font-semibold uppercase tracking-wider text-slate-500">
                        input
                      </span>
                      <pre className="mt-1 whitespace-pre-wrap break-words font-mono text-[11px] text-slate-400">
                        {JSON.stringify(data.input, null, 2)}
                      </pre>
                    </div>
                  ) : null}
                </CollapsibleSection>
              )}

              {data.stream_raw_lines && data.stream_raw_lines.length > 0 && (
                <CollapsibleSection
                  title="Stream (raw NDJSON lines)"
                  count={data.stream_raw_lines.length}
                >
                  <pre className="max-h-[40vh] overflow-auto whitespace-pre-wrap break-words font-mono text-[11px] text-slate-400">
                    {data.stream_raw_lines.join("\n")}
                  </pre>
                </CollapsibleSection>
              )}

              {data.stream_progress && data.stream_progress.length > 0 && (
                <CollapsibleSection
                  title="Stream (activity / progress)"
                  count={data.stream_progress.length}
                  defaultOpen
                >
                  <pre className="max-h-[32vh] overflow-auto whitespace-pre-wrap break-words font-mono text-[11px] text-slate-300">
                    {data.stream_progress.join("\n")}
                  </pre>
                </CollapsibleSection>
              )}

              {data.sandbox && (
                <CollapsibleSection title="Sandbox" defaultOpen>
                  <div className="space-y-2">
                    <div className="flex flex-wrap gap-3 text-xs">
                      <span className="text-slate-500">exit_code</span>
                      <span className="font-mono text-slate-200">
                        {data.sandbox.exit_code ?? "—"}
                      </span>
                      {data.sandbox.duration_ms != null ? (
                        <>
                          <span className="text-slate-500">duration_ms</span>
                          <span className="font-mono text-slate-200">
                            {data.sandbox.duration_ms}
                          </span>
                        </>
                      ) : null}
                      {data.sandbox.stdout_bytes != null ? (
                        <>
                          <span className="text-slate-500">stdout_bytes</span>
                          <span className="font-mono text-slate-200">
                            {data.sandbox.stdout_bytes}
                          </span>
                        </>
                      ) : null}
                      {data.sandbox_stdout_truncated ? (
                        <span className="text-amber-400/90">
                          stdout truncated in dump
                        </span>
                      ) : null}
                    </div>
                    {data.sandbox.stderr ? (
                      <div>
                        <span className="text-[10px] font-semibold uppercase tracking-wider text-slate-500">
                          stderr
                        </span>
                        <pre className="mt-1 max-h-32 overflow-auto whitespace-pre-wrap font-mono text-xs text-amber-200/80">
                          {data.sandbox.stderr}
                        </pre>
                      </div>
                    ) : null}
                    {data.sandbox.stdout ? (
                      <div>
                        <span className="text-[10px] font-semibold uppercase tracking-wider text-slate-500">
                          stdout
                        </span>
                        <pre className="mt-1 max-h-[40vh] overflow-auto whitespace-pre-wrap break-words font-mono text-[11px] text-slate-400">
                          {data.sandbox.stdout}
                        </pre>
                      </div>
                    ) : null}
                  </div>
                </CollapsibleSection>
              )}

              {data.orchestrator_output != null &&
                data.orchestrator_output !== "" && (
                  <CollapsibleSection
                    title="Orchestrator output (to LLM)"
                    defaultOpen
                    borderOverride="border-emerald-500/25"
                  >
                    <pre className="max-h-[40vh] overflow-auto whitespace-pre-wrap break-words font-mono text-xs text-emerald-200/90">
                      {data.orchestrator_output}
                    </pre>
                  </CollapsibleSection>
                )}

              {data.artifacts && data.artifacts.length > 0 && (
                <CollapsibleSection
                  title="Artifacts"
                  count={data.artifacts.length}
                >
                  <ul className="space-y-1.5 text-xs">
                    {data.artifacts.map((a, i) => (
                      <li key={i} className="font-mono text-slate-300">
                        {a.file_name ?? a.path}
                        {a.size != null ? (
                          <span className="text-slate-500"> · {a.size} B</span>
                        ) : null}
                      </li>
                    ))}
                  </ul>
                </CollapsibleSection>
              )}
            </>
          )}
        </div>
      </div>
    </div>
  );
}
