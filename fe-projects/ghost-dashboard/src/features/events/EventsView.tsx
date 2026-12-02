import { useCallback, useEffect, useRef, useState } from "react";
import { Filter, Loader2, RefreshCw } from "lucide-react";
import { api } from "../../api/client";
import { ghostPaths } from "../../api/ghostPaths";
import { SearchableAgentSelect } from "../../components/SearchableAgentSelect";
import { SearchableSelect } from "../../components/SearchableSelect";
import { gits } from "../../theme/gitsUi";

export interface GisEvent {
  id: string;
  kind: string;
  agent_id?: string;
  importance?: number;
  summary?: string;
  detail?: string;
  timestamp?: string;
  [key: string]: unknown;
}

function useEventFilters(events: GisEvent[]) {
  const [kindFilter, setKindFilter] = useState("");
  const [agentFilter, setAgentFilter] = useState("");
  const [minImportance, setMinImportance] = useState<number | null>(null);

  const uniqueKinds = [...new Set(events.map((e) => e.kind))].sort();
  const uniqueAgents = [
    ...new Set(events.map((e) => e.agent_id).filter(Boolean)),
  ].sort() as string[];

  const filtered = events
    .filter((e) => !kindFilter || e.kind === kindFilter)
    .filter((e) => !agentFilter || e.agent_id === agentFilter)
    .filter(
      (e) =>
        minImportance === null ||
        (e.importance != null && e.importance >= minImportance),
    );

  const hasActiveFilter =
    !!kindFilter || !!agentFilter || minImportance !== null;

  const clearAll = () => {
    setKindFilter("");
    setAgentFilter("");
    setMinImportance(null);
  };

  return {
    kindFilter,
    setKindFilter,
    agentFilter,
    setAgentFilter,
    minImportance,
    setMinImportance,
    uniqueKinds,
    uniqueAgents,
    filtered,
    hasActiveFilter,
    clearAll,
  };
}

