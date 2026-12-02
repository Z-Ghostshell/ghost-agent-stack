import { Fragment, useCallback, useEffect, useState } from "react";
import { Check, Copy, Filter, Loader2, RefreshCw, Trash2 } from "lucide-react";
import { ColumnPickerRow } from "../../components/ColumnPickerRow";
import { SearchableSelect } from "../../components/SearchableSelect";
import { api } from "../../api/client";
import { ghostPaths, unwrapKnowledgeList } from "../../api/ghostPaths";
import { useColumnVisibility } from "../../hooks/useColumnVisibility";
import { gits } from "../../theme/gitsUi";

const KNOWLEDGE_TABLE_COLUMNS = [
  { id: "title", label: "Title" },
  { id: "team", label: "Team" },
  { id: "permission", label: "Permission" },
  { id: "updated", label: "Updated" },
  { id: "actions", label: "Actions" },
] as const;

const KNOWLEDGE_COLUMNS_STORAGE = "gis-dashboard:columns:knowledge";

interface KnowledgeAccessGrant {
  agent_id?: string;
  team_id?: string;
  permission: string;
}

interface KnowledgeRow {
  id: string;
  title: string;
  team_id?: string;
  world_id?: string;
  owner_id?: string;
  created_by?: string;
  content?: string;
  created_at?: string;
  updated_at?: string;
  access?: KnowledgeAccessGrant[];
}

function parseAccess(raw: unknown): KnowledgeAccessGrant[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const out: KnowledgeAccessGrant[] = [];
  for (const x of raw) {
    if (!x || typeof x !== "object") continue;
    const o = x as Record<string, unknown>;
    const perm = String(o.permission ?? "");
    if (perm !== "read" && perm !== "write") continue;
    out.push({
      permission: perm,
      agent_id:
        o.agent_id != null && String(o.agent_id) !== ""
          ? String(o.agent_id)
          : undefined,
      team_id:
        o.team_id != null && String(o.team_id) !== ""
          ? String(o.team_id)
          : undefined,
    });
  }
  return out.length ? out : undefined;
}

function grantSubject(g: KnowledgeAccessGrant): string {
  if (g.team_id) return `team:${g.team_id}`;
  if (g.agent_id) return `agent:${g.agent_id}`;
  return "—";
}

function formatAccessSummary(access: KnowledgeAccessGrant[] | undefined): {
  read: string;
  write: string;
} {
  if (!access?.length) return { read: "—", write: "—" };
  const reads = access.filter((g) => g.permission === "read").map(grantSubject);
  const writes = access
    .filter((g) => g.permission === "write")
    .map(grantSubject);
  return {
    read: reads.length ? reads.join(", ") : "—",
    write: writes.length ? writes.join(", ") : "—",
  };
}

function formatOwnerLine(ownerId: string | undefined): string {
  if (ownerId && ownerId !== "") return `agent:${ownerId}`;
  return "—";
}

function rowFromApi(r: Record<string, unknown>): KnowledgeRow {
  return {
    id: String(r.id ?? ""),
    title: String(r.title ?? ""),
    team_id: r.team_id != null ? String(r.team_id) : undefined,
    world_id: r.world_id != null ? String(r.world_id) : undefined,
    owner_id:
      r.owner_id != null && String(r.owner_id) !== ""
        ? String(r.owner_id)
        : undefined,
    created_by: r.created_by != null ? String(r.created_by) : undefined,
    content: r.content != null ? String(r.content) : undefined,
    created_at: r.created_at != null ? String(r.created_at) : undefined,
    updated_at: r.updated_at != null ? String(r.updated_at) : undefined,
    access: parseAccess(r.access),
  };
}

