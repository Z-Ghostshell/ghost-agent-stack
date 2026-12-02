import { useCallback, useEffect, useMemo, useState } from "react";
import { Loader2, RotateCcw } from "lucide-react";
import { api } from "../../api/client";
import { ghostPaths } from "../../api/ghostPaths";
import { gits } from "../../theme/gitsUi";
import { ReportResetModal } from "./ReportResetModal";
import { ReportSummaryCard } from "./ReportSummaryCard";
import {
  fmt,
  fmtBytes,
  type ToolUsageData,
  type ToolUsageEntry,
  type WindowKey,
  WINDOW_OPTIONS,
} from "./reportTypes";

type ToolSortKey = "name" | "output_bytes";

function sortToolEntries(entries: ToolUsageEntry[], key: ToolSortKey) {
  const out = [...entries];
  if (key === "output_bytes") {
    out.sort((a, b) => {
      if (b.output_bytes !== a.output_bytes)
        return b.output_bytes - a.output_bytes;
      return a.tool_name.localeCompare(b.tool_name);
    });
  } else {
    out.sort((a, b) => a.tool_name.localeCompare(b.tool_name));
  }
  return out;
}

export function ToolUsageReport() {
  const [data, setData] = useState<ToolUsageData | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [activeWindow, setActiveWindow] = useState<WindowKey>("today");
  const [sortBy, setSortBy] = useState<ToolSortKey>("name");
  const [resetting, setResetting] = useState(false);
  const [showResetConfirm, setShowResetConfirm] = useState(false);

  const fetchData = useCallback(async () => {
    setLoading(true);
    setError(null);
    const res = await api.get<ToolUsageData>(ghostPaths.reportToolUsage());
    if (res.success && res.data) {
      setData(res.data);
    } else {
      setError(res.error || "Failed to load tool usage");
    }
    setLoading(false);
  }, []);

  useEffect(() => {
    void fetchData();
  }, [fetchData]);

  const emptyToolTotals = { calls: 0, output_bytes: 0, llm_failures: 0 };
  const emptyWindow = {
    tools: [] as ToolUsageEntry[],
    totals: emptyToolTotals,
  };
  const win = data?.[activeWindow] ?? emptyWindow;
  const displayTools = useMemo(
    () => sortToolEntries(win.tools, sortBy),
    [win.tools, sortBy],
  );

  const handleReset = async () => {
    setShowResetConfirm(false);
    setResetting(true);
    const res = await api.post<unknown>(ghostPaths.reportToolReset());
    setResetting(false);
    if (res.success) {
      void fetchData();
    } else {
      setError(res.error || "Failed to reset tool usage");
    }
  };

  if (loading) {
    return (
      <div className="flex items-center justify-center py-16 text-slate-400">
        <Loader2 className="h-6 w-6 animate-spin" />
      </div>
    );
  }

  if (error) {
    return (
      <div className={`${gits.card} p-6 text-center text-red-300`}>
        <p>{error}</p>
        <button
          type="button"
          onClick={() => void fetchData()}
          className={`mt-4 ${gits.btnGhostSm}`}
        >
          Retry
        </button>
      </div>
    );
  }

  if (!data) return null;

  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="flex flex-col gap-2">
          <div className="flex flex-wrap gap-1.5">
            {WINDOW_OPTIONS.map(({ key, label }) => (
              <button
                key={key}
                type="button"
                onClick={() => setActiveWindow(key)}
                className={`rounded-full px-3 py-1.5 text-xs font-medium transition-colors ${
                  activeWindow === key
                    ? "border border-cyan-500/45 bg-cyan-950/55 text-cyan-100 shadow-[0_0_16px_-4px_rgba(34,211,238,0.35)]"
                    : "border border-slate-700/70 bg-slate-950/50 text-slate-400 hover:border-slate-600 hover:text-slate-300"
                }`}
              >
                {label}
              </button>
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-xs text-slate-500">Sort</span>
            <button
              type="button"
              onClick={() => setSortBy("name")}
              className={`rounded-full px-3 py-1.5 text-xs font-medium transition-colors ${
                sortBy === "name"
                  ? "border border-slate-500/50 bg-slate-800/80 text-slate-100"
                  : "border border-slate-700/70 bg-slate-950/50 text-slate-400 hover:border-slate-600 hover:text-slate-300"
              }`}
            >
              Name
            </button>
            <button
              type="button"
              onClick={() => setSortBy("output_bytes")}
              className={`rounded-full px-3 py-1.5 text-xs font-medium transition-colors ${
                sortBy === "output_bytes"
                  ? "border border-slate-500/50 bg-slate-800/80 text-slate-100"
                  : "border border-slate-700/70 bg-slate-950/50 text-slate-400 hover:border-slate-600 hover:text-slate-300"
              }`}
              title="Largest total output first (sum of all calls)"
            >
              Output
            </button>
          </div>
        </div>
        <button
          type="button"
          onClick={() => setShowResetConfirm(true)}
          disabled={resetting}
          className="inline-flex items-center gap-1.5 rounded-full border border-red-500/35 bg-red-950/40 px-3 py-1.5 text-xs font-medium text-red-300 transition-colors hover:bg-red-950/70 disabled:opacity-50"
        >
          {resetting ? (
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <RotateCcw className="h-3.5 w-3.5" />
          )}
          Reset All
        </button>
      </div>

      {showResetConfirm && (
        <ReportResetModal
          title="Reset Tool Usage"
          description="This will permanently delete all tool usage data across all time windows. This action cannot be undone."
          onCancel={() => setShowResetConfirm(false)}
          onConfirm={() => void handleReset()}
        />
      )}

      <div className="grid grid-cols-2 gap-4 lg:grid-cols-3">
        <ReportSummaryCard label="Tool Calls" value={fmt(win.totals.calls)} />
        <ReportSummaryCard
          label="Output Size"
          value={fmtBytes(win.totals.output_bytes)}
        />
        <ReportSummaryCard
          label="LLM failures"
          value={fmt(win.totals.llm_failures)}
        />
      </div>

      <div className={`${gits.card} overflow-hidden`}>
        <div className="hidden overflow-x-auto md:block">
          <table className="w-full text-sm">
            <thead>
              <tr className={gits.tableHead}>
                <th className="px-5 py-3">Tool Name</th>
                <th className="px-5 py-3 text-right">Calls</th>
                <th className="px-5 py-3 text-right">Output Size</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/90">
              {displayTools.map((entry, idx) => (
                <tr key={`${entry.tool_name}-${idx}`} className={gits.tableRow}>
                  <td className="px-5 py-3.5 font-medium text-slate-100">
                    <code className="rounded bg-slate-900/90 px-1.5 py-0.5 font-mono text-sm text-cyan-200/90 ring-1 ring-slate-700/80">
                      {entry.tool_name}
                    </code>
                  </td>
                  <td className="px-5 py-3.5 text-right tabular-nums text-slate-400">
                    {fmt(entry.calls)}
                  </td>
                  <td className="px-5 py-3.5 text-right tabular-nums text-slate-400">
                    {fmtBytes(entry.output_bytes)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>

        <div className="divide-y divide-slate-800/90 md:hidden">
          {displayTools.map((entry, idx) => (
            <div key={`${entry.tool_name}-${idx}`} className="p-4">
              <p className="mb-2 font-medium text-slate-100">
                <code className="rounded bg-slate-900/90 px-1.5 py-0.5 font-mono text-sm text-cyan-200/90 ring-1 ring-slate-700/80">
                  {entry.tool_name}
                </code>
              </p>
              <dl className="grid grid-cols-2 gap-x-4 gap-y-1.5 text-sm">
                <div>
                  <dt className="text-xs text-slate-500">Calls</dt>
                  <dd className="tabular-nums text-slate-300">
                    {fmt(entry.calls)}
                  </dd>
                </div>
                <div>
                  <dt className="text-xs text-slate-500">Output Size</dt>
                  <dd className="tabular-nums text-slate-300">
                    {fmtBytes(entry.output_bytes)}
                  </dd>
                </div>
              </dl>
            </div>
          ))}
        </div>

        {displayTools.length === 0 && (
          <div className="py-12 text-center text-sm text-slate-500">
            No tool usage recorded yet.
          </div>
        )}
      </div>
    </div>
  );
}
