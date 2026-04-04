import { Fragment, useCallback, useEffect, useState } from 'react'
import { Loader2, RefreshCw, Trash2 } from 'lucide-react'
import { api } from '../../api/client'
import { ghostPaths, unwrapKnowledgeList } from '../../api/ghostPaths'
import { gits } from '../../theme/gitsUi'

interface KnowledgeAccessGrant {
  agent_id?: string
  team_id?: string
  permission: string
}

interface KnowledgeRow {
  id: string
  title: string
  team_id?: string
  world_id?: string
  created_by?: string
  content?: string
  created_at?: string
  updated_at?: string
  access?: KnowledgeAccessGrant[]
}

function parseAccess(raw: unknown): KnowledgeAccessGrant[] | undefined {
  if (!Array.isArray(raw)) return undefined
  const out: KnowledgeAccessGrant[] = []
  for (const x of raw) {
    if (!x || typeof x !== 'object') continue
    const o = x as Record<string, unknown>
    const perm = String(o.permission ?? '')
    if (perm !== 'read' && perm !== 'write') continue
    out.push({
      permission: perm,
      agent_id: o.agent_id != null && String(o.agent_id) !== '' ? String(o.agent_id) : undefined,
      team_id: o.team_id != null && String(o.team_id) !== '' ? String(o.team_id) : undefined,
    })
  }
  return out.length ? out : undefined
}

function grantSubject(g: KnowledgeAccessGrant): string {
  if (g.team_id) return `team:${g.team_id}`
  if (g.agent_id) return `agent:${g.agent_id}`
  return '—'
}

function formatAccessSummary(access: KnowledgeAccessGrant[] | undefined): { read: string; write: string } {
  if (!access?.length) return { read: '—', write: '—' }
  const reads = access.filter((g) => g.permission === 'read').map(grantSubject)
  const writes = access.filter((g) => g.permission === 'write').map(grantSubject)
  return {
    read: reads.length ? reads.join(', ') : '—',
    write: writes.length ? writes.join(', ') : '—',
  }
}

function rowFromApi(r: Record<string, unknown>): KnowledgeRow {
  return {
    id: String(r.id ?? ''),
    title: String(r.title ?? ''),
    team_id: r.team_id != null ? String(r.team_id) : undefined,
    world_id: r.world_id != null ? String(r.world_id) : undefined,
    created_by: r.created_by != null ? String(r.created_by) : undefined,
    content: r.content != null ? String(r.content) : undefined,
    created_at: r.created_at != null ? String(r.created_at) : undefined,
    updated_at: r.updated_at != null ? String(r.updated_at) : undefined,
    access: parseAccess(r.access),
  }
}

export function KnowledgeTab() {
  const [rows, setRows] = useState<KnowledgeRow[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [expandedId, setExpandedId] = useState<string | null>(null)
  const [deletingId, setDeletingId] = useState<string | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    setError(null)
    const res = await api.get<unknown>(ghostPaths.knowledge())
    if (res.success && res.data !== undefined) {
      setRows(unwrapKnowledgeList(res.data).map(rowFromApi))
    } else {
      setError(res.error || 'Failed to load knowledge')
    }
    setLoading(false)
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const handleDelete = async (id: string) => {
    if (!window.confirm(`Delete knowledge ${id}?`)) return
    setDeletingId(id)
    const res = await api.delete(ghostPaths.knowledgeDetail(id))
    setDeletingId(null)
    if (res.success) {
      setRows((prev) => prev.filter((r) => r.id !== id))
      setExpandedId((e) => (e === id ? null : e))
    } else {
      window.alert(res.error || 'Delete failed')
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

  if (rows.length === 0) {
    return (
      <div className={`${gits.card} p-6 text-center text-sm text-slate-400`}>
        No knowledge entries.
        <button
          type="button"
          onClick={() => void load()}
          className="ml-3 text-cyan-400 underline hover:text-cyan-300"
        >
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
              <th className="px-5 py-3">Title</th>
              <th className="px-5 py-3">ID</th>
              <th className="px-5 py-3">Team</th>
              <th className="min-w-[200px] max-w-md px-5 py-3">Grants</th>
              <th className="px-5 py-3">Updated</th>
              <th className="px-5 py-3" />
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-800/80">
            {rows.map((row) => {
              const open = expandedId === row.id
              const { read: readGrants, write: writeGrants } = formatAccessSummary(row.access)
              return (
                <Fragment key={row.id}>
                  <tr className="hover:bg-cyan-950/20">
                    <td className="px-5 py-3 font-medium text-slate-100">{row.title}</td>
                    <td className="max-w-[120px] truncate px-5 py-3 font-mono text-xs text-slate-400">
                      {row.id}
                    </td>
                    <td className="px-5 py-3 text-xs text-slate-400">{row.team_id || '—'}</td>
                    <td className="max-w-md px-5 py-3 align-top text-xs leading-relaxed text-slate-400">
                      <div>
                        <span className="text-slate-500">Read:</span> {readGrants}
                      </div>
                      <div className="mt-0.5">
                        <span className="text-slate-500">Write:</span> {writeGrants}
                      </div>
                    </td>
                    <td className="whitespace-nowrap px-5 py-3 text-xs text-slate-500">
                      {row.updated_at ? new Date(row.updated_at).toLocaleString() : '—'}
                    </td>
                    <td className="px-5 py-3 text-right">
                      <button
                        type="button"
                        onClick={() => setExpandedId(open ? null : row.id)}
                        className="mr-2 text-xs text-cyan-400 hover:text-cyan-300 hover:underline"
                      >
                        {open ? 'Hide' : 'Content'}
                      </button>
                      <button
                        type="button"
                        disabled={deletingId === row.id}
                        onClick={() => void handleDelete(row.id)}
                        className="inline-flex items-center gap-1 text-xs text-red-500 hover:text-red-700 disabled:opacity-50"
                      >
                        {deletingId === row.id ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <Trash2 className="h-3.5 w-3.5" />
                        )}
                        Delete
                      </button>
                    </td>
                  </tr>
                  {open && (
                    <tr>
                      <td colSpan={6} className="border-t border-cyan-500/10 bg-slate-950/60 px-5 py-3">
                        <pre className="max-h-64 overflow-auto whitespace-pre-wrap text-xs text-slate-300">
                          {row.content || '(empty)'}
                        </pre>
                      </td>
                    </tr>
                  )}
                </Fragment>
              )
            })}
          </tbody>
        </table>
      </div>
    </div>
  )
}
