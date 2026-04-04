import { useCallback, useEffect, useState } from 'react'
import { Loader2, RotateCcw } from 'lucide-react'
import { api } from '../../api/client'
import { ghostPaths } from '../../api/ghostPaths'
import { gits } from '../../theme/gitsUi'
import { ReportResetModal } from './ReportResetModal'
import { ReportSummaryCard } from './ReportSummaryCard'
import { fmt, fmtBytes, type ToolUsageData, type WindowKey, WINDOW_OPTIONS } from './reportTypes'

export function ToolUsageReport() {
  const [data, setData] = useState<ToolUsageData | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [activeWindow, setActiveWindow] = useState<WindowKey>('today')
  const [resetting, setResetting] = useState(false)
  const [showResetConfirm, setShowResetConfirm] = useState(false)

  const fetchData = useCallback(async () => {
    setLoading(true)
    setError(null)
    const res = await api.get<ToolUsageData>(ghostPaths.reportToolUsage())
    if (res.success && res.data) {
      setData(res.data)
    } else {
      setError(res.error || 'Failed to load tool usage')
    }
    setLoading(false)
  }, [])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- mount fetch
    void fetchData()
  }, [fetchData])

  const handleReset = async () => {
    setShowResetConfirm(false)
    setResetting(true)
    const res = await api.post<unknown>(ghostPaths.reportToolReset())
    setResetting(false)
    if (res.success) {
      void fetchData()
    } else {
      setError(res.error || 'Failed to reset tool usage')
    }
  }

  if (loading) {
    return (
      <div className="flex items-center justify-center py-16 text-slate-400">
        <Loader2 className="h-6 w-6 animate-spin" />
      </div>
    )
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
    )
  }

  if (!data) return null

  const emptyToolTotals = { calls: 0, output_bytes: 0 }
  const win = data[activeWindow] ?? { tools: [], totals: emptyToolTotals }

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
                  ? 'border border-cyan-500/45 bg-cyan-950/55 text-cyan-100 shadow-[0_0_16px_-4px_rgba(34,211,238,0.35)]'
                  : 'border border-slate-700/70 bg-slate-950/50 text-slate-400 hover:border-slate-600 hover:text-slate-300'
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
          {resetting ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RotateCcw className="h-3.5 w-3.5" />}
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

      <div className="grid grid-cols-2 gap-4">
        <ReportSummaryCard label="Tool Calls" value={fmt(win.totals.calls)} />
        <ReportSummaryCard label="Output Size" value={fmtBytes(win.totals.output_bytes)} />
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
              {win.tools.map((entry, idx) => (
                <tr key={`${entry.tool_name}-${idx}`} className={gits.tableRow}>
                  <td className="px-5 py-3.5 font-medium text-slate-100">
                    <code className="rounded bg-slate-900/90 px-1.5 py-0.5 font-mono text-sm text-cyan-200/90 ring-1 ring-slate-700/80">
                      {entry.tool_name}
                    </code>
                  </td>
                  <td className="px-5 py-3.5 text-right tabular-nums text-slate-400">{fmt(entry.calls)}</td>
                  <td className="px-5 py-3.5 text-right tabular-nums text-slate-400">{fmtBytes(entry.output_bytes)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>

        <div className="divide-y divide-slate-800/90 md:hidden">
          {win.tools.map((entry, idx) => (
            <div key={`${entry.tool_name}-${idx}`} className="p-4">
              <p className="mb-2 font-medium text-slate-100">
                <code className="rounded bg-slate-900/90 px-1.5 py-0.5 font-mono text-sm text-cyan-200/90 ring-1 ring-slate-700/80">
                  {entry.tool_name}
                </code>
              </p>
              <dl className="grid grid-cols-2 gap-x-4 gap-y-1.5 text-sm">
                <div>
                  <dt className="text-xs text-slate-500">Calls</dt>
                  <dd className="tabular-nums text-slate-300">{fmt(entry.calls)}</dd>
                </div>
                <div>
                  <dt className="text-xs text-slate-500">Output Size</dt>
                  <dd className="tabular-nums text-slate-300">{fmtBytes(entry.output_bytes)}</dd>
                </div>
              </dl>
            </div>
          ))}
        </div>

        {win.tools.length === 0 && (
          <div className="py-12 text-center text-sm text-slate-500">No tool usage recorded yet.</div>
        )}
      </div>
    </div>
  )
}
