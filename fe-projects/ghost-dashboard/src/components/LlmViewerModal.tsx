import { useCallback, useEffect, useState, type ReactNode } from "react";
import {
  X,
  Copy,
  Check,
  ChevronDown,
  ChevronRight,
  Braces,
  Loader2,
} from "lucide-react";
import { gits } from "../theme/gitsUi";

// -- Types matching the fixed LLM debug JSON schema --

export interface LlmToolCall {
  id?: string;
  name: string;
  params?: Record<string, unknown>;
}

export interface LlmMessage {
  role: "system" | "user" | "assistant" | "tool";
  content: string;
  tool_calls?: LlmToolCall[];
  tool_name?: string;
  call_id?: string;
  timestamp?: string;
}

interface LlmToolParam {
  description?: string;
  type?: string;
  enum?: string[];
  [key: string]: unknown;
}

interface LlmToolDef {
  name: string;
  description: string;
  parameters?: {
    properties?: Record<string, LlmToolParam>;
    required?: string[];
    type?: string;
  };
}

interface LlmUsage {
  input_tokens: number;
  output_tokens: number;
}

interface LlmResponse {
  content: string;
  tool_calls?: LlmToolCall[];
  usage?: LlmUsage;
}

export interface LlmDebugData {
  agent_id?: string;
  provider?: string;
  model?: string;
  timestamp?: string;
  iteration?: number;
  max_tokens?: number;
  temperature?: number;
  messages?: LlmMessage[];
  tools?: LlmToolDef[];
  response?: LlmResponse;
}

const ERROR_RE = /^Error/m;

function hasErrorText(...parts: (string | undefined | null)[]): boolean {
  return parts.some((p) => p != null && ERROR_RE.test(p));
}

function toolCallsHaveError(calls?: LlmToolCall[]): boolean {
  if (!calls) return false;
  return calls.some(
    (tc) =>
      hasErrorText(tc.name) ||
      (tc.params && hasErrorText(JSON.stringify(tc.params))),
  );
}

const ROLE_STYLES: Record<string, string> = {
  system: "bg-slate-800/90 text-slate-300 border-slate-600",
  user: "bg-cyan-950/60 text-cyan-200 border-cyan-500/35",
  assistant: "bg-fuchsia-950/50 text-fuchsia-200 border-fuchsia-500/35",
  tool: "bg-amber-950/50 text-amber-200 border-amber-500/35",
};