export function EventsView() {
  const [events, setEvents] = useState<GisEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [limit, setLimit] = useState(50);
  const limitRef = useRef(limit);
  useEffect(() => {
    limitRef.current = limit;
  }, [limit]);

  const fetchEvents = useCallback(async () => {
    setLoading(true);
    setError(null);
    const res = await api.get<{ events?: GisEvent[] }>(
      ghostPaths.events(limitRef.current),
    );
    if (res.success && res.data) {
      const list = Array.isArray(res.data.events) ? res.data.events : [];
      setEvents(list);
    } else {
      setError(res.error || "Failed to load events");
    }
    setLoading(false);
  }, []);

  useEffect(() => {
    void fetchEvents();
  }, [fetchEvents]);

  const {
    kindFilter,
    setKindFilter,
    agentFilter,
    setAgentFilter,
    minImportance,
    setMinImportance,
    uniqueKinds,
    uniqueAgents,
    filtered,
    hasActiveFilter,
    clearAll,
  } = useEventFilters(events);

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
          onClick={() => void fetchEvents()}
          className={`mt-4 ${gits.btnGhostSm}`}
        >
          Retry
        </button>
      </div>
    );
  }

  if (events.length === 0) {
    return (
      <div className={`${gits.card} p-6 text-center text-sm text-slate-500`}>
        No events found.
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <div className={`${gits.card} p-4`}>
        <div className="flex flex-wrap items-center gap-4">
          <div className="flex items-center gap-1.5 text-xs font-medium uppercase tracking-wider text-slate-500">
            <Filter className="h-3.5 w-3.5 text-fuchsia-400/80" />
            <span className="text-fuchsia-400/70">Filters</span>
          </div>

          <SearchableSelect
            value={kindFilter}
            onChange={setKindFilter}
            items={uniqueKinds.map((k) => ({ value: k, title: k }))}
            allowEmpty
            emptyLabel="All kinds"
            className="min-w-[140px]"
            triggerClassName={gits.inputSm}
          />

          <SearchableAgentSelect
            value={agentFilter}
            onChange={setAgentFilter}
            items={uniqueAgents.map((a) => ({ id: a }))}
            allowEmpty
            emptyLabel="All agents"
            className="min-w-[140px]"
            triggerClassName={gits.inputSm}
          />

          <div className="flex items-center gap-2">
            <label className="whitespace-nowrap text-xs text-slate-500">
              Importance ≥
            </label>
            <input
              type="number"
              min={0}
              step={1}
              value={minImportance ?? ""}
              onChange={(e) =>
                setMinImportance(
                  e.target.value === "" ? null : Number(e.target.value),
                )
              }
              placeholder="any"
              className={`w-20 text-center ${gits.inputSm}`}
            />
          </div>

          <div className="flex items-center gap-2">
            <label className="whitespace-nowrap text-xs text-slate-500">
              Limit
            </label>
            <input
              type="number"
              min={1}
              max={500}
              step={10}
              value={limit}
              onChange={(e) => {
                const v = Math.max(1, Math.min(500, Number(e.target.value)));
                setLimit(v);
              }}
              onBlur={() => void fetchEvents()}
              onKeyDown={(e) => {
                if (e.key === "Enter") void fetchEvents();
              }}
              className={`w-20 text-center ${gits.inputSm}`}
            />
          </div>

          {hasActiveFilter && (
            <button
              type="button"
              onClick={clearAll}
              className="text-xs text-slate-500 underline transition-colors hover:text-cyan-400"
            >
              Clear filters
            </button>
          )}

          <div className="ml-auto flex items-center gap-3">
            <button
              type="button"
              onClick={() => void fetchEvents()}
              className="inline-flex items-center gap-1.5 text-xs text-slate-500 transition-colors hover:text-cyan-300"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              Refresh
            </button>
            <span className="text-xs text-slate-500">
              {filtered.length} of {events.length} events
            </span>
          </div>
        </div>
      </div>

      <div className={`${gits.card} overflow-hidden`}>
        <div className="hidden overflow-x-auto md:block">
          <table className="w-full text-sm">
            <thead>
              <tr className={gits.tableHead}>
                <th className="px-5 py-3">Kind</th>
                <th className="px-5 py-3">Agent</th>
                <th className="px-5 py-3">Summary</th>
                <th className="px-5 py-3">Importance</th>
                <th className="px-5 py-3">Time</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/90">
              {filtered.map((evt) => {
                const isExpanded = expandedId === evt.id;
                return (
                  <tr
                    key={evt.id}
                    className={`cursor-pointer ${gits.tableRow}`}
                    onClick={() => setExpandedId(isExpanded ? null : evt.id)}
                  >
                    <td className="px-5 py-3.5">
                      <span className="inline-flex items-center rounded border border-amber-500/35 bg-amber-950/50 px-2 py-0.5 text-xs font-medium text-amber-200">
                        {evt.kind}
                      </span>
                    </td>
                    <td className="px-5 py-3.5 font-mono text-xs text-slate-300">
                      {evt.agent_id || "—"}
                    </td>
                    <td className="max-w-md px-5 py-3.5 text-slate-400">
                      {isExpanded ? (
                        <pre className="mt-1 max-h-64 overflow-auto whitespace-pre-wrap break-words rounded bg-slate-900/90 p-2 font-mono text-xs text-slate-300 ring-1 ring-slate-700/80">
                          {JSON.stringify(evt, null, 2)}
                        </pre>
                      ) : (
                        <span className="block max-w-md truncate">
                          {evt.summary || evt.detail || "—"}
                        </span>
                      )}
                    </td>
                    <td className="px-5 py-3.5 text-xs text-slate-500">
                      {evt.importance ?? "—"}
                    </td>
                    <td className="whitespace-nowrap px-5 py-3.5 text-xs text-slate-500">
                      {evt.timestamp
                        ? new Date(evt.timestamp).toLocaleString()
                        : "—"}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>

        <div className="divide-y divide-slate-800/90 md:hidden">
          {filtered.map((evt) => {
            const isExpanded = expandedId === evt.id;
            return (
              <div
                key={evt.id}
                className="cursor-pointer p-4"
                onClick={() => setExpandedId(isExpanded ? null : evt.id)}
              >
                <div className="mb-2 flex items-start justify-between gap-2">
                  <p className="line-clamp-2 min-w-0 text-sm text-slate-300">
                    {evt.summary || evt.detail || "—"}
                  </p>
                  <span className="inline-flex shrink-0 items-center rounded border border-amber-500/35 bg-amber-950/50 px-2 py-0.5 text-xs font-medium text-amber-200">
                    {evt.kind}
                  </span>
                </div>
                <dl className="grid grid-cols-2 gap-x-4 gap-y-1.5 text-sm">
                  <div>
                    <dt className="text-xs text-slate-500">Agent</dt>
                    <dd className="font-mono text-xs text-slate-300">
                      {evt.agent_id || "—"}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-xs text-slate-500">Importance</dt>
                    <dd className="text-slate-300">{evt.importance ?? "—"}</dd>
                  </div>
                  <div className="col-span-2">
                    <dt className="text-xs text-slate-500">Time</dt>
                    <dd className="text-xs text-slate-400">
                      {evt.timestamp
                        ? new Date(evt.timestamp).toLocaleString()
                        : "—"}
                    </dd>
                  </div>
                </dl>
                {isExpanded && (
                  <pre className="mt-3 max-h-64 max-w-full overflow-x-auto overflow-y-auto whitespace-pre-wrap break-words rounded-lg bg-slate-900/90 p-3 font-mono text-xs text-slate-300 ring-1 ring-slate-700/80">
                    {JSON.stringify(evt, null, 2)}
                  </pre>
                )}
              </div>
            );
          })}
        </div>

        {filtered.length === 0 && (
          <div className="py-12 text-center text-sm text-slate-500">
            No events match the current filters.
          </div>
        )}
      </div>
    </div>
  );
}
