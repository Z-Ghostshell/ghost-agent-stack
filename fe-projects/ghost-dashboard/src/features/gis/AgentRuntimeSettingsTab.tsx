import { useCallback, useEffect, useRef, useState } from "react";
import { Bug, CheckCircle2, Loader2, RefreshCw, Save } from "lucide-react";
import { api } from "../../api/client";
import { ghostPaths, unwrapAgentsList } from "../../api/ghostPaths";
import { SearchableAgentSelect } from "../../components/SearchableAgentSelect";
import { gits } from "../../theme/gitsUi";

interface AgentRow {
  id: string;
  name?: string;
}

interface RuntimeDebugBody {
  agent_id: string;
  deep_debug_enabled: boolean;
  tables_allowlist: string[];
  max_bundle_bytes: number;
  redact_secrets: boolean;
  created_at?: string;
  updated_at?: string;
}

/** Kept in sync with `internal/actionenv` knownGhostTables / DefaultAllowlist. */
const EXPORTABLE_TABLES: { id: string; label: string; hint: string }[] = [
  { id: "agents", label: "agents", hint: "Agent row for this id" },
  { id: "memories", label: "memories", hint: "Rolling memory log" },
  { id: "agent_skills", label: "agent_skills", hint: "Acquired skills" },
  { id: "tasks", label: "tasks", hint: "Tasks where owner is this agent" },
  {
    id: "knowledge",
    label: "knowledge",
    hint: "Knowledge visible to or owned by agent",
  },
  {
    id: "knowledge_access",
    label: "knowledge_access",
    hint: "ACL rows for knowledge",
  },
  { id: "schedules", label: "schedules", hint: "Schedules for this agent" },
];

function fullSelectionAllTrue(): Record<string, boolean> {
  return Object.fromEntries(EXPORTABLE_TABLES.map((t) => [t.id, true]));
}

function formatTableExportList(
  useDefaults: boolean,
  selection: Record<string, boolean>,
): string {
  if (useDefaults) {
    return `Server default set (${EXPORTABLE_TABLES.length} tables: ${EXPORTABLE_TABLES.map((t) => t.id).join(", ")})`;
  }
  const picked = EXPORTABLE_TABLES.filter((t) => selection[t.id]).map(
    (t) => t.id,
  );
  return picked.length > 0 ? picked.join(", ") : "—";
}

function formatWhen(iso: string | undefined) {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString();
}

/** Agents that currently have `deep_debug_enabled` in Postgres. */
interface DeepDebugRow {
  id: string;
  name?: string;
  updated_at?: string;
}

