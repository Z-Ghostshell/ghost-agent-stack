import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import {
  Filter,
  Loader2,
  MessageSquare,
  Play,
  RefreshCw,
  Square,
  Moon,
  Settings2,
  X,
} from "lucide-react";
import { ColumnPickerRow } from "../../components/ColumnPickerRow";
import { SearchableSelect } from "../../components/SearchableSelect";
import { api, apiGetText } from "../../api/client";
import { ghostPaths, unwrapAgentsList } from "../../api/ghostPaths";
import { useColumnVisibility } from "../../hooks/useColumnVisibility";
import { gits } from "../../theme/gitsUi";

const AGENT_TABLE_COLUMNS = [
  { id: "chat", label: "Chat" },
  { id: "name", label: "Name" },
  { id: "id", label: "ID" },
  { id: "status", label: "Status" },
  { id: "archetype", label: "Archetype" },
  { id: "team", label: "Team" },
  { id: "actions", label: "Actions" },
] as const;

const AGENT_COLUMNS_STORAGE = "gis-dashboard:columns:agents";

interface AgentRow {
  id: string;
  name?: string;
  status?: string;
  archetype?: string;
  team_id?: string;
  kind?: string;
  uptime?: string;
}

export function AgentsTab() {
  const [agents, setAgents] = useState<AgentRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [actingId, setActingId] = useState<string | null>(null);
  const [configAgentId, setConfigAgentId] = useState<string | null>(null);
  const [configText, setConfigText] = useState<string | null>(null);
  const [configLoading, setConfigLoading] = useState(false);
  const [configError, setConfigError] = useState<string | null>(null);
  const [titleSearch, setTitleSearch] = useState("");
  const [statusFilter, setStatusFilter] = useState("");
  const [archetypeFilter, setArchetypeFilter] = useState("");
  const [teamFilter, setTeamFilter] = useState("");
  const [kindFilter, setKindFilter] = useState("");

  const { isVisible, toggle, visibility } = useColumnVisibility(
    AGENT_COLUMNS_STORAGE,
    AGENT_TABLE_COLUMNS,
  );

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await api.get<unknown>(ghostPaths.agents());
      if (res.success && res.data !== undefined) {
        const raw = unwrapAgentsList(res.data);
        setAgents(
          raw.map((r) => ({
            id: String(r.id ?? ""),
            name: r.name != null ? String(r.name) : undefined,
            status: r.status != null ? String(r.status) : undefined,
            archetype: r.archetype != null ? String(r.archetype) : undefined,
            team_id: r.team_id != null ? String(r.team_id) : undefined,
            kind: r.kind != null ? String(r.kind) : undefined,
            uptime: r.uptime != null ? String(r.uptime) : undefined,
          })),
        );
      } else {
        setError(res.error || "Failed to load agents");
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const openConfig = useCallback(async (id: string, label: string) => {
    setConfigAgentId(id);
    setConfigText(null);
    setConfigError(null);
    setConfigLoading(true);
    const res = await apiGetText(ghostPaths.agentConfig(id));
    setConfigLoading(false);
    if (res.success && res.data !== undefined) {
      const t = res.data.trim();
      setConfigText(
        t.length > 0 ? res.data : `(config.md is empty for ${label})`,
      );
    } else {
      setConfigError(res.error || "Failed to load config");
    }
  }, []);

  const runAction = async (id: string, action: "start" | "stop" | "idle") => {
    setActingId(id);
    const res = await api.post(ghostPaths.agentAction(id, action));
    setActingId(null);
    if (res.success) {
      void load();
    } else {
      window.alert(res.error || `${action} failed`);
    }
  };

  const uniqueStatuses = [
    ...new Set(agents.map((a) => a.status).filter(Boolean)),
  ].sort() as string[];
  const uniqueArchetypes = [
    ...new Set(agents.map((a) => a.archetype).filter(Boolean)),
  ].sort() as string[];
  const uniqueTeams = [
    ...new Set(agents.map((a) => a.team_id).filter(Boolean)),
  ].sort() as string[];
  const uniqueKinds = [
    ...new Set(agents.map((a) => a.kind).filter(Boolean)),
  ].sort() as string[];

  const titleSearchLower = titleSearch.toLowerCase();
  const filtered = agents
    .filter((a) => {
      if (!titleSearch) return true;
      return (
        (a.name?.toLowerCase().includes(titleSearchLower) ?? false) ||
        a.id.toLowerCase().includes(titleSearchLower)
      );
    })
    .filter((a) => !statusFilter || a.status === statusFilter)
    .filter((a) => !archetypeFilter || a.archetype === archetypeFilter)
    .filter((a) => !teamFilter || a.team_id === teamFilter)
    .filter((a) => !kindFilter || a.kind === kindFilter);

  const hasActiveFilter =
    !!titleSearch ||
    !!statusFilter ||
    !!archetypeFilter ||
    !!teamFilter ||
    !!kindFilter;

  if (loading) {
    return (
      <div className="flex items-center justify-center py-16 text-slate-400">
        <Loader2 className="h-6 w-6 animate-spin" />
      </div>
    );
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
    );
  }

  if (agents.length === 0) {
    return (
      <div className={`${gits.card} p-6 text-center text-sm text-slate-400`}>
        No agents.
        <button
          type="button"
          onClick={() => void load()}
          className="ml-3 text-cyan-400 underline hover:text-cyan-300"
        >
          Refresh
        </button>
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <div className={`${gits.card} p-4`}>
        <div className="flex flex-wrap items-center gap-4">
          <div className="flex items-center gap-1.5 text-xs font-medium uppercase tracking-wider text-cyan-500/80">
            <Filter className="h-3.5 w-3.5" />
            <span>Filters</span>
          </div>

          <input
            type="text"
            value={titleSearch}
            onChange={(e) => setTitleSearch(e.target.value)}
            placeholder="Search name or ID…"
            className={`${gits.inputSm} min-w-[160px]`}
          />

          <SearchableSelect
            value={statusFilter}
            onChange={setStatusFilter}
            items={uniqueStatuses.map((s) => ({ value: s, title: s }))}
            allowEmpty
            emptyLabel="All statuses"
            className="min-w-[140px]"
            triggerClassName={gits.inputSm}
          />

          <SearchableSelect
            value={archetypeFilter}
            onChange={setArchetypeFilter}
            items={uniqueArchetypes.map((x) => ({ value: x, title: x }))}
            allowEmpty
            emptyLabel="All archetypes"
            className="min-w-[140px]"
            triggerClassName={gits.inputSm}
          />

          <SearchableSelect
            value={teamFilter}
            onChange={setTeamFilter}
            items={uniqueTeams.map((t) => ({ value: t, title: t }))}
            allowEmpty
            emptyLabel="All teams"
            className="min-w-[140px]"
            triggerClassName={gits.inputSm}
          />

          {uniqueKinds.length > 0 ? (
            <SearchableSelect
              value={kindFilter}
              onChange={setKindFilter}
              items={uniqueKinds.map((k) => ({ value: k, title: k }))}
              allowEmpty
              emptyLabel="All kinds"
              className="min-w-[120px]"
              triggerClassName={gits.inputSm}
            />
          ) : null}

          {hasActiveFilter && (
            <button
              type="button"
              onClick={() => {
                setTitleSearch("");
                setStatusFilter("");
                setArchetypeFilter("");
                setTeamFilter("");
                setKindFilter("");
              }}
              className="text-xs text-slate-500 underline transition-colors hover:text-cyan-200/90"
            >
              Clear filters
            </button>
          )}

          <div className="ml-auto flex items-center gap-3">
            <button
              type="button"
              onClick={() => void load()}
              className="inline-flex items-center gap-1.5 text-xs text-slate-500 transition-colors hover:text-cyan-200/90"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              Refresh
            </button>
            <span className="text-xs text-slate-400">
              {filtered.length} of {agents.length} shown
            </span>
          </div>
        </div>
        <ColumnPickerRow
          columns={AGENT_TABLE_COLUMNS}
          visibility={visibility}
          onToggle={toggle}
        />
      </div>

      <div className={`${gits.card} overflow-x-auto`}>
        <table className="w-full min-w-[640px] text-sm">
          <thead>
            <tr className={gits.tableHead}>
              {isVisible("chat") && (
                <th className="w-12 px-3 py-3 text-center">
                  <span className="sr-only">Chat</span>
                </th>
              )}
              {isVisible("name") && <th className="px-5 py-3">Name</th>}
              {isVisible("id") && <th className="px-5 py-3">ID</th>}
              {isVisible("status") && <th className="px-5 py-3">Status</th>}
              {isVisible("archetype") && (
                <th className="px-5 py-3">Archetype</th>
              )}
              {isVisible("team") && <th className="px-5 py-3">Team</th>}
              {isVisible("actions") && (
                <th className="px-5 py-3 text-right">Actions</th>
              )}
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-800/80">
            {filtered.map((a) => (
              <tr key={a.id} className="hover:bg-cyan-950/20">
                {isVisible("chat") && (
                  <td className="px-3 py-3 align-middle">
                    <Link
                      to={`/chat?agent=${encodeURIComponent(a.id)}`}
                      className="inline-flex rounded-md p-1.5 text-cyan-400/90 transition-colors hover:bg-cyan-950/50 hover:text-cyan-300"
                      title={`Open chat with ${a.name || a.id}`}
                      aria-label={`Open chat with ${a.name || a.id}`}
                    >
                      <MessageSquare className="h-4 w-4" />
                    </Link>
                  </td>
                )}
                {isVisible("name") && (
                  <td className="px-5 py-3">
                    <div className="flex items-center gap-2">
                      <span className="font-medium text-slate-100">
                        {a.name || "—"}
                      </span>
                      <button
                        type="button"
                        onClick={() => void openConfig(a.id, a.name || a.id)}
                        className="inline-flex shrink-0 rounded-md p-1 text-slate-500 transition-colors hover:bg-cyan-950/50 hover:text-cyan-300"
                        title="View config.md"
                        aria-label={`Config for ${a.name || a.id}`}
                      >
                        <Settings2 className="h-4 w-4" />
                      </button>
                    </div>
                  </td>
                )}
                {isVisible("id") && (
                  <td className="max-w-[140px] truncate px-5 py-3 font-mono text-xs text-slate-400">
                    {a.id}
                  </td>
                )}
                {isVisible("status") && (
                  <td className="px-5 py-3">
                    <span className="rounded border border-cyan-500/25 bg-slate-900/80 px-2 py-0.5 text-xs font-medium text-cyan-200/90">
                      {a.status || "—"}
                    </span>
                  </td>
                )}
                {isVisible("archetype") && (
                  <td className="px-5 py-3 text-xs text-slate-400">
                    {a.archetype || "—"}
                  </td>
                )}
                {isVisible("team") && (
                  <td className="px-5 py-3 font-mono text-xs text-slate-400">
                    {a.team_id || "—"}
                  </td>
                )}
                {isVisible("actions") && (
                  <td className="px-5 py-3">
                    <div className="flex flex-wrap justify-end gap-1.5">
                      <button
                        type="button"
                        disabled={actingId === a.id}
                        onClick={() => void runAction(a.id, "start")}
                        className="inline-flex items-center gap-1 rounded border border-green-500/35 bg-green-950/50 px-2 py-1 text-xs text-green-300 hover:bg-green-950/80 disabled:opacity-50"
                        title="Start"
                      >
                        <Play className="h-3 w-3" />
                        Start
                      </button>
                      <button
                        type="button"
                        disabled={actingId === a.id}
                        onClick={() => void runAction(a.id, "stop")}
                        className="inline-flex items-center gap-1 rounded border border-red-500/35 bg-red-950/50 px-2 py-1 text-xs text-red-300 hover:bg-red-950/80 disabled:opacity-50"
                        title="Stop"
                      >
                        <Square className="h-3 w-3" />
                        Stop
                      </button>
                      <button
                        type="button"
                        disabled={actingId === a.id}
                        onClick={() => void runAction(a.id, "idle")}
                        className="inline-flex items-center gap-1 rounded border border-amber-500/35 bg-amber-950/50 px-2 py-1 text-xs text-amber-200 hover:bg-amber-950/80 disabled:opacity-50"
                        title="Idle"
                      >
                        <Moon className="h-3 w-3" />
                        Idle
                      </button>
                    </div>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
        {filtered.length === 0 && (
          <div className="py-12 text-center text-sm text-slate-400">
            No agents match the current filters.
          </div>
        )}
      </div>

      {configAgentId && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 backdrop-blur-sm"
          onClick={() => setConfigAgentId(null)}
          role="presentation"
        >
          <div
            className="mx-4 flex max-h-[85vh] w-full max-w-2xl flex-col rounded-xl border border-cyan-500/25 bg-slate-950/95 shadow-[0_0_48px_-12px_rgba(34,211,238,0.35)]"
            onClick={(e) => e.stopPropagation()}
            role="dialog"
            aria-modal
            aria-labelledby="agent-config-title"
          >
            <div className="flex items-center justify-between border-b border-cyan-500/20 px-5 py-4">
              <h3
                id="agent-config-title"
                className="font-semibold text-slate-100"
              >
                Agent config{" "}
                <span className="font-mono text-xs font-normal text-cyan-400/90">
                  {configAgentId}
                </span>
              </h3>
              <button
                type="button"
                onClick={() => setConfigAgentId(null)}
                className="rounded-lg p-1 text-slate-400 transition-colors hover:bg-cyan-950/50 hover:text-cyan-200"
                aria-label="Close"
              >
                <X className="h-5 w-5" />
              </button>
            </div>
            <div className="overflow-y-auto p-5">
              {configLoading && (
                <div className="flex justify-center py-12 text-slate-400">
                  <Loader2 className="h-6 w-6 animate-spin" />
                </div>
              )}
              {configError && !configLoading && (
                <p className="text-sm text-red-400">{configError}</p>
              )}
              {configText != null && !configLoading && (
                <pre className="whitespace-pre-wrap font-mono text-xs leading-relaxed text-slate-300">
                  {configText}
                </pre>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
