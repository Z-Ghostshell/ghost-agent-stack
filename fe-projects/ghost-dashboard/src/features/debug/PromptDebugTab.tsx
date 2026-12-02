import { useCallback, useEffect, useMemo, useState } from "react";
import { Braces, Check, Copy, Loader2, RefreshCw, Wrench } from "lucide-react";
import { api } from "../../api/client";
import { ghostPaths } from "../../api/ghostPaths";
import LlmViewerModal, {
  type LlmDebugData,
} from "../../components/LlmViewerModal";
import ToolViewerModal from "../../components/ToolViewerModal";
import { SearchableAgentSelect } from "../../components/SearchableAgentSelect";
import { SearchableSelect } from "../../components/SearchableSelect";
import { gits } from "../../theme/gitsUi";

interface PromptItem {
  path: string;
  agent_id?: string;
  date?: string;
  filename?: string;
  /** On-disk JSON file size (UTF-8 bytes). */
  size_bytes?: number;
  updated_at?: string;
}

export function PromptDebugTab() {
  const [items, setItems] = useState<PromptItem[]>([]);
  const [agents, setAgents] = useState<string[]>([]);
  const [agentFilter, setAgentFilter] = useState("");
  /** '' = all; whisper | action | iteration | other — matches server promptDumpKind */
  const [llmKindFilter, setLlmKindFilter] = useState("");
  /** '' = all; suc | failed — filenames with -SUC / -FAILED (excludes iter-only and legacy *-whisper.json) */
  const [llmOutcomeFilter, setLlmOutcomeFilter] = useState("");
  /** '' = all days; otherwise YYYYMMDD */
  const [dateFilter, setDateFilter] = useState("");
  const [availableDates, setAvailableDates] = useState<string[]>([]);
  const [total, setTotal] = useState(0);
  const [truncatedRecentWindow, setTruncatedRecentWindow] = useState(false);
  const [scanDayRangeLabel, setScanDayRangeLabel] = useState<string | null>(
    null,
  );
  const [fullScanListing, setFullScanListing] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [selectedPath, setSelectedPath] = useState<string | null>(null);
  const [detail, setDetail] = useState<unknown>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [fetchLimit, setFetchLimit] = useState(50);
  const [llmPath, setLlmPath] = useState<string | null>(null);
  const [llmData, setLlmData] = useState<LlmDebugData | null>(null);
  const [llmRaw, setLlmRaw] = useState<unknown>(null);
  const [llmLoading, setLlmLoading] = useState(false);
  const [toolPath, setToolPath] = useState<string | null>(null);
  const [toolData, setToolData] = useState<LlmDebugData | null>(null);
  const [toolRaw, setToolRaw] = useState<unknown>(null);
  const [toolLoading, setToolLoading] = useState(false);
  const [jsonCopied, setJsonCopied] = useState(false);

  const copyJsonDetail = useCallback(async () => {
    if (detail === null) return;
    await navigator.clipboard.writeText(JSON.stringify(detail, null, 2));
    setJsonCopied(true);
    setTimeout(() => setJsonCopied(false), 1500);
  }, [detail]);

  const loadList = useCallback(async () => {
    setLoading(true);
    setError(null);
    const res = await api.get<{
      items?: PromptItem[];
      total?: number;
      agents?: string[];
      dates?: string[];
      truncated_recent_window?: boolean;
      oldest_day_scanned?: string;
      newest_day_scanned?: string;
      full_scan?: boolean;
      total_complete?: boolean;
    }>(
      ghostPaths.promptsList(
        fetchLimit,
        agentFilter || undefined,
        llmKindFilter || undefined,
        llmOutcomeFilter || undefined,
        dateFilter || undefined,
      ),
    );
    if (res.success && res.data) {
      setItems(Array.isArray(res.data.items) ? res.data.items : []);
      setTotal(typeof res.data.total === "number" ? res.data.total : 0);
      setTruncatedRecentWindow(!!res.data.truncated_recent_window);
      setFullScanListing(!!res.data.full_scan);
      const o = res.data.oldest_day_scanned;
      const n = res.data.newest_day_scanned;
      if (typeof o === "string" && typeof n === "string" && o && n) {
        setScanDayRangeLabel(`${n}–${o}`);
      } else {
        setScanDayRangeLabel(null);
      }
      if (Array.isArray(res.data.agents)) {
        setAgents(res.data.agents);
      }
      if (Array.isArray(res.data.dates)) {
        setAvailableDates(res.data.dates);
      } else {
        setAvailableDates([]);
      }
    } else {
      setError(
        res.error ||
          "Prompt list unavailable (enable paths.prompt_debug or GHOST_PROMPT_DEBUG_DIR on Ghost)",
      );
      setTruncatedRecentWindow(false);
      setScanDayRangeLabel(null);
      setFullScanListing(false);
    }
    setLoading(false);
  }, [fetchLimit, agentFilter, llmKindFilter, llmOutcomeFilter, dateFilter]);

  const agentOptions = useMemo(() => {
    const set = new Set(agents);
    for (const it of items) {
      if (it.agent_id) set.add(it.agent_id);
    }
    return [...set].sort((a, b) => a.localeCompare(b));
  }, [agents, items]);

  useEffect(() => {
    void loadList();
  }, [loadList]);

  const openFile = async (path: string) => {
    setSelectedPath(path);
    setDetail(null);
    setDetailLoading(true);
    const res = await api.get<unknown>(ghostPaths.promptFile(path));
    if (res.success) {
      setDetail(res.data ?? null);
    } else {
      setDetail({ error: res.error });
    }
    setDetailLoading(false);
  };

  const openLlmView = async (path: string) => {
    setLlmPath(path);
    setLlmData(null);
    setLlmRaw(null);
    setLlmLoading(true);
    const res = await api.get<LlmDebugData>(ghostPaths.promptFile(path));
    setLlmLoading(false);
    if (res.success && res.data !== undefined) {
      setLlmData(res.data as LlmDebugData);
      setLlmRaw(res.data);
    } else {
      setLlmData(null);
      setLlmRaw({ error: res.error || "Failed to load file" });
    }
  };

  const closeLlmView = () => {
    setLlmPath(null);
    setLlmData(null);
    setLlmRaw(null);
    setLlmLoading(false);
  };

  const openToolView = async (path: string) => {
    setToolPath(path);
    setToolData(null);
    setToolRaw(null);
    setToolLoading(true);
    const res = await api.get<LlmDebugData>(ghostPaths.promptFile(path));
    setToolLoading(false);
    if (res.success && res.data !== undefined) {
      setToolData(res.data as LlmDebugData);
      setToolRaw(res.data);
    } else {
      setToolData(null);
      setToolRaw({ error: res.error || "Failed to load file" });
    }
  };

  const closeToolView = () => {
    setToolPath(null);
    setToolData(null);
    setToolRaw(null);
    setToolLoading(false);
  };

  if (loading && items.length === 0 && !error) {
    return (
      <div className="flex items-center justify-center py-16 text-slate-400">
        <Loader2 className="h-6 w-6 animate-spin" />
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <div className={`${gits.card} flex flex-wrap items-end gap-4 p-4`}>
        <div>
          <label
            htmlFor="agent-filter"
            className={`mb-1 block ${gits.hudLabel}`}
          >
            Agent
          </label>
          <SearchableAgentSelect
            id="agent-filter"
            value={agentFilter}
            onChange={(id) => {
              setAgentFilter(id);
              setDateFilter("");
            }}
            items={agentOptions.map((id) => ({ id }))}
            allowEmpty
            emptyLabel="All agents"
            className="min-w-[14rem] max-w-[min(100%,24rem)]"
            triggerClassName={gits.input}
          />
        </div>
        <div>
          <label
            htmlFor="llm-kind-filter"
            className={`mb-1 block ${gits.hudLabel}`}
          >
            LLM call
          </label>
          <SearchableSelect
            id="llm-kind-filter"
            value={llmKindFilter}
            onChange={setLlmKindFilter}
            items={[
              { value: "whisper", title: "Whisper" },
              { value: "action", title: "Action" },
              { value: "iteration", title: "Iteration (iter0, iter1, …)" },
              { value: "other", title: "Other" },
            ]}
            allowEmpty
            emptyLabel="All"
            className="min-w-[12rem] max-w-[min(100%,20rem)]"
            triggerClassName={gits.input}
            title="Whisper: *-whisper-SUC.json / *-whisper-FAILED.json. Action: *-SUC.json / *-FAILED.json. Iteration: *-iterN.json. Other: e.g. consolidation."
          />
        </div>
        <div>
          <label
            htmlFor="date-filter"
            className={`mb-1 block ${gits.hudLabel}`}
          >
            Day
          </label>
          <SearchableSelect
            id="date-filter"
            value={dateFilter}
            onChange={setDateFilter}
            items={availableDates.map((d) => ({ value: d, title: d }))}
            allowEmpty
            emptyLabel="All days"
            className="min-w-[10rem] max-w-[min(100%,20rem)]"
            triggerClassName={gits.input}
            title="YYYYMMDD folder under each agent (host local date). Options reflect the current agent scope (all agents when none selected)."
          />
        </div>
        <div>
          <label
            htmlFor="llm-outcome-filter"
            className={`mb-1 block ${gits.hudLabel}`}
          >
            Outcome
          </label>
          <SearchableSelect
            id="llm-outcome-filter"
            value={llmOutcomeFilter}
            onChange={setLlmOutcomeFilter}
            items={[
              { value: "suc", title: "SUC" },
              { value: "failed", title: "FAILED" },
            ]}
            allowEmpty
            emptyLabel="All"
            className="min-w-[10rem]"
            triggerClassName={gits.input}
            title="Filter by SUC or FAILED in the filename (whisper and action finals). Iteration and other files have no outcome suffix."
          />
        </div>
        <div>
          <label
            htmlFor="fetch-limit"
            className={`mb-1 block ${gits.hudLabel}`}
          >
            Fetch last N
          </label>
          <input
            id="fetch-limit"
            type="number"
            min={1}
            max={500}
            value={fetchLimit}
            onChange={(e) =>
              setFetchLimit(
                Math.max(1, Math.min(500, Number(e.target.value) || 1)),
              )
            }
            className={`w-28 ${gits.input}`}
          />
        </div>
        <button
          type="button"
          onClick={() => void loadList()}
          className="ml-auto inline-flex items-center gap-1.5 text-xs text-slate-500 hover:text-fuchsia-300"
        >
          <RefreshCw className="h-3.5 w-3.5" />
          Refresh list
        </button>
      </div>

      {error && (
        <div
          className={`${gits.card} border border-amber-500/30 bg-amber-950/40 p-4 text-sm text-amber-200`}
        >
          {error}
        </div>
      )}

      <div className="grid gap-4 md:grid-cols-2">
        <div className={gits.card}>
          <div className="border-b border-fuchsia-500/20 px-4 py-2 text-xs text-fuchsia-400/80">
            Files ({items.length} shown / {total} matching
            {agentFilter ? ` · ${agentFilter}` : ""}
            {llmKindFilter ? ` · ${llmKindFilter}` : ""}
            {llmOutcomeFilter ? ` · ${llmOutcomeFilter.toUpperCase()}` : ""}
            {dateFilter ? ` · ${dateFilter}` : ""}
            {truncatedRecentWindow && scanDayRangeLabel
              ? ` · scanned ${scanDayRangeLabel} (set date range for older)`
              : ""}
            {fullScanListing ? ` · full disk listing (slow)` : ""})
          </div>
          <ul className="max-h-[480px] divide-y divide-slate-800/80 overflow-y-auto text-sm">
            {items.map((it) => (
              <li key={it.path} className="flex border-b border-slate-800/80">
                <button
                  type="button"
                  onClick={() => void openFile(it.path)}
                  className={`min-w-0 flex-1 px-4 py-2.5 text-left transition-colors hover:bg-fuchsia-950/30 ${
                    selectedPath === it.path ? "bg-cyan-950/40" : ""
                  }`}
                >
                  <div className="font-mono text-xs text-cyan-300">
                    {it.path}
                  </div>
                  <div className="text-xs text-slate-500">
                    {it.updated_at}
                    {typeof it.size_bytes === "number" &&
                    Number.isFinite(it.size_bytes) ? (
                      <span className="text-slate-600">
                        {" "}
                        · {it.size_bytes.toLocaleString()} B
                      </span>
                    ) : null}
                  </div>
                </button>
                <div className="inline-flex shrink-0 flex-col border-l border-slate-800/80">
                  <button
                    type="button"
                    onClick={() => void openLlmView(it.path)}
                    className="inline-flex flex-1 flex-row items-center justify-center gap-1 px-2.5 py-1 text-[10px] font-medium uppercase tracking-wide text-fuchsia-400/90 transition-colors hover:bg-fuchsia-950/35 hover:text-fuchsia-300"
                    title="Structured LLM debug view"
                  >
                    <Braces className="h-3 w-3 shrink-0" />
                    LLM-V
                  </button>
                  <button
                    type="button"
                    onClick={() => void openToolView(it.path)}
                    className="inline-flex flex-1 flex-row items-center justify-center gap-1 border-t border-slate-800/80 px-2.5 py-1 text-[10px] font-medium uppercase tracking-wide text-amber-400/90 transition-colors hover:bg-amber-950/30 hover:text-amber-300"
                    title="Structured tool-call / result pipeline"
                  >
                    <Wrench className="h-3 w-3 shrink-0" />
                    TOOL-V
                  </button>
                </div>
              </li>
            ))}
          </ul>
        </div>
        <div className={gits.card}>
          <div className="flex items-center justify-between gap-2 border-b border-fuchsia-500/20 px-4 py-2">
            <span className="text-xs text-fuchsia-400/80">JSON</span>
            <button
              type="button"
              disabled={detailLoading || detail === null}
              onClick={() => void copyJsonDetail()}
              title="Copy JSON to clipboard"
              className="inline-flex shrink-0 items-center gap-1.5 rounded-md px-2 py-1 text-xs font-medium text-slate-400 transition-colors hover:bg-slate-800/80 hover:text-slate-100 disabled:pointer-events-none disabled:opacity-40"
            >
              {jsonCopied ? (
                <>
                  <Check className="h-3.5 w-3.5 text-emerald-400" aria-hidden />
                  <span className="text-emerald-400/90">Copied</span>
                </>
              ) : (
                <>
                  <Copy className="h-3.5 w-3.5" aria-hidden />
                  <span>Copy</span>
                </>
              )}
            </button>
          </div>
          <div className="max-h-[480px] overflow-auto p-4">
            {detailLoading && (
              <div className="flex justify-center py-12 text-slate-400">
                <Loader2 className="h-6 w-6 animate-spin" />
              </div>
            )}
            {!detailLoading && detail !== null && (
              <pre className="text-xs text-slate-300">
                {JSON.stringify(detail, null, 2)}
              </pre>
            )}
            {!detailLoading && detail === null && selectedPath === null && (
              <p className="text-sm text-slate-500">Select a file to view.</p>
            )}
          </div>
        </div>
      </div>

      {llmPath !== null && (
        <LlmViewerModal
          path={llmPath}
          data={llmData}
          rawJson={llmRaw}
          loading={llmLoading}
          onClose={closeLlmView}
        />
      )}
      {toolPath !== null && (
        <ToolViewerModal
          path={toolPath}
          data={toolData}
          rawJson={toolRaw}
          loading={toolLoading}
          onClose={closeToolView}
        />
      )}
    </div>
  );
}