function roleBadge(role: string) {
  const cls =
    ROLE_STYLES[role] ?? "bg-slate-800/90 text-slate-400 border-slate-600";
  return (
    <span
      className={`inline-flex items-center rounded border px-2 py-0.5 text-xs font-medium ${cls}`}
    >
      {role}
    </span>
  );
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

function truncate(s: string, max: number): string {
  if (s.length <= max) return s;
  return s.slice(0, max) + "...";
}

function formatNumber(n: number): string {
  return n.toLocaleString();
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

function MetadataSection({ data }: { data: LlmDebugData }) {
  const fields: [string, string | number | undefined][] = [
    ["agent_id", data.agent_id],
    ["provider", data.provider],
    ["model", data.model],
    ["iteration", data.iteration],
    ["max_tokens", data.max_tokens],
    ["temperature", data.temperature],
    ["timestamp", formatTimestamp(data.timestamp)],
  ];

  return (
    <CollapsibleSection title="Metadata" defaultOpen>
      <div className="grid grid-cols-1 gap-x-8 gap-y-2 sm:grid-cols-2">
        {fields.map(([label, value]) => (
          <div key={label} className="flex items-baseline gap-2 py-0.5">
            <span className="min-w-[90px] shrink-0 text-xs text-slate-500">
              {label}
            </span>
            <span className="break-all font-mono text-xs text-slate-200">
              {value !== undefined && value !== null ? String(value) : "—"}
            </span>
          </div>
        ))}
      </div>
    </CollapsibleSection>
  );
}

function ToolCallsDisplay({ calls }: { calls: LlmToolCall[] }) {
  return (
    <div className="mt-2 space-y-1.5">
      {calls.map((tc, i) => {
        const tcError =
          hasErrorText(tc.name) ||
          (tc.params && hasErrorText(JSON.stringify(tc.params)));
        const tcBorder = tcError ? "border-red-500/50" : "border-slate-700/80";
        return (
          <div
            key={tc.id ?? i}
            className={`rounded border ${tcBorder} bg-slate-900/80 px-3 py-2`}
          >
            <div className="flex items-center gap-2">
              <Braces className="h-3 w-3 shrink-0 text-slate-500" />
              <span className="font-mono text-xs font-semibold text-slate-200">
                {tc.name}
              </span>
              {tc.id && (
                <span className="font-mono text-[10px] text-slate-500">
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
        );
      })}
    </div>
  );
}

function MessageCard({ msg, index }: { msg: LlmMessage; index: number }) {
  const [expanded, setExpanded] = useState(false);
  const hasLongContent = (msg.content?.length ?? 0) > 200;
  const displayContent = expanded
    ? msg.content
    : truncate(msg.content || "", 200);

  const isError =
    msg.role === "tool" &&
    (hasErrorText(msg.content) || toolCallsHaveError(msg.tool_calls));
  const borderCls = isError ? "border-red-500/50" : "border-slate-700/80";

  return (
    <div className={`space-y-2 rounded-lg border ${borderCls} p-3`}>
      <div className="flex items-center gap-2">
        <span className="w-5 shrink-0 text-right font-mono text-[10px] text-slate-500">
          {index}
        </span>
        {roleBadge(msg.role)}
        {msg.tool_name && (
          <span className="font-mono text-xs text-slate-400">
            {msg.tool_name}
          </span>
        )}
        {msg.call_id && (
          <span className="font-mono text-[10px] text-slate-500">
            {msg.call_id}
          </span>
        )}
      </div>

      {msg.content && (
        <div className="pl-7">
          <pre
            className={`whitespace-pre-wrap break-words font-mono text-xs leading-relaxed ${
              hasErrorText(msg.content) ? "text-red-400" : "text-slate-300"
            }`}
          >
            {displayContent}
          </pre>
          {hasLongContent && (
            <button
              type="button"
              onClick={() => setExpanded(!expanded)}
              className="mt-1 text-[11px] text-cyan-400 transition-colors hover:text-cyan-300"
            >
              {expanded ? "Show less" : "Show more"}
            </button>
          )}
        </div>
      )}

      {msg.tool_calls && msg.tool_calls.length > 0 && (
        <div className="pl-7">
          <span className="text-[10px] font-semibold uppercase tracking-wider text-slate-500">
            Tool Calls
          </span>
          <ToolCallsDisplay calls={msg.tool_calls} />
        </div>
      )}
    </div>
  );
}

function MessagesSection({ messages }: { messages: LlmMessage[] }) {
  return (
    <CollapsibleSection title="Messages" count={messages.length}>
      <div className="max-h-[50vh] space-y-2 overflow-y-auto">
        {messages.map((msg, i) => (
          <MessageCard key={i} msg={msg} index={i} />
        ))}
      </div>
    </CollapsibleSection>
  );
}

function ToolsSection({ tools }: { tools: LlmToolDef[] }) {
  return (
    <CollapsibleSection title="Tools" count={tools.length}>
      <div className="max-h-[40vh] space-y-1 overflow-y-auto">
        {tools.map((tool) => (
          <details key={tool.name} className="group">
            <summary className="flex cursor-pointer list-none items-center gap-2 rounded px-2 py-1.5 transition-colors hover:bg-slate-800/80">
              <ChevronRight className="h-3 w-3 shrink-0 text-slate-500 group-open:hidden" />
              <ChevronDown className="hidden h-3 w-3 shrink-0 text-slate-500 group-open:block" />
              <span className="font-mono text-xs font-semibold text-slate-200">
                {tool.name}
              </span>
              <span className="truncate text-xs text-slate-500">
                {truncate(tool.description, 80)}
              </span>
            </summary>
            <div className="mb-2 ml-7 mt-1 rounded border border-slate-700/80 bg-slate-900/80 p-2">
              <p className="mb-2 whitespace-pre-wrap text-xs text-slate-400">
                {tool.description}
              </p>
              {tool.parameters?.properties && (
                <div className="space-y-1">
                  <span className="text-[10px] font-semibold uppercase tracking-wider text-slate-500">
                    Parameters
                  </span>
                  {Object.entries(tool.parameters.properties).map(
                    ([name, param]) => {
                      const isRequired =
                        tool.parameters?.required?.includes(name);
                      return (
                        <div
                          key={name}
                          className="flex items-baseline gap-2 text-xs"
                        >
                          <span className="font-mono text-slate-300">
                            {name}
                          </span>
                          {param.type && (
                            <span className="text-[10px] text-slate-500">
                              {param.type}
                            </span>
                          )}
                          {isRequired && (
                            <span className="text-[10px] text-red-400">
                              required
                            </span>
                          )}
                          {param.description && (
                            <span className="truncate text-slate-500">
                              {truncate(param.description, 60)}
                            </span>
                          )}
                        </div>
                      );
                    },
                  )}
                </div>
              )}
            </div>
          </details>
        ))}
      </div>
    </CollapsibleSection>
  );
}

function ResponseSection({ response }: { response: LlmResponse }) {
  const responseError =
    hasErrorText(response.content) || toolCallsHaveError(response.tool_calls);
  const sectionBorder = responseError ? "border-red-500/50" : undefined;

  return (
    <CollapsibleSection
      title="Response"
      defaultOpen
      borderOverride={sectionBorder}
    >
      <div className="space-y-3">
        {response.content && (
          <div>
            <span className="text-[10px] font-semibold uppercase tracking-wider text-slate-500">
              Content
            </span>
            <pre
              className={`mt-1 whitespace-pre-wrap break-words font-mono text-xs leading-relaxed ${
                hasErrorText(response.content)
                  ? "text-red-400"
                  : "text-slate-300"
              }`}
            >
              {response.content}
            </pre>
          </div>
        )}

        {response.tool_calls && response.tool_calls.length > 0 && (
          <div>
            <span className="text-[10px] font-semibold uppercase tracking-wider text-slate-500">
              Tool Calls
            </span>
            <ToolCallsDisplay calls={response.tool_calls} />
          </div>
        )}

        {response.usage && (
          <div className="flex flex-wrap items-center gap-3 pt-1">
            <span className="text-[10px] font-semibold uppercase tracking-wider text-slate-500">
              Tokens
            </span>
            <span className="inline-flex items-center rounded border border-cyan-500/35 bg-cyan-950/50 px-2 py-0.5 font-mono text-xs text-cyan-300">
              {formatNumber(response.usage.input_tokens)} in
            </span>
            <span className="inline-flex items-center rounded border border-fuchsia-500/35 bg-fuchsia-950/50 px-2 py-0.5 font-mono text-xs text-fuchsia-300">
              {formatNumber(response.usage.output_tokens)} out
            </span>
          </div>
        )}

        {!response.content &&
          (!response.tool_calls || response.tool_calls.length === 0) && (
            <p className="text-xs italic text-slate-500">Empty response</p>
          )}
      </div>
    </CollapsibleSection>
  );
}

interface LlmViewerModalProps {
  path: string;
  data: LlmDebugData | null;
  rawJson: unknown;
  loading?: boolean;
  onClose: () => void;
}

export default function LlmViewerModal({
  path,
  data,
  rawJson,
  loading,
  onClose,
}: LlmViewerModalProps) {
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
        <div className="flex shrink-0 items-center justify-between border-b border-fuchsia-500/20 px-5 py-4">
          <div className="flex min-w-0 items-center gap-2">
            <Braces className="h-4 w-4 shrink-0 text-fuchsia-400/80" />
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
              <MetadataSection data={data} />
              {data.messages && data.messages.length > 0 && (
                <MessagesSection messages={data.messages} />
              )}
              {data.tools && data.tools.length > 0 && (
                <ToolsSection tools={data.tools} />
              )}
              {data.response && <ResponseSection response={data.response} />}
            </>
          )}
        </div>
      </div>
    </div>
  );
}
