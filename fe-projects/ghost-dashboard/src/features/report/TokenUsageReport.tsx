import { useCallback, useEffect, useState } from "react";
import { Loader2, RotateCcw } from "lucide-react";
import { api } from "../../api/client";
import { ghostPaths } from "../../api/ghostPaths";
import { gits } from "../../theme/gitsUi";
import { ReportResetModal } from "./ReportResetModal";
import { ReportSummaryCard } from "./ReportSummaryCard";
import {
  emptyTokenTotals,
  fmt,
  type TokenUsageData,
  type WindowKey,
  WINDOW_OPTIONS,
} from "./reportTypes";

export function TokenUsageReport() {
  const [data, setData] = useState<TokenUsageData | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [activeWindow, setActiveWindow] = useState<WindowKey>("today");
  const [resetting, setResetting] = useState(false);
  const [showResetConfirm, setShowResetConfirm] = useState(false);

  const fetchData = useCallback(async () => {
    setLoading(true);
    setError(null);
    const res = await api.get<TokenUsageData>(ghostPaths.reportTokenUsage());
    if (res.success && res.data) {
      setData(res.data);
    } else {
      setError(res.error || "Failed to load token usage");
    }
    setLoading(false);
  }, []);

  useEffect(() => {
    void fetchData();
  }, [fetchData]);

  const handleReset = async () => {
    setShowResetConfirm(false);
    setResetting(true);
    const res = await api.post<unknown>(ghostPaths.reportTokenReset());
    setResetting(false);
    if (res.success) {
      void fetchData();
    } else {
      setError(res.error || "Failed to reset token usage");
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

  const win = data[activeWindow] ?? { agents: [], totals: emptyTokenTotals() };

  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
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
          title="Reset Token Usage"
          description="This will permanently delete all token usage data across all time windows. This action cannot be undone."
          onCancel={() => setShowResetConfirm(false)}
          onConfirm={() => void handleReset()}
        />
      )}

      <div className="grid grid-cols-2 gap-4 md:grid-cols-3 lg:grid-cols-6">
        <ReportSummaryCard
          label="Input Tokens"
          value={fmt(win.totals.input_tokens)}
        />
        <ReportSummaryCard
          label="Output Tokens"
          value={fmt(win.totals.output_tokens)}
        />
        <ReportSummaryCard
          label="Total Tokens"
          value={fmt(win.totals.total_tokens)}
        />
        <ReportSummaryCard
          label="Action Points"
          value={fmt(win.totals.action_points)}
        />
        <ReportSummaryCard label="LLM Calls" value={fmt(win.totals.calls)} />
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
                <th className="px-5 py-3">Agent</th>
                <th className="px-5 py-3">Provider</th>
                <th className="px-5 py-3">Model</th>
                <th className="px-5 py-3 text-right">Input Tokens</th>
                <th className="px-5 py-3 text-right">Output Tokens</th>
                <th className="px-5 py-3 text-right">Total</th>
                <th className="px-5 py-3 text-right">Action Pts</th>
                <th className="px-5 py-3 text-right">Calls</th>
                <th className="px-5 py-3 text-right">LLM failures</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/90">
              {win.agents.map((entry, idx) => (
                <tr
                  key={`${entry.agent_id}-${entry.provider}-${entry.model}-${idx}`}
                  className={gits.tableRow}
                >
                  <td className="px-5 py-3.5 font-medium text-slate-100">
                    {entry.agent_id}
                  </td>
                  <td className="px-5 py-3.5 text-slate-400">
                    {entry.provider}
                  </td>
                  <td className="px-5 py-3.5">
                    <span className="inline-block rounded-full bg-cyan-950/50 px-2 py-0.5 text-xs font-medium text-cyan-300 ring-1 ring-cyan-500/25">
                      {entry.model}
                    </span>
                  </td>
                  <td className="px-5 py-3.5 text-right tabular-nums text-slate-400">
                    {fmt(entry.input_tokens)}
                  </td>
                  <td className="px-5 py-3.5 text-right tabular-nums text-slate-400">
                    {fmt(entry.output_tokens)}
                  </td>
                  <td className="px-5 py-3.5 text-right font-medium tabular-nums text-slate-100">
                    {fmt(entry.total_tokens)}
                  </td>
                  <td className="px-5 py-3.5 text-right tabular-nums text-slate-400">
                    {fmt(entry.action_points)}
                  </td>
                  <td className="px-5 py-3.5 text-right tabular-nums text-slate-400">
                    {fmt(entry.calls)}
                  </td>
                  <td className="px-5 py-3.5 text-right tabular-nums text-slate-400">
                    {fmt(entry.llm_failures)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>

        <div className="divide-y divide-slate-800/90 md:hidden">
          {win.agents.map((entry, idx) => (
            <div
              key={`${entry.agent_id}-${entry.provider}-${entry.model}-${idx}`}
              className="p-4"
            >
              <div className="mb-2 flex items-start justify-between gap-2">
                <p className="font-medium text-slate-100">{entry.agent_id}</p>
                <span className="inline-block shrink-0 rounded-full bg-cyan-950/50 px-2 py-0.5 text-xs font-medium text-cyan-300 ring-1 ring-cyan-500/25">
                  {entry.model}
                </span>
              </div>
              <dl className="grid grid-cols-2 gap-x-4 gap-y-1.5 text-sm">
                <div>
                  <dt className="text-xs text-slate-500">Provider</dt>
                  <dd className="text-slate-300">{entry.provider}</dd>
                </div>
                <div>
                  <dt className="text-xs text-slate-500">Calls</dt>
                  <dd className="tabular-nums text-slate-300">
                    {fmt(entry.calls)}
                  </dd>
                </div>
                <div>
                  <dt className="text-xs text-slate-500">LLM failures</dt>
                  <dd className="tabular-nums text-slate-300">
                    {fmt(entry.llm_failures)}
                  </dd>
                </div>
                <div>
                  <dt className="text-xs text-slate-500">Input Tokens</dt>
                  <dd className="tabular-nums text-slate-300">
                    {fmt(entry.input_tokens)}
                  </dd>
                </div>
                <div>
                  <dt className="text-xs text-slate-500">Output Tokens</dt>
                  <dd className="tabular-nums text-slate-300">
                    {fmt(entry.output_tokens)}
                  </dd>
                </div>
                <div>
                  <dt className="text-xs text-slate-500">Total Tokens</dt>
                  <dd className="font-medium tabular-nums text-slate-100">
                    {fmt(entry.total_tokens)}
                  </dd>
                </div>
                <div>
                  <dt className="text-xs text-slate-500">Action Points</dt>
                  <dd className="tabular-nums text-slate-300">
                    {fmt(entry.action_points)}
                  </dd>
                </div>
              </dl>
            </div>
          ))}
        </div>

        {win.agents.length === 0 && (
          <div className="py-12 text-center text-sm text-slate-500">
            No token usage recorded yet.
          </div>
        )}
      </div>
    </div>
  );
}