export function KnowledgeTab() {
  const [rows, setRows] = useState<KnowledgeRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [titleSearch, setTitleSearch] = useState("");
  const [teamFilter, setTeamFilter] = useState("");
  const [worldFilter, setWorldFilter] = useState("");
  const [createdByFilter, setCreatedByFilter] = useState("");

  const { isVisible, toggle, visibility, visibleCount } = useColumnVisibility(
    KNOWLEDGE_COLUMNS_STORAGE,
    KNOWLEDGE_TABLE_COLUMNS,
  );

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    const res = await api.get<unknown>(ghostPaths.knowledge());
    if (res.success && res.data !== undefined) {
      setRows(unwrapKnowledgeList(res.data).map(rowFromApi));
    } else {
      setError(res.error || "Failed to load knowledge");
    }
    setLoading(false);
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const handleDelete = async (id: string) => {
    if (!window.confirm(`Delete knowledge ${id}?`)) return;
    setDeletingId(id);
    const res = await api.delete(ghostPaths.knowledgeDetail(id));
    setDeletingId(null);
    if (res.success) {
      setRows((prev) => prev.filter((r) => r.id !== id));
      setExpandedId((e) => (e === id ? null : e));
    } else {
      window.alert(res.error || "Delete failed");
    }
  };

  const uniqueTeams = [
    ...new Set(rows.map((r) => r.team_id).filter(Boolean)),
  ].sort() as string[];
  const uniqueWorlds = [
    ...new Set(rows.map((r) => r.world_id).filter(Boolean)),
  ].sort() as string[];
  const uniqueCreatedBy = [
    ...new Set(rows.map((r) => r.created_by).filter(Boolean)),
  ].sort() as string[];

  const titleSearchLower = titleSearch.toLowerCase();
  const filtered = rows
    .filter(
      (r) => !titleSearch || r.title.toLowerCase().includes(titleSearchLower),
    )
    .filter((r) => !teamFilter || r.team_id === teamFilter)
    .filter((r) => !worldFilter || r.world_id === worldFilter)
    .filter((r) => !createdByFilter || r.created_by === createdByFilter);

  const hasActiveFilter =
    !!titleSearch || !!teamFilter || !!worldFilter || !!createdByFilter;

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
            placeholder="Search title…"
            className={`${gits.inputSm} min-w-[160px]`}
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

          <SearchableSelect
            value={worldFilter}
            onChange={setWorldFilter}
            items={uniqueWorlds.map((w) => ({ value: w, title: w }))}
            allowEmpty
            emptyLabel="All worlds"
            className="min-w-[140px]"
            triggerClassName={gits.inputSm}
          />

          <SearchableSelect
            value={createdByFilter}
            onChange={setCreatedByFilter}
            items={uniqueCreatedBy.map((c) => ({ value: c, title: c }))}
            allowEmpty
            emptyLabel="All creators"
            className="min-w-[140px]"
            triggerClassName={gits.inputSm}
          />

          {hasActiveFilter && (
            <button
              type="button"
              onClick={() => {
                setTitleSearch("");
                setTeamFilter("");
                setWorldFilter("");
                setCreatedByFilter("");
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
              {filtered.length} of {rows.length} shown
            </span>
          </div>
        </div>
        <ColumnPickerRow
          columns={KNOWLEDGE_TABLE_COLUMNS}
          visibility={visibility}
          onToggle={toggle}
        />
      </div>

      <div className={`${gits.card} overflow-hidden`}>
        <table className="w-full text-sm">
          <thead>
            <tr className={gits.tableHead}>
              {isVisible("title") && <th className="px-5 py-3">Title</th>}
              {isVisible("team") && <th className="px-5 py-3">Team</th>}
              {isVisible("permission") && (
                <th className="min-w-[200px] max-w-md px-5 py-3">Permission</th>
              )}
              {isVisible("updated") && <th className="px-5 py-3">Updated</th>}
              {isVisible("actions") && <th className="px-5 py-3" />}
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-800/80">
            {filtered.map((row) => {
              const open = expandedId === row.id;
              const { read: readGrants, write: writeGrants } =
                formatAccessSummary(row.access);
              return (
                <Fragment key={row.id}>
                  <tr className="hover:bg-cyan-950/20">
                    {isVisible("title") && (
                      <td className="max-w-[min(100vw,28rem)] px-5 py-3 align-top">
                        <div className="font-medium text-slate-100">
                          {row.title}
                        </div>
                        <div className="mt-1 flex min-w-0 items-center gap-1.5">
                          <span
                            className="min-w-0 truncate font-mono text-[11px] text-slate-400"
                            title={row.id}
                          >
                            {row.id}
                          </span>
                          <button
                            type="button"
                            title="Copy ID"
                            onClick={() => {
                              void navigator.clipboard.writeText(row.id);
                              setCopiedId(row.id);
                              window.setTimeout(() => setCopiedId(null), 1500);
                            }}
                            className="shrink-0 rounded p-0.5 text-slate-400 transition-colors hover:text-cyan-200/90"
                          >
                            {copiedId === row.id ? (
                              <Check
                                className="h-3.5 w-3.5 text-green-400"
                                aria-hidden
                              />
                            ) : (
                              <Copy className="h-3.5 w-3.5" aria-hidden />
                            )}
                          </button>
                        </div>
                      </td>
                    )}
                    {isVisible("team") && (
                      <td className="px-5 py-3 text-xs text-slate-400">
                        {row.team_id || "—"}
                      </td>
                    )}
                    {isVisible("permission") && (
                      <td className="max-w-md px-5 py-3 align-top text-xs leading-relaxed text-slate-400">
                        <div>
                          <span className="text-slate-500">Owner:</span>{" "}
                          {formatOwnerLine(row.owner_id)}
                        </div>
                        <div className="mt-0.5 break-words">
                          <span className="text-slate-500">Read:</span>{" "}
                          {readGrants}
                          <span className="text-slate-600"> · </span>
                          <span className="text-slate-500">Write:</span>{" "}
                          {writeGrants}
                        </div>
                      </td>
                    )}
                    {isVisible("updated") && (
                      <td className="whitespace-nowrap px-5 py-3 text-xs text-slate-500">
                        {row.updated_at
                          ? new Date(row.updated_at).toLocaleString()
                          : "—"}
                      </td>
                    )}
                    {isVisible("actions") && (
                      <td className="px-5 py-3 text-right">
                        <button
                          type="button"
                          onClick={() => setExpandedId(open ? null : row.id)}
                          className="mr-2 text-xs text-cyan-400 hover:text-cyan-300 hover:underline"
                        >
                          {open ? "Hide" : "Content"}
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
                    )}
                  </tr>
                  {open && (
                    <tr>
                      <td
                        colSpan={Math.max(1, visibleCount)}
                        className="border-t border-cyan-500/10 bg-slate-950/60 px-5 py-3"
                      >
                        <pre className="max-h-64 overflow-auto whitespace-pre-wrap text-xs text-slate-300">
                          {row.content || "(empty)"}
                        </pre>
                      </td>
                    </tr>
                  )}
                </Fragment>
              );
            })}
          </tbody>
        </table>
        {filtered.length === 0 && (
          <div className="py-12 text-center text-sm text-slate-400">
            No knowledge entries match the current filters.
          </div>
        )}
      </div>
    </div>
  );
}
