import { useCallback, useEffect, useState } from 'react'
import { Braces, Loader2, RefreshCw, Trash2 } from 'lucide-react'
import { api } from '../../api/client'
import { ghostPaths } from '../../api/ghostPaths'
import LlmViewerModal, { type LlmDebugData } from '../../components/LlmViewerModal'
import { gits } from '../../theme/gitsUi'

interface PromptItem {
  path: string
  agent_id?: string
  filename?: string
  updated_at?: string
}

export function PromptDebugTab() {
  const [items, setItems] = useState<PromptItem[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [selectedPath, setSelectedPath] = useState<string | null>(null)
  const [detail, setDetail] = useState<unknown>(null)
  const [detailLoading, setDetailLoading] = useState(false)
  const [keep, setKeep] = useState(20)
  const [truncating, setTruncating] = useState(false)
  const [llmPath, setLlmPath] = useState<string | null>(null)
  const [llmData, setLlmData] = useState<LlmDebugData | null>(null)
  const [llmRaw, setLlmRaw] = useState<unknown>(null)
  const [llmLoading, setLlmLoading] = useState(false)

  const loadList = useCallback(async () => {
    setLoading(true)
    setError(null)
    const res = await api.get<{ items?: PromptItem[]; total?: number }>(ghostPaths.promptsList(100))
    if (res.success && res.data) {
      setItems(Array.isArray(res.data.items) ? res.data.items : [])
      setTotal(typeof res.data.total === 'number' ? res.data.total : 0)
    } else {
      setError(res.error || 'Prompt list unavailable (enable paths.prompt_debug or GHOST_PROMPT_DEBUG_DIR on Ghost)')
    }
    setLoading(false)
  }, [])

  useEffect(() => {
    void loadList()
  }, [loadList])

  const openFile = async (path: string) => {
    setSelectedPath(path)
    setDetail(null)
    setDetailLoading(true)
    const res = await api.get<unknown>(ghostPaths.promptFile(path))
    if (res.success) {
      setDetail(res.data ?? null)
    } else {
      setDetail({ error: res.error })
    }
    setDetailLoading(false)
  }

  const openLlmView = async (path: string) => {
    setLlmPath(path)
    setLlmData(null)
    setLlmRaw(null)
    setLlmLoading(true)
    const res = await api.get<LlmDebugData>(ghostPaths.promptFile(path))
    setLlmLoading(false)
    if (res.success && res.data !== undefined) {
      setLlmData(res.data as LlmDebugData)
      setLlmRaw(res.data)
    } else {
      setLlmData(null)
      setLlmRaw({ error: res.error || 'Failed to load file' })
    }
  }

  const closeLlmView = () => {
    setLlmPath(null)
    setLlmData(null)
    setLlmRaw(null)
    setLlmLoading(false)
  }

  const truncate = async () => {
    setTruncating(true)
    const res = await api.post<{ deleted?: number; kept?: number }>(ghostPaths.promptsTruncate(keep))
    setTruncating(false)
    if (res.success) {
      void loadList()
      window.alert(`Truncated: deleted ${res.data?.deleted ?? '?'}, kept ${res.data?.kept ?? '?'}`)
    } else {
      window.alert(res.error || 'Truncate failed')
    }
  }

  if (loading && items.length === 0 && !error) {
    return (
      <div className="flex items-center justify-center py-16 text-slate-400">
        <Loader2 className="h-6 w-6 animate-spin" />
      </div>
    )
  }

  return (
    <div className="space-y-4">
      <div className={`${gits.card} flex flex-wrap items-end gap-4 p-4`}>
        <div>
          <label htmlFor="keep-n" className={`mb-1 block ${gits.hudLabel}`}>
            Keep newest N files (truncate rest)
          </label>
          <input
            id="keep-n"
            type="number"
            min={1}
            max={500}
            value={keep}
            onChange={(e) => setKeep(Number(e.target.value) || 1)}
            className={`w-28 ${gits.input}`}
          />
        </div>
        <button
          type="button"
          disabled={truncating}
          onClick={() => void truncate()}
          className="inline-flex items-center gap-1.5 rounded-lg border border-red-500/35 bg-red-950/50 px-3 py-2 text-sm text-red-300 hover:bg-red-950/80 disabled:opacity-50"
        >
          {truncating ? <Loader2 className="h-4 w-4 animate-spin" /> : <Trash2 className="h-4 w-4" />}
          Truncate
        </button>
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
        <div className={`${gits.card} border border-amber-500/30 bg-amber-950/40 p-4 text-sm text-amber-200`}>
          {error}
        </div>
      )}

      <div className="grid gap-4 md:grid-cols-2">
        <div className={gits.card}>
          <div className="border-b border-fuchsia-500/20 px-4 py-2 text-xs text-fuchsia-400/80">
            Files ({items.length} shown / {total} total)
          </div>
          <ul className="max-h-[480px] divide-y divide-slate-800/80 overflow-y-auto text-sm">
            {items.map((it) => (
              <li key={it.path} className="flex border-b border-slate-800/80">
                <button
                  type="button"
                  onClick={() => void openFile(it.path)}
                  className={`min-w-0 flex-1 px-4 py-2.5 text-left transition-colors hover:bg-fuchsia-950/30 ${
                    selectedPath === it.path ? 'bg-cyan-950/40' : ''
                  }`}
                >
                  <div className="font-mono text-xs text-cyan-300">{it.path}</div>
                  <div className="text-xs text-slate-500">{it.updated_at}</div>
                </button>
                <button
                  type="button"
                  onClick={() => void openLlmView(it.path)}
                  className="inline-flex shrink-0 flex-col items-center justify-center gap-0.5 border-l border-slate-800/80 px-3 py-2 text-[10px] font-medium uppercase tracking-wide text-fuchsia-400/90 transition-colors hover:bg-fuchsia-950/35 hover:text-fuchsia-300"
                  title="Structured LLM debug view"
                >
                  <Braces className="h-3.5 w-3.5" />
                  LLM-V
                </button>
              </li>
            ))}
          </ul>
        </div>
        <div className={gits.card}>
          <div className="border-b border-fuchsia-500/20 px-4 py-2 text-xs text-fuchsia-400/80">JSON</div>
          <div className="max-h-[480px] overflow-auto p-4">
            {detailLoading && (
              <div className="flex justify-center py-12 text-slate-400">
                <Loader2 className="h-6 w-6 animate-spin" />
              </div>
            )}
            {!detailLoading && detail !== null && (
              <pre className="text-xs text-slate-300">{JSON.stringify(detail, null, 2)}</pre>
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
    </div>
  )
}
