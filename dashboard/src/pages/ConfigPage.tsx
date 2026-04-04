import { useCallback, useEffect, useMemo, useState } from 'react'
import { Loader2 } from 'lucide-react'
import { Link } from 'react-router-dom'
import { gits } from '../theme/gitsUi'
import { useTabParam } from '../hooks/useTabParam'
import { ghostPaths, unwrapAgentsList } from '../api/ghostPaths'
import { apiGetJson } from '../api/client'
import { fetchWorkspaceRepos, workspaceRepoAction } from '../features/repos/repoApi'
import type { WorkspaceRepoEntry } from '../features/repos/types'
import {
  deleteDevtoolsSecret,
  listDevtoolsSecrets,
  upsertDevtoolsSecret,
  type DevtoolsSecretRow,
} from '../features/config/secretsApi'

const CONFIG_TABS = ['secrets', 'repos'] as const

function formatTs(iso: string): string {
  try {
    return new Date(iso).toLocaleString()
  } catch {
    return iso
  }
}

export default function ConfigPage() {
  const [tab, setTab] = useTabParam(CONFIG_TABS, 'secrets')

  return (
    <div>
      <div className="mb-6">
        <h1 className={gits.pageTitle}>Config</h1>
        <p className={gits.pageSub}>Operational settings. Scoped devtools secrets require PostgreSQL and an admin API key on Ghost.</p>
      </div>
      <div className={gits.tabBar}>
        <button
          type="button"
          className={`${gits.tabBtn} ${tab === 'secrets' ? gits.tabActive : gits.tabIdle}`}
          onClick={() => setTab('secrets')}
        >
          Secrets
        </button>
        <button
          type="button"
          className={`${gits.tabBtn} ${tab === 'repos' ? gits.tabActive : gits.tabIdle}`}
          onClick={() => setTab('repos')}
        >
          Repos
        </button>
      </div>
      {tab === 'secrets' ? <SecretsTab /> : null}
      {tab === 'repos' ? <ReposTab onGoToSecrets={() => setTab('secrets')} /> : null}
    </div>
  )
}

