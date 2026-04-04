import { useCallback, useEffect, useState } from 'react'
import { Loader2, RefreshCw, X } from 'lucide-react'
import { api } from '../../api/client'
import { ghostPaths, unwrapSkillsCatalog } from '../../api/ghostPaths'
import { gits } from '../../theme/gitsUi'

interface CatalogEntry {
  name: string
  description: string
}

export function SkillsTab() {
  const [catalog, setCatalog] = useState<CatalogEntry[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [detailName, setDetailName] = useState<string | null>(null)
  const [detail, setDetail] = useState<Record<string, unknown> | null>(null)
  const [detailLoading, setDetailLoading] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    setError(null)
    const res = await api.get<unknown>(ghostPaths.skillsCatalog())
    if (res.success && res.data !== undefined) {
      setCatalog(unwrapSkillsCatalog(res.data))
    } else {
      setError(res.error || 'Failed to load catalog')
    }
    setLoading(false)
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const openDetail = async (name: string) => {
    setDetailName(name)
    setDetail(null)
    setDetailLoading(true)
    const res = await api.get<Record<string, unknown>>(ghostPaths.skillCatalogDetail(name))
    if (res.success && res.data) {
      setDetail(res.data)
    } else {
      setDetail({ error: res.error || 'Failed to load' })
    }
    setDetailLoading(false)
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
      <div className={`${gits.card} p-6 text-center text-red-600`}>
        <p>{error}</p>
        <button
          type="button"
          onClick={() => void load()}
          className={gits.btnGhost}
        >
          Retry
        </button>
      </div>
    )
  }

  if (catalog.length === 0) {
    return (
      <div className={`${gits.card} p-6 text-center text-sm text-slate-400`}>
        Catalog is empty.
        <button type="button" onClick={() => void load()} className="ml-3 text-cyan-400 underline hover:text-cyan-300">
          Refresh
        </button>
      </div>
    )
  }

  return (
    <div className="space-y-4">
      <div className="flex justify-end">
        <button
          type="button"
          onClick={() => void load()}
          className="inline-flex items-center gap-1.5 text-xs text-slate-500 transition-colors hover:text-cyan-300"
        >
          <RefreshCw className="h-3.5 w-3.5" />
          Refresh
        </button>
      </div>

      <div className={`${gits.card} overflow-hidden`}>
        <table className="w-full text-sm">
          <thead>
            <tr className={gits.tableHead}>
              <th className="px-5 py-3">Name</th>
              <th className="px-5 py-3">Description</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-800/80">
            {catalog.map((row) => (
              <tr key={row.name} className="hover:bg-cyan-950/20">
                <td className="px-5 py-3">
                  <button
                    type="button"
                    onClick={() => void openDetail(row.name)}
                    className={`font-mono ${gits.linkCyan}`}
                  >
                    {row.name}
                  </button>
                </td>
                <td className="px-5 py-3 text-slate-400">{row.description || '—'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {detailName && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 backdrop-blur-sm"
          onClick={() => setDetailName(null)}
          role="presentation"
        >
          <div
            className="mx-4 flex max-h-[85vh] w-full max-w-3xl flex-col rounded-xl border border-cyan-500/25 bg-slate-950/95 shadow-[0_0_48px_-12px_rgba(34,211,238,0.35)]"
            onClick={(e) => e.stopPropagation()}
            role="dialog"
            aria-modal
          >
            <div className="flex items-center justify-between border-b border-cyan-500/20 px-5 py-4">
              <h3 className="font-semibold text-slate-100">
                Skill <span className="font-mono text-cyan-400">{detailName}</span>
              </h3>
              <button
                type="button"
                onClick={() => setDetailName(null)}
                className="rounded-lg p-1 text-slate-400 transition-colors hover:bg-cyan-950/50 hover:text-cyan-200"
              >
                <X className="h-5 w-5" />
              </button>
            </div>
            <div className="overflow-y-auto p-5">
              {detailLoading && (
                <div className="flex justify-center py-12 text-slate-400">
                  <Loader2 className="h-6 w-6 animate-spin" />
                </div>
              )}
              {detail && !detailLoading && (
                <pre className="overflow-x-auto text-xs text-slate-300">
                  {JSON.stringify(detail, null, 2)}
                </pre>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
