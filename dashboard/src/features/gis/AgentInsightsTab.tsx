import { useCallback, useEffect, useState } from 'react'
import { Loader2, RefreshCw } from 'lucide-react'
import { apiGetText, apiGet } from '../../api/client'
import { ghostPaths, unwrapAgentsList } from '../../api/ghostPaths'
import { gits } from '../../theme/gitsUi'

const SECTIONS: { key: string; label: string; path: (id: string) => string }[] = [
  { key: 'briefing', label: 'Briefing', path: (id) => ghostPaths.agentBriefing(id) },
  { key: 'tools', label: 'Tools', path: (id) => ghostPaths.toolsBrief(id) },
  { key: 'skills', label: 'Skills', path: (id) => ghostPaths.skillsBrief(id) },
  { key: 'knowledge', label: 'Knowledge', path: (id) => ghostPaths.knowledgeBrief(id) },
  { key: 'tasks', label: 'Tasks', path: (id) => ghostPaths.tasksBrief(id) },
  { key: 'memory', label: 'Memory', path: (id) => ghostPaths.memoryBrief(id) },
]

interface AgentOption {
  id: string
  name?: string
  status?: string
}

export function AgentInsightsTab() {
  const [agents, setAgents] = useState<AgentOption[]>([])
  const [agentId, setAgentId] = useState('')
  const [loadingList, setLoadingList] = useState(true)
  const [sections, setSections] = useState<Record<string, string>>({})
  const [loadingBrief, setLoadingBrief] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const loadAgents = useCallback(async () => {
    setLoadingList(true)
    setError(null)
    const res = await apiGet<unknown>(ghostPaths.agents())
    if (res.success && res.data !== undefined) {
      const raw = unwrapAgentsList(res.data)
      const opts = raw.map((r) => ({
        id: String(r.id ?? ''),
        name: r.name != null ? String(r.name) : undefined,
        status: r.status != null ? String(r.status) : undefined,
      }))
      setAgents(opts)
      setAgentId((prev) => prev || opts[0]?.id || '')
    } else {
      setError(res.error || 'Failed to load agents')
    }
    setLoadingList(false)
  }, [])

  useEffect(() => {
    void loadAgents()
  }, [loadAgents])

  const fetchBriefs = useCallback(async (id: string) => {
    if (!id) return
    setLoadingBrief(true)
    setError(null)
    const next: Record<string, string> = {}
    await Promise.all(
      SECTIONS.map(async ({ key, path }) => {
        const res = await apiGetText(path(id))
        next[key] = res.success && res.data !== undefined ? res.data : res.error || '(error)'
      }),
    )
    setSections(next)
    setLoadingBrief(false)
  }, [])

  useEffect(() => {
    if (agentId) void fetchBriefs(agentId)
  }, [agentId, fetchBriefs])

  if (loadingList) {
    return (
      <div className="flex items-center justify-center py-16 text-slate-400">
        <Loader2 className="h-6 w-6 animate-spin" />
      </div>
    )
  }

  if (error && agents.length === 0) {
    return (
      <div className={`${gits.card} p-6 text-center text-red-600`}>
        <p>{error}</p>
        <button
          type="button"
          onClick={() => void loadAgents()}
          className={gits.btnGhost}
        >
          Retry
        </button>
      </div>
    )
  }

  return (
    <div className="space-y-4">
      <div className={`${gits.card} flex flex-wrap items-end gap-4 p-4`}>
        <div className="min-w-[200px] flex-1">
          <label htmlFor="insight-agent" className={`mb-1 block ${gits.hudLabel}`}>
            Agent
          </label>
          <select
            id="insight-agent"
            value={agentId}
            onChange={(e) => setAgentId(e.target.value)}
            className={`w-full ${gits.input}`}
          >
            {agents.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name ? `${a.name} (${a.id})` : a.id}
              </option>
            ))}
          </select>
        </div>
        <button
          type="button"
          onClick={() => void fetchBriefs(agentId)}
          disabled={loadingBrief || !agentId}
          className={`inline-flex items-center gap-1.5 ${gits.btnGhostSm} disabled:opacity-50`}
        >
          {loadingBrief ? <Loader2 className="h-4 w-4 animate-spin" /> : <RefreshCw className="h-4 w-4" />}
          Refresh briefs
        </button>
      </div>

      {agentId && (
        <div className="space-y-4">
          {SECTIONS.map(({ key, label }) => (
            <div key={key} className={gits.card}>
              <div className="border-b border-cyan-500/15 px-4 py-2 text-xs font-semibold uppercase tracking-wider text-cyan-500/80">
                {label}
              </div>
              <pre className="max-h-80 overflow-auto whitespace-pre-wrap p-4 text-xs text-slate-300">
                {loadingBrief && sections[key] === undefined ? '…' : (sections[key] ?? '—')}
              </pre>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