function SecretsTab() {
  const [rows, setRows] = useState<DevtoolsSecretRow[]>([])
  const [agents, setAgents] = useState<Record<string, unknown>[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [modalOpen, setModalOpen] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      const [sec, agData] = await Promise.all([
        listDevtoolsSecrets(),
        apiGetJson<unknown>(ghostPaths.agents()),
      ])
      setRows(sec)
      setAgents(unwrapAgentsList(agData))
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to load')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const teamOptions = useMemo(() => {
    const s = new Set<string>()
    for (const a of agents) {
      const tid = typeof a.team_id === 'string' ? a.team_id.trim() : ''
      if (tid) s.add(tid)
    }
    return [...s].sort()
  }, [agents])

  const agentOptions = useMemo(() => {
    return agents
      .map((a) => ({
        id: typeof a.id === 'string' ? a.id : '',
        name: typeof a.name === 'string' ? a.name : '',
      }))
      .filter((a) => a.id)
      .sort((x, y) => x.id.localeCompare(y.id))
  }, [agents])

  return (
    <div>
      {error ? (
        <div className="mb-4 rounded-lg border border-amber-500/30 bg-amber-950/40 px-4 py-3 text-sm text-amber-100/90">{error}</div>
      ) : null}
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <button type="button" className={gits.btnGhost} onClick={() => void load()} disabled={loading}>
          Refresh
        </button>
        <button type="button" className={gits.btnGhost} onClick={() => setModalOpen(true)}>
          Add secret
        </button>
      </div>
      <div className={`${gits.card} overflow-x-auto`}>
        <table className="w-full min-w-[720px] border-collapse text-sm text-slate-200">
          <thead>
            <tr className={gits.tableHead}>
              <th className="px-3 py-2">Scope</th>
              <th className="px-3 py-2">Key</th>
              <th className="px-3 py-2">Target</th>
              <th className="px-3 py-2">Masked</th>
              <th className="px-3 py-2">Updated</th>
              <th className="px-3 py-2 text-right">Actions</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-800/80">
            {loading ? (
              <tr>
                <td colSpan={6} className="px-3 py-6 text-center text-slate-500">
                  Loading…
                </td>
              </tr>
            ) : rows.length === 0 ? (
              <tr>
                <td colSpan={6} className="px-3 py-6 text-center text-slate-500">
                  No rows. Add a secret or confirm PostgreSQL and admin key are configured.
                </td>
              </tr>
            ) : (
              rows.map((r) => (
                <tr key={r.id} className={gits.tableRow}>
                  <td className="px-3 py-2 font-mono text-xs text-cyan-200/80">{r.scope}</td>
                  <td className="px-3 py-2 font-mono text-xs">{r.secret_key}</td>
                  <td className="px-3 py-2 text-slate-400">
                    {r.scope === 'team' ? r.team_id || '—' : r.scope === 'agent' ? r.agent_id || '—' : '—'}
                  </td>
                  <td className="px-3 py-2 font-mono text-xs text-slate-400">{r.masked_value}</td>
                  <td className="px-3 py-2 text-xs text-slate-500">{formatTs(r.updated_at)}</td>
                  <td className="px-3 py-2 text-right">
                    <button
                      type="button"
                      className="text-sm text-red-400/90 hover:text-red-300"
                      onClick={() => {
                        if (!confirm(`Delete secret ${r.secret_key} (${r.scope})?`)) return
                        void deleteDevtoolsSecret(r.id)
                          .then(() => load())
                          .catch((e) => setError(e instanceof Error ? e.message : 'Delete failed'))
                      }}
                    >
                      Delete
                    </button>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
      <p className="mt-4 text-xs text-slate-500">
        Team IDs are opaque strings stored on agents. Keys must match <span className="font-mono">[A-Z_][A-Z0-9_]*</span>. Values are never shown in full after save.
      </p>
      {modalOpen ? (
        <AddSecretModal
          teamOptions={teamOptions}
          agentOptions={agentOptions}
          onClose={() => setModalOpen(false)}
          onSaved={() => {
            setModalOpen(false)
            void load()
          }}
          onError={setError}
        />
      ) : null}
    </div>
  )
}

function ReposTab({ onGoToSecrets }: { onGoToSecrets: () => void }) {
  type AgentRepoRow = { id: string; name: string; repos: WorkspaceRepoEntry[]; err: string | null }
  const [rows, setRows] = useState<AgentRepoRow[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [deleting, setDeleting] = useState<{ agentId: string; repo: string } | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      const agData = await apiGetJson<unknown>(ghostPaths.agents())
      const agents = unwrapAgentsList(agData)
      const settled = await Promise.all(
        agents.map(async (a) => {
          const id = typeof a.id === 'string' ? a.id.trim() : ''
          const name = typeof a.name === 'string' ? a.name : ''
          if (!id) return { id: '', name: '', repos: [] as WorkspaceRepoEntry[], err: null as string | null }
          try {
            const repos = await fetchWorkspaceRepos(id)
            return { id, name, repos, err: null }
          } catch (e) {
            const msg = e instanceof Error ? e.message : String(e)
            return { id, name, repos: [] as WorkspaceRepoEntry[], err: msg }
          }
        }),
      )
      setRows(settled.filter((r) => r.id))
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to load')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const removeRepo = useCallback(
    async (agentId: string, repoName: string) => {
      if (
        !confirm(
          `Remove "${repoName}" from this agent's workspace? The local clone under repos/${repoName} will be deleted.`,
        )
      ) {
        return
      }
      setDeleting({ agentId, repo: repoName })
      setError(null)
      try {
        await workspaceRepoAction(agentId, repoName, 'remove')
        await load()
      } catch (e) {
        setError(e instanceof Error ? e.message : 'Remove failed')
      } finally {
        setDeleting(null)
      }
    },
    [load],
  )

  return (
    <div>
      <div className="mb-6 space-y-3 text-sm leading-relaxed text-slate-300">
        <p>
          Cloned GitHub workspaces live under{' '}
          <span className="font-mono text-slate-400">$AGENT_WORKSPACE/repos/&lt;name&gt;/</span>. The{' '}
          <span className="font-mono">devtools.github-repo</span> tool runs in the toolbox devtools sandbox; HTTPS push needs{' '}
          <span className="font-mono text-slate-400">GITHUB_TOKEN</span> / <span className="font-mono text-slate-400">GH_TOKEN</span> on the{' '}
          <strong className="font-normal text-slate-200">toolbox-devtools</strong> service (not only Ghost).
        </p>
        <p>
          Scoped tokens and per-agent secrets are managed under{' '}
          <button type="button" className={gits.linkCyan} onClick={onGoToSecrets}>
            Config → Secrets
          </button>
          . Use{' '}
          <Link to="/chat" className={gits.linkCyan}>
            Chat
          </Link>{' '}
          to clone, pull, push, and attach <span className="font-mono text-slate-400">repo_context</span> when the agent has the repo tool enabled.
        </p>
      </div>
      {error ? (
        <div className="mb-4 rounded-lg border border-amber-500/30 bg-amber-950/40 px-4 py-3 text-sm text-amber-100/90">{error}</div>
      ) : null}
      <div className="mb-4">
        <button type="button" className={gits.btnGhost} onClick={() => void load()} disabled={loading}>
          Refresh
        </button>
      </div>
      <div className={`${gits.card} overflow-x-auto`}>
        <table className="w-full min-w-[640px] border-collapse text-sm text-slate-200">
          <thead>
            <tr className={gits.tableHead}>
              <th className="px-3 py-2 text-left">Agent</th>
              <th className="px-3 py-2 text-left">Repos</th>
              <th className="px-3 py-2 text-right">Action</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-800/80">
            {loading ? (
              <tr>
                <td colSpan={3} className="px-3 py-6 text-center text-slate-500">
                  Loading…
                </td>
              </tr>
            ) : rows.length === 0 ? (
              <tr>
                <td colSpan={3} className="px-3 py-6 text-center text-slate-500">
                  No agents.
                </td>
              </tr>
            ) : (
              rows.map((r) => (
                <tr key={r.id} className={gits.tableRow}>
                  <td className="px-3 py-2">
                    <div className="font-mono text-xs text-cyan-200/80">{r.id}</div>
                    {r.name ? <div className="text-xs text-slate-500">{r.name}</div> : null}
                  </td>
                  <td className="max-w-xl px-3 py-2 text-xs text-slate-400">
                    {r.err ? (
                      <span className="text-amber-300/90" title={r.err}>
                        {r.err.length > 160 ? `${r.err.slice(0, 160)}…` : r.err}
                      </span>
                    ) : r.repos.length === 0 ? (
                      <span className="text-slate-500">None</span>
                    ) : (
                      <ul className="space-y-1.5">
                        {r.repos.map((repo) => {
                          const busy =
                            deleting?.agentId === r.id && deleting?.repo === repo.name
                          return (
                            <li
                              key={repo.name}
                              className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 font-mono"
                            >
                              <span className="min-w-0 flex-1 truncate text-slate-300" title={repo.name}>
                                {repo.name}
                                {repo.branch ? (
                                  <span className="text-slate-500"> ({repo.branch})</span>
                                ) : null}
                              </span>
                              <button
                                type="button"
                                disabled={deleting !== null}
                                onClick={() => void removeRepo(r.id, repo.name)}
                                className="shrink-0 text-red-400/90 hover:text-red-300 disabled:opacity-40"
                              >
                                {busy ? (
                                  <Loader2 className="inline h-3.5 w-3.5 animate-spin" aria-label="Deleting" />
                                ) : (
                                  'Delete'
                                )}
                              </button>
                            </li>
                          )
                        })}
                      </ul>
                    )}
                  </td>
                  <td className="px-3 py-2 text-right">
                    <Link to={`/chat?agent=${encodeURIComponent(r.id)}`} className={gits.linkCyan}>
                      Open in Chat
                    </Link>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </div>
  )
}

function AddSecretModal(props: {
  teamOptions: string[]
  agentOptions: { id: string; name: string }[]
  onClose: () => void
  onSaved: () => void
  onError: (msg: string | null) => void
}) {
  const [scope, setScope] = useState<'global' | 'team' | 'agent'>('agent')
  const [teamId, setTeamId] = useState('')
  const [agentId, setAgentId] = useState('')
  const [key, setKey] = useState('')
  const [value, setValue] = useState('')
  const [busy, setBusy] = useState(false)

  const submit = async () => {
    props.onError(null)
    setBusy(true)
    try {
      await upsertDevtoolsSecret({
        scope,
        team_id: scope === 'team' ? teamId.trim() : undefined,
        agent_id: scope === 'agent' ? agentId.trim() : undefined,
        key: key.trim(),
        value,
      })
      props.onSaved()
    } catch (e) {
      props.onError(e instanceof Error ? e.message : 'Save failed')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4 backdrop-blur-sm">
      <div className={`${gits.card} max-h-[90vh] w-full max-w-lg overflow-y-auto p-6`}>
        <h2 className="mb-4 text-lg font-semibold text-slate-100">Add / update secret</h2>
        <div className="space-y-4">
          <label className="block">
            <span className={gits.hudLabel}>Scope</span>
            <select
              className={`${gits.input} mt-1 w-full`}
              value={scope}
              onChange={(e) => setScope(e.target.value as 'global' | 'team' | 'agent')}
            >
              <option value="global">global</option>
              <option value="team">team</option>
              <option value="agent">agent</option>
            </select>
          </label>
          {scope === 'team' ? (
            <label className="block">
              <span className={gits.hudLabel}>Team ID</span>
              <input
                className={`${gits.input} mt-1 w-full font-mono text-sm`}
                list="config-team-ids"
                value={teamId}
                onChange={(e) => setTeamId(e.target.value)}
                placeholder="team id"
              />
              <datalist id="config-team-ids">
                {props.teamOptions.map((t) => (
                  <option key={t} value={t} />
                ))}
              </datalist>
            </label>
          ) : null}
          {scope === 'agent' ? (
            <label className="block">
              <span className={gits.hudLabel}>Agent</span>
              <select
                className={`${gits.input} mt-1 w-full font-mono text-sm`}
                value={agentId}
                onChange={(e) => setAgentId(e.target.value)}
              >
                <option value="">Select agent…</option>
                {props.agentOptions.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.id}
                    {a.name ? ` — ${a.name}` : ''}
                  </option>
                ))}
              </select>
            </label>
          ) : null}
          <label className="block">
            <span className={gits.hudLabel}>Key</span>
            <input
              className={`${gits.input} mt-1 w-full font-mono text-sm`}
              value={key}
              onChange={(e) => setKey(e.target.value)}
              placeholder="OPENAI_API_KEY"
            />
          </label>
          <label className="block">
            <span className={gits.hudLabel}>Value</span>
            <textarea
              className={`${gits.input} mt-1 min-h-[88px] w-full font-mono text-sm`}
              value={value}
              onChange={(e) => setValue(e.target.value)}
              placeholder="Secret value"
              autoComplete="off"
            />
          </label>
        </div>
        <div className="mt-6 flex justify-end gap-2">
          <button type="button" className={gits.btnGhostSm} onClick={props.onClose} disabled={busy}>
            Cancel
          </button>
          <button type="button" className={gits.btnGhost} onClick={() => void submit()} disabled={busy}>
            Save
          </button>
        </div>
      </div>
    </div>
  )
}