export function AgentRuntimeSettingsTab() {
  const [agents, setAgents] = useState<AgentRow[]>([]);
  const [listLoading, setListLoading] = useState(true);
  const [listError, setListError] = useState<string | null>(null);

  const [deepRows, setDeepRows] = useState<DeepDebugRow[]>([]);
  const [deepTableLoading, setDeepTableLoading] = useState(false);
  const [deepTableError, setDeepTableError] = useState<string | null>(null);

  const formSectionRef = useRef<HTMLDivElement>(null);

  const [agentId, setAgentId] = useState<string>("");
  const [loadError, setLoadError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [loadOk, setLoadOk] = useState(false);

  const [deepEnabled, setDeepEnabled] = useState(false);
  const [redactSecrets, setRedactSecrets] = useState(true);
  const [maxBytes, setMaxBytes] = useState(0);
  /** `true` = store `[]` and use server default set (all tables above). */
  const [tablesUseDefaults, setTablesUseDefaults] = useState(true);
  const [tableSelection, setTableSelection] = useState<Record<string, boolean>>(
    () => fullSelectionAllTrue(),
  );
  const [serverTimes, setServerTimes] = useState<string | null>(null);
  /** Shown briefly after a successful save so the saved agent + settings are easy to spot. */
  const [justSaved, setJustSaved] = useState(false);

  const loadAgents = useCallback(async () => {
    setListLoading(true);
    setListError(null);
    try {
      const res = await api.get<unknown>(ghostPaths.agents());
      if (res.success && res.data !== undefined) {
        const raw = unwrapAgentsList(res.data);
        setAgents(
          raw.map((r) => ({
            id: String(r.id ?? ""),
            name: r.name != null ? String(r.name) : undefined,
          })),
        );
      } else {
        setListError(res.error || "Failed to load agents");
      }
    } finally {
      setListLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadAgents();
  }, [loadAgents]);

  const loadDeepDebugTable = useCallback(async (list: AgentRow[]) => {
    if (list.length === 0) {
      setDeepRows([]);
      return;
    }
    setDeepTableLoading(true);
    setDeepTableError(null);
    try {
      const results = await Promise.all(
        list.map(async (a): Promise<DeepDebugRow | null> => {
          const res = await api.get<RuntimeDebugBody>(
            ghostPaths.agentRuntimeDebug(a.id),
          );
          if (
            !res.success ||
            res.data === undefined ||
            !res.data.deep_debug_enabled
          ) {
            return null;
          }
          return {
            id: a.id,
            name: a.name,
            updated_at: res.data.updated_at,
          };
        }),
      );
      setDeepRows(results.flatMap((r) => (r ? [r] : [])));
    } catch {
      setDeepTableError("Could not list agents with deep debug enabled.");
      setDeepRows([]);
    } finally {
      setDeepTableLoading(false);
    }
  }, []);

  useEffect(() => {
    if (agents.length > 0) {
      void loadDeepDebugTable(agents);
    } else {
      setDeepRows([]);
    }
  }, [agents, loadDeepDebugTable]);

  const loadSettings = useCallback(async (id: string) => {
    if (!id) return;
    setLoadError(null);
    setLoadOk(false);
    setServerTimes(null);
    const res = await api.get<RuntimeDebugBody>(
      ghostPaths.agentRuntimeDebug(id),
    );
    if (!res.success || res.data === undefined) {
      setLoadError(
        res.error || "Failed to load settings (is Postgres enabled?)",
      );
      return;
    }
    const d = res.data;
    setDeepEnabled(!!d.deep_debug_enabled);
    setRedactSecrets(d.redact_secrets !== false);
    setMaxBytes(
      typeof d.max_bundle_bytes === "number" ? d.max_bundle_bytes : 0,
    );
    const list = d.tables_allowlist ?? [];
    if (list.length === 0) {
      setTablesUseDefaults(true);
      setTableSelection(fullSelectionAllTrue());
    } else {
      setTablesUseDefaults(false);
      const sel: Record<string, boolean> = {};
      for (const t of EXPORTABLE_TABLES) {
        sel[t.id] = list.includes(t.id);
      }
      setTableSelection(sel);
    }
    if (d.created_at || d.updated_at) {
      setServerTimes(
        `Created ${d.created_at ?? "—"} · Updated ${d.updated_at ?? "—"}`,
      );
    }
    setLoadOk(true);
  }, []);

  useEffect(() => {
    if (agentId) {
      void loadSettings(agentId);
    } else {
      setLoadOk(false);
      setLoadError(null);
    }
    setJustSaved(false);
  }, [agentId, loadSettings]);

  useEffect(() => {
    if (!justSaved) return;
    const t = window.setTimeout(() => setJustSaved(false), 8000);
    return () => window.clearTimeout(t);
  }, [justSaved]);

  const goToAgent = useCallback(
    (id: string) => {
      if (id === agentId) {
        void loadSettings(id);
      } else {
        setAgentId(id);
      }
      requestAnimationFrame(() => {
        formSectionRef.current?.scrollIntoView({
          behavior: "smooth",
          block: "start",
        });
      });
    },
    [agentId, loadSettings],
  );

  const save = async () => {
    if (!agentId) return;
    let tables: string[] = [];
    if (tablesUseDefaults) {
      tables = [];
    } else {
      tables = EXPORTABLE_TABLES.filter((t) => tableSelection[t.id]).map(
        (t) => t.id,
      );
      if (tables.length === 0) {
        window.alert(
          'Choose at least one table, or switch back to "Server default".',
        );
        return;
      }
    }
    setSaving(true);
    setLoadError(null);
    const body: RuntimeDebugBody = {
      agent_id: agentId,
      deep_debug_enabled: deepEnabled,
      tables_allowlist: tables,
      max_bundle_bytes: maxBytes,
      redact_secrets: redactSecrets,
    };
    const res = await api.put<RuntimeDebugBody>(
      ghostPaths.agentRuntimeDebug(agentId),
      body,
    );
    setSaving(false);
    if (!res.success || res.data === undefined) {
      setLoadError(res.error || "Save failed");
      return;
    }
    setJustSaved(true);
    void (async () => {
      await loadSettings(agentId);
      await loadDeepDebugTable(agents);
    })();
  };

  if (listLoading) {
    return (
      <div className="flex items-center justify-center py-16 text-slate-400">
        <Loader2 className="h-6 w-6 animate-spin" />
      </div>
    );
  }

  if (listError) {
    return (
      <div className={`${gits.card} p-6 text-center text-red-600`}>
        <p>{listError}</p>
      </div>
    );
  }

  if (agents.length === 0) {
    return (
      <div className={`${gits.card} p-6 text-center text-slate-400`}>
        No agents. Create an agent first.
        <button
          type="button"
          onClick={() => void loadAgents()}
          className="ml-3 text-cyan-400 underline"
        >
          Refresh
        </button>
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <p className="text-sm text-slate-400">
        Pick an agent, then create or update its{" "}
        <strong className="text-slate-200">one</strong> row of runtime settings.
        When <strong className="text-amber-200/90">Deep debug</strong> is on,
        GitS may write richer <span className="text-slate-300">action-env</span>{" "}
        captures (DB + workspace) under the prompt debug root ({" "}
        <code className="text-slate-500">agent-environment/…</code> next to{" "}
        <code className="text-slate-500">llm/</code>) on inbox think–act runs
        when that root is set; in addition to normal prompt debug.
      </p>

      <div className={`${gits.card} overflow-x-auto p-4`}>
        <div className="mb-3 flex items-center justify-between gap-2">
          <h2 className="text-sm font-medium text-slate-200">
            Agents with action-env deep debug enabled
          </h2>
          <button
            type="button"
            onClick={() => void loadDeepDebugTable(agents)}
            disabled={deepTableLoading}
            className="inline-flex items-center gap-1.5 text-xs text-slate-500 transition-colors hover:text-cyan-300 disabled:opacity-50"
            title="Rescan all agents"
          >
            {deepTableLoading ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <RefreshCw className="h-3.5 w-3.5" />
            )}
            Refresh
          </button>
        </div>
        {deepTableError && (
          <p className="mb-2 text-sm text-amber-600/90">{deepTableError}</p>
        )}
        {deepTableLoading && deepRows.length === 0 && !deepTableError ? (
          <div className="flex items-center gap-2 py-8 text-slate-500">
            <Loader2 className="h-4 w-4 animate-spin" />
            <span className="text-sm">Scanning agents…</span>
          </div>
        ) : (
          <table className="w-full min-w-[480px] text-left text-sm">
            <thead>
              <tr className={gits.tableHead}>
                <th className="px-3 py-2">Name</th>
                <th className="px-3 py-2">ID</th>
                <th className="px-3 py-2">Setting updated</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/80">
              {deepRows.length === 0 ? (
                <tr>
                  <td
                    colSpan={3}
                    className="px-3 py-6 text-center text-slate-500"
                  >
                    No agents have deep debug enabled. Turn it on below for an
                    agent and save.
                  </td>
                </tr>
              ) : (
                deepRows.map((r) => (
                  <tr
                    key={r.id}
                    role="button"
                    tabIndex={0}
                    onClick={() => goToAgent(r.id)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        goToAgent(r.id);
                      }
                    }}
                    className={`${gits.tableRow} cursor-pointer ${
                      agentId === r.id ? "bg-cyan-950/35" : ""
                    }`}
                  >
                    <td className="px-3 py-2.5 font-medium text-slate-200">
                      {r.name || "—"}
                    </td>
                    <td className="px-3 py-2.5 font-mono text-xs text-slate-400">
                      {r.id}
                    </td>
                    <td className="px-3 py-2.5 text-xs text-slate-500">
                      {formatWhen(r.updated_at)}
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        )}
        <p className="mt-2 text-xs text-slate-500">
          Click a row to select that agent and open the editor below.
        </p>
      </div>

      <div
        ref={formSectionRef}
        id="agent-runtime-form"
        className={`${gits.card} space-y-4 p-5 scroll-mt-4`}
      >
        <div className="flex flex-col gap-2 sm:flex-row sm:items-end sm:gap-4">
          <div className="min-w-0 flex-1">
            <label htmlFor="agent-select" className={gits.hudLabel}>
              Agent
            </label>
            <SearchableAgentSelect
              id="agent-select"
              value={agentId}
              onChange={setAgentId}
              items={agents.map((a) => ({ id: a.id, name: a.name }))}
              allowEmpty
              emptyLabel="Select an agent…"
              className="mt-1 w-full"
              triggerClassName="w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 text-sm text-slate-100 focus:border-cyan-400 focus:outline-none focus:ring-1 focus:ring-cyan-500/35"
            />
          </div>
          <button
            type="button"
            disabled={!agentId || saving}
            onClick={() => void save()}
            className="inline-flex items-center justify-center gap-2 rounded-lg border border-amber-500/40 bg-amber-950/40 px-4 py-2 text-sm font-medium text-amber-100 shadow-[0_0_20px_-6px_rgba(245,158,11,0.3)] hover:border-amber-400/60 disabled:opacity-40"
          >
            {saving ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <Save className="h-4 w-4" />
            )}
            Save for this agent
          </button>
        </div>

        {loadError && <p className="text-sm text-red-400">{loadError}</p>}

        {agentId && loadOk && (
          <div
            className={`space-y-3 rounded-xl border px-4 py-3 ${
              justSaved
                ? "border-emerald-500/35 bg-emerald-950/20 shadow-[0_0_24px_-10px_rgba(52,211,153,0.25)]"
                : "border-cyan-500/20 bg-slate-900/40"
            }`}
          >
            {justSaved && (
              <p className="flex items-center gap-2 text-sm font-medium text-emerald-300/95">
                <CheckCircle2 className="h-4 w-4 shrink-0" />
                Settings saved. Committed state for this agent is shown below.
              </p>
            )}
            <h3 className="text-xs font-semibold uppercase tracking-[0.15em] text-cyan-500/80">
              Committed settings
            </h3>
            <div className="space-y-2 text-sm text-slate-200">
              <p>
                <span className="text-slate-500">Agent</span>{" "}
                <span className="font-medium text-slate-100">
                  {(() => {
                    const a = agents.find((x) => x.id === agentId);
                    return a?.name ? `${a.name} · ` : "";
                  })()}
                  <span className="font-mono text-cyan-200/90">{agentId}</span>
                </span>
              </p>
              <p>
                <span className="text-slate-500">Action-env deep debug</span>{" "}
                {deepEnabled ? (
                  <span className="inline-flex items-center gap-1.5 font-medium text-amber-200">
                    <Bug className="h-4 w-4" />
                    Enabled for this agent
                  </span>
                ) : (
                  <span className="text-slate-400">Off</span>
                )}
              </p>
              <p>
                <span className="text-slate-500">
                  Redact secrets in exports
                </span>{" "}
                <span className="text-slate-300">
                  {redactSecrets ? "Yes" : "No"}
                </span>
              </p>
              <p>
                <span className="text-slate-500">Max bundle bytes</span>{" "}
                <span className="font-mono text-slate-300">
                  {maxBytes === 0 ? "0 (server default cap)" : maxBytes}
                </span>
              </p>
              <p>
                <span className="text-slate-500">DB tables in export</span>
                <span className="mt-0.5 block text-xs text-slate-400 leading-relaxed">
                  {formatTableExportList(tablesUseDefaults, tableSelection)}
                </span>
              </p>
            </div>
            {serverTimes && (
              <p className="text-xs text-slate-500">{serverTimes}</p>
            )}
          </div>
        )}

        {agentId && loadOk && (
          <>
            <label className="flex cursor-pointer items-center gap-2 text-sm text-slate-200">
              <input
                type="checkbox"
                className="rounded border-slate-600"
                checked={deepEnabled}
                onChange={(e) => setDeepEnabled(e.target.checked)}
              />
              <Bug className="h-4 w-4 text-amber-500/80" />
              Enable deep action-env debug for this agent
            </label>

            <label className="flex cursor-pointer items-center gap-2 text-sm text-slate-200">
              <input
                type="checkbox"
                className="rounded border-slate-600"
                checked={redactSecrets}
                onChange={(e) => setRedactSecrets(e.target.checked)}
              />
              Redact secrets in exports (when supported)
            </label>

            <div>
              <label htmlFor="max-bytes" className={gits.hudLabel}>
                Max bundle bytes (0 = default cap)
              </label>
              <input
                id="max-bytes"
                type="number"
                min={0}
                value={maxBytes}
                onChange={(e) => setMaxBytes(Number(e.target.value) || 0)}
                className="mt-1 w-full max-w-xs rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-sm"
              />
            </div>

            <fieldset className="space-y-2">
              <legend className={gits.hudLabel}>
                Database tables to include in action-env export
              </legend>

              <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:gap-6">
                <label className="flex cursor-pointer items-center gap-2 text-sm text-slate-200">
                  <input
                    type="radio"
                    className="border-slate-600"
                    name="table-mode"
                    checked={tablesUseDefaults}
                    onChange={() => {
                      setTablesUseDefaults(true);
                      setTableSelection(fullSelectionAllTrue());
                    }}
                  />
                  Server default
                </label>
                <label className="flex cursor-pointer items-center gap-2 text-sm text-slate-200">
                  <input
                    type="radio"
                    className="border-slate-600"
                    name="table-mode"
                    checked={!tablesUseDefaults}
                    onChange={() => {
                      setTablesUseDefaults(false);
                      setTableSelection((prev) =>
                        Object.keys(prev).length
                          ? prev
                          : fullSelectionAllTrue(),
                      );
                    }}
                  />
                  Choose tables
                </label>
              </div>

              {tablesUseDefaults ? (
                <p className="text-xs text-slate-500">
                  Empty allowlist in the API — Ghost exports the built-in
                  default set:{" "}
                  <span className="font-mono text-slate-400">
                    {EXPORTABLE_TABLES.map((t) => t.id).join(", ")}
                  </span>
                </p>
              ) : (
                <div className="grid gap-2 sm:grid-cols-2">
                  {EXPORTABLE_TABLES.map((t) => (
                    <label
                      key={t.id}
                      className="flex cursor-pointer items-start gap-2 rounded-lg border border-slate-600/40 bg-slate-950/50 px-3 py-2 text-sm text-slate-200 hover:border-cyan-500/30"
                    >
                      <input
                        type="checkbox"
                        className="mt-0.5 rounded border-slate-600"
                        checked={!!tableSelection[t.id]}
                        onChange={(e) =>
                          setTableSelection((s) => ({
                            ...s,
                            [t.id]: e.target.checked,
                          }))
                        }
                      />
                      <span>
                        <span className="font-mono text-cyan-200/90">
                          {t.label}
                        </span>
                        <span className="mt-0.5 block text-xs font-normal text-slate-500">
                          {t.hint}
                        </span>
                      </span>
                    </label>
                  ))}
                </div>
              )}
            </fieldset>
          </>
        )}

        {agentId && !loadOk && !loadError && (
          <div className="flex items-center gap-2 text-slate-500">
            <Loader2 className="h-4 w-4 animate-spin" />
            Loading…
          </div>
        )}
      </div>
    </div>
  );
}
