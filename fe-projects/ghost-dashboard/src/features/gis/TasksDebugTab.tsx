import { Fragment, useCallback, useEffect, useRef, useState } from "react";
import {
  Check,
  ChevronDown,
  ChevronUp,
  Copy,
  Filter,
  Loader2,
  RefreshCw,
  X,
  XCircle,
} from "lucide-react";
import { ColumnPickerRow } from "../../components/ColumnPickerRow";
import { SearchableSelect } from "../../components/SearchableSelect";
import { api, type ApiResponse } from "../../api/client";
import { ghostPaths } from "../../api/ghostPaths";
import { useColumnVisibility } from "../../hooks/useColumnVisibility";
import { gits } from "../../theme/gitsUi";

const TASK_TABLE_COLUMNS = [
  { id: "task", label: "Task" },
  { id: "owner", label: "Owner" },
  { id: "status", label: "Status" },
  { id: "priority", label: "Priority" },
  { id: "template", label: "Template" },
  { id: "createdBy", label: "Created By" },
  { id: "updated", label: "Updated" },
] as const;

const TASK_COLUMNS_STORAGE = "gis-dashboard:columns:tasks-debug";

interface DebugTask {
  id: string;
  title: string;
  description?: string;
  template?: string;
  status: string;
  priority: number;
  owner_id?: string;
  created_by?: string;
  metadata?: Record<string, unknown>;
  created_at: string;
  updated_at: string;
}

export function TasksDebugTab() {
  const [tasks, setTasks] = useState<DebugTask[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [expandedTaskId, setExpandedTaskId] = useState<string | null>(null);
  const [cancellingTaskId, setCancellingTaskId] = useState<string | null>(null);
  const [copiedTaskId, setCopiedTaskId] = useState<string | null>(null);
  const [statusFilter, setStatusFilter] = useState("");
  const [ownerFilter, setOwnerFilter] = useState("");
  const [templateFilter, setTemplateFilter] = useState("");
  const [createdByFilter, setCreatedByFilter] = useState("");
  const [priorityFilter, setPriorityFilter] = useState<number | null>(null);
  const [titleSearch, setTitleSearch] = useState("");

  const { isVisible, toggle, visibleCount, visibility } = useColumnVisibility(
    TASK_COLUMNS_STORAGE,
    TASK_TABLE_COLUMNS,
  );

  const PAGE_SIZE = 50;
  const [total, setTotal] = useState(0);
  const [offset, setOffset] = useState(0);

  const [viewingTemplate, setViewingTemplate] = useState<string | null>(null);
  const [templateDetail, setTemplateDetail] = useState<Record<
    string,
    unknown
  > | null>(null);
  const [templateLoading, setTemplateLoading] = useState(false);
  const [templateError, setTemplateError] = useState<string | null>(null);
  const templateCache = useRef<Record<string, Record<string, unknown>>>({});

  const handleViewTemplate = async (name: string) => {
    setViewingTemplate(name);
    setTemplateError(null);
    if (templateCache.current[name]) {
      setTemplateDetail(templateCache.current[name]);
      return;
    }
    setTemplateDetail(null);
    setTemplateLoading(true);
    const res: ApiResponse<Record<string, unknown>> = await api.get(
      ghostPaths.taskTemplate(name),
    );
    if (res.success && res.data) {
      templateCache.current[name] = res.data;
      setTemplateDetail(res.data);
    } else {
      setTemplateError(res.error || "Failed to load template");
    }
    setTemplateLoading(false);
  };

  const fetchTasks = useCallback(async () => {
    setLoading(true);
    setError(null);
    const res = await api.get<{ tasks: DebugTask[]; total: number }>(
      ghostPaths.tasks(PAGE_SIZE, offset),
    );
    if (res.success && res.data) {
      setTasks(res.data.tasks);
      setTotal(res.data.total);
    } else {
      setError(res.error || "Failed to load tasks");
    }
    setLoading(false);
  }, [offset]);

  useEffect(() => {
    // Data fetch on mount / when offset changes.

    void fetchTasks();
  }, [fetchTasks]);

  const handleCancelTask = async (taskId: string) => {
    setCancellingTaskId(taskId);
    const res = await api.delete(ghostPaths.taskCancel(taskId));
    if (res.success) {
      setTasks((prev) =>
        prev.map((t) => (t.id === taskId ? { ...t, status: "cancelled" } : t)),
      );
    }
    setCancellingTaskId(null);
  };

  const uniqueStatuses = [...new Set(tasks.map((t) => t.status))].sort();
  const uniqueOwners = [
    ...new Set(tasks.map((t) => t.owner_id).filter(Boolean)),
  ].sort() as string[];
  const uniqueTemplates = [
    ...new Set(tasks.map((t) => t.template).filter(Boolean)),
  ].sort() as string[];
  const uniqueCreatedBy = [
    ...new Set(tasks.map((t) => t.created_by).filter(Boolean)),
  ].sort() as string[];
  const uniquePriorities = [...new Set(tasks.map((t) => t.priority))].sort(
    (a, b) => a - b,
  );

  const titleSearchLower = titleSearch.toLowerCase();
  const filtered = tasks
    .filter(
      (t) => !titleSearch || t.title.toLowerCase().includes(titleSearchLower),
    )
    .filter((t) => !statusFilter || t.status === statusFilter)
    .filter((t) => !ownerFilter || t.owner_id === ownerFilter)
    .filter((t) => !templateFilter || t.template === templateFilter)
    .filter((t) => !createdByFilter || t.created_by === createdByFilter)
    .filter((t) => priorityFilter === null || t.priority === priorityFilter);

  const hasActiveFilter =
    !!statusFilter ||
    !!ownerFilter ||
    !!templateFilter ||
    !!createdByFilter ||
    priorityFilter !== null ||
    !!titleSearch;

  const formatDate = (d: string | undefined) =>
    d
      ? new Date(d).toLocaleDateString(undefined, {
          month: "short",
          day: "numeric",
          year: "numeric",
          hour: "2-digit",
          minute: "2-digit",
        })
      : "—";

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
          onClick={() => void fetchTasks()}
          className="mt-4 rounded-lg border border-cyan-500/25 bg-slate-950/50 px-4 py-2 text-sm font-medium text-slate-300 shadow-sm hover:bg-cyan-950/40"
        >
          Retry
        </button>
      </div>
    );
  }

  if (tasks.length === 0) {
    return (
      <div className={`${gits.card} p-6 text-center text-sm text-slate-400`}>
        No tasks found.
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
            value={statusFilter}
            onChange={setStatusFilter}
            items={uniqueStatuses.map((s) => ({ value: s, title: s }))}
            allowEmpty
            emptyLabel="All statuses"
            className="min-w-[140px]"
            triggerClassName={gits.inputSm}
          />

          <SearchableSelect
            value={ownerFilter}
            onChange={setOwnerFilter}
            items={uniqueOwners.map((o) => ({ value: o, title: o }))}
            allowEmpty
            emptyLabel="All owners"
            className="min-w-[140px]"
            triggerClassName={gits.inputSm}
          />

          <SearchableSelect
            value={priorityFilter === null ? "" : String(priorityFilter)}
            onChange={(v) => setPriorityFilter(v === "" ? null : Number(v))}
            items={uniquePriorities.map((p) => ({
              value: String(p),
              title: String(p),
            }))}
            allowEmpty
            emptyLabel="All priorities"
            className="min-w-[130px]"
            triggerClassName={gits.inputSm}
          />

          <SearchableSelect
            value={templateFilter}
            onChange={setTemplateFilter}
            items={uniqueTemplates.map((t) => ({ value: t, title: t }))}
            allowEmpty
            emptyLabel="All templates"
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
                setStatusFilter("");
                setOwnerFilter("");
                setTemplateFilter("");
                setCreatedByFilter("");
                setPriorityFilter(null);
                setTitleSearch("");
              }}
              className="text-xs text-slate-500 underline transition-colors hover:text-cyan-200/90"
            >
              Clear filters
            </button>
          )}

          <div className="ml-auto flex items-center gap-3">
            <button
              type="button"
              onClick={() => void fetchTasks()}
              className="inline-flex items-center gap-1.5 text-xs text-slate-500 transition-colors hover:text-cyan-200/90"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              Refresh
            </button>
            <span className="text-xs text-slate-400">
              {filtered.length} of {tasks.length} loaded
              {total > tasks.length && ` (${total} total)`}
            </span>
          </div>
        </div>
        <ColumnPickerRow
          columns={TASK_TABLE_COLUMNS}
          visibility={visibility}
          onToggle={toggle}
        />
      </div>

      {total > PAGE_SIZE && (
        <div className="flex items-center justify-between">
          <span className="text-xs text-slate-500">
            Showing {offset + 1}–{Math.min(offset + PAGE_SIZE, total)} of{" "}
            {total}
          </span>
          <div className="flex items-center gap-2">
            <button
              type="button"
              disabled={offset === 0}
              onClick={() => setOffset((o) => Math.max(0, o - PAGE_SIZE))}
              className="rounded-lg border border-cyan-500/25 px-3 py-1.5 text-xs font-medium text-slate-400 transition-colors hover:bg-cyan-950/35 disabled:cursor-not-allowed disabled:opacity-40"
            >
              Previous
            </button>
            <button
              type="button"
              disabled={offset + PAGE_SIZE >= total}
              onClick={() => setOffset((o) => o + PAGE_SIZE)}
              className="rounded-lg border border-cyan-500/25 px-3 py-1.5 text-xs font-medium text-slate-400 transition-colors hover:bg-cyan-950/35 disabled:cursor-not-allowed disabled:opacity-40"
            >
              Next
            </button>
          </div>
        </div>
      )}

      <div className={`${gits.card} overflow-hidden`}>
        <div className="hidden overflow-x-auto md:block">
          <table className="w-full text-sm">
            <thead>
              <tr className="bg-slate-900/90 text-left text-xs font-semibold uppercase tracking-wider text-cyan-200/70">
                {isVisible("task") && <th className="px-5 py-3">Task</th>}
                {isVisible("owner") && <th className="px-5 py-3">Owner</th>}
                {isVisible("status") && <th className="px-5 py-3">Status</th>}
                {isVisible("priority") && (
                  <th className="px-5 py-3">Priority</th>
                )}
                {isVisible("template") && (
                  <th className="px-5 py-3">Template</th>
                )}
                {isVisible("createdBy") && (
                  <th className="px-5 py-3">Created By</th>
                )}
                {isVisible("updated") && <th className="px-5 py-3">Updated</th>}
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/80">
              {filtered.map((task) => {
                const isExpanded = expandedTaskId === task.id;
                return (
                  <Fragment key={task.id}>
                    <tr className="transition-colors hover:bg-cyan-950/25">
                      {isVisible("task") && (
                        <td className="px-5 py-3.5">
                          <div className="flex items-center gap-1.5">
                            {(task.metadata || task.description) && (
                              <button
                                type="button"
                                aria-expanded={isExpanded}
                                aria-label={
                                  isExpanded
                                    ? "Hide task data"
                                    : "Show task data"
                                }
                                title={isExpanded ? "Hide data" : "Show data"}
                                onClick={() =>
                                  setExpandedTaskId(isExpanded ? null : task.id)
                                }
                                className={`shrink-0 rounded-md border p-1 transition-colors ${
                                  isExpanded
                                    ? "border-cyan-500/40 bg-cyan-950/50 text-cyan-300 shadow-[0_0_12px_-4px_rgba(34,211,238,0.45)]"
                                    : "border-slate-600/50 bg-slate-900/60 text-slate-400 hover:border-cyan-500/35 hover:text-cyan-200/90"
                                }`}
                              >
                                {isExpanded ? (
                                  <ChevronUp
                                    className="h-3.5 w-3.5"
                                    aria-hidden
                                  />
                                ) : (
                                  <ChevronDown
                                    className="h-3.5 w-3.5"
                                    aria-hidden
                                  />
                                )}
                              </button>
                            )}
                            <span className="font-medium text-slate-100">
                              {task.title}
                            </span>
                            <button
                              type="button"
                              title="Copy task ID"
                              onClick={() => {
                                void navigator.clipboard.writeText(task.id);
                                setCopiedTaskId(task.id);
                                setTimeout(() => setCopiedTaskId(null), 1500);
                              }}
                              className="shrink-0 rounded p-0.5 text-slate-400 transition-colors hover:text-slate-600"
                            >
                              {copiedTaskId === task.id ? (
                                <Check className="h-3.5 w-3.5 text-green-400" />
                              ) : (
                                <Copy className="h-3.5 w-3.5" />
                              )}
                            </button>
                          </div>
                          {task.description && (
                            <p className="mt-0.5 max-w-xs truncate text-slate-500">
                              {task.description}
                            </p>
                          )}
                        </td>
                      )}
                      {isVisible("owner") && (
                        <td className="px-5 py-3.5 font-mono text-xs text-slate-300">
                          {task.owner_id || "—"}
                        </td>
                      )}
                      {isVisible("status") && (
                        <td className="px-5 py-3.5">
                          <span
                            className={`inline-flex items-center rounded border px-2 py-0.5 text-xs font-medium ${
                              task.status === "finished"
                                ? "border-green-500/40 bg-green-950/60 text-green-300"
                                : task.status === "wip"
                                  ? "border-blue-500/40 bg-blue-950/60 text-blue-300"
                                  : task.status === "cancelled"
                                    ? "border-red-500/40 bg-red-950/60 text-red-300"
                                    : "border-amber-500/40 bg-amber-950/60 text-amber-300"
                            }`}
                          >
                            {task.status}
                          </span>
                          {task.status !== "cancelled" &&
                            task.status !== "finished" && (
                              <button
                                type="button"
                                disabled={cancellingTaskId === task.id}
                                onClick={() => void handleCancelTask(task.id)}
                                className="mt-1 flex items-center gap-1 whitespace-nowrap text-xs text-red-500 transition-colors hover:text-red-700 disabled:opacity-50"
                              >
                                {cancellingTaskId === task.id ? (
                                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                                ) : (
                                  <XCircle className="h-3.5 w-3.5" />
                                )}
                                Cancel
                              </button>
                            )}
                        </td>
                      )}
                      {isVisible("priority") && (
                        <td className="px-5 py-3.5 text-slate-600">
                          {task.priority}
                        </td>
                      )}
                      {isVisible("template") && (
                        <td className="px-5 py-3.5 font-mono text-xs">
                          {task.template ? (
                            <button
                              type="button"
                              onClick={(e) => {
                                e.stopPropagation();
                                void handleViewTemplate(task.template!);
                              }}
                              className="text-cyan-400 underline decoration-dotted underline-offset-2 transition-colors hover:text-cyan-300"
                            >
                              {task.template}
                            </button>
                          ) : (
                            <span className="text-slate-500">—</span>
                          )}
                        </td>
                      )}
                      {isVisible("createdBy") && (
                        <td className="px-5 py-3.5 font-mono text-xs text-slate-500">
                          {task.created_by || "—"}
                        </td>
                      )}
                      {isVisible("updated") && (
                        <td className="whitespace-nowrap px-5 py-3.5 text-xs text-slate-500">
                          {formatDate(task.updated_at)}
                        </td>
                      )}
                    </tr>
                    {isExpanded && (task.metadata || task.description) && (
                      <tr>
                        <td colSpan={Math.max(1, visibleCount)} className="p-0">
                          <div className="max-h-64 overflow-x-auto border-t border-cyan-500/10 bg-slate-950/80 px-5 py-3 text-xs text-slate-300">
                            {task.description && (
                              <p className="mb-2 whitespace-pre-wrap">
                                {task.description}
                              </p>
                            )}
                            {task.metadata && (
                              <pre className="text-xs text-slate-300">
                                {JSON.stringify(task.metadata, null, 2)}
                              </pre>
                            )}
                          </div>
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </tbody>
          </table>
        </div>

        <div className="divide-y divide-slate-800/80 md:hidden">
          {filtered.map((task) => {
            const isExpanded = expandedTaskId === task.id;
            return (
              <div key={task.id} className="p-4">
                <div className="mb-2 flex items-start justify-between gap-2">
                  {isVisible("task") ? (
                    <div className="min-w-0">
                      <div className="flex items-center gap-1.5">
                        {(task.metadata || task.description) && (
                          <button
                            type="button"
                            aria-expanded={isExpanded}
                            aria-label={
                              isExpanded ? "Hide task data" : "Show task data"
                            }
                            title={isExpanded ? "Hide data" : "Show data"}
                            onClick={() =>
                              setExpandedTaskId(isExpanded ? null : task.id)
                            }
                            className={`shrink-0 rounded-md border p-1 transition-colors ${
                              isExpanded
                                ? "border-cyan-500/40 bg-cyan-950/50 text-cyan-300 shadow-[0_0_12px_-4px_rgba(34,211,238,0.45)]"
                                : "border-slate-600/50 bg-slate-900/60 text-slate-400 hover:border-cyan-500/35 hover:text-cyan-200/90"
                            }`}
                          >
                            {isExpanded ? (
                              <ChevronUp className="h-3.5 w-3.5" aria-hidden />
                            ) : (
                              <ChevronDown
                                className="h-3.5 w-3.5"
                                aria-hidden
                              />
                            )}
                          </button>
                        )}
                        <h3 className="min-w-0 break-words font-medium text-slate-100">
                          {task.title}
                        </h3>
                        <button
                          type="button"
                          title="Copy task ID"
                          onClick={() => {
                            void navigator.clipboard.writeText(task.id);
                            setCopiedTaskId(task.id);
                            setTimeout(() => setCopiedTaskId(null), 1500);
                          }}
                          className="shrink-0 rounded p-0.5 text-slate-400 transition-colors hover:text-slate-600"
                        >
                          {copiedTaskId === task.id ? (
                            <Check className="h-3.5 w-3.5 text-green-400" />
                          ) : (
                            <Copy className="h-3.5 w-3.5" />
                          )}
                        </button>
                      </div>
                      {task.description && (
                        <p className="mt-0.5 line-clamp-2 text-sm text-slate-500">
                          {task.description}
                        </p>
                      )}
                    </div>
                  ) : (
                    <div className="min-w-0 font-mono text-xs text-slate-500">
                      {task.id}
                    </div>
                  )}
                  <div className="flex shrink-0 items-center gap-2">
                    {task.status !== "cancelled" &&
                      task.status !== "finished" && (
                        <button
                          type="button"
                          disabled={cancellingTaskId === task.id}
                          onClick={() => void handleCancelTask(task.id)}
                          className="flex items-center gap-1 text-xs text-red-500 transition-colors hover:text-red-700 disabled:opacity-50"
                        >
                          {cancellingTaskId === task.id ? (
                            <Loader2 className="h-3.5 w-3.5 animate-spin" />
                          ) : (
                            <XCircle className="h-3.5 w-3.5" />
                          )}
                        </button>
                      )}
                  </div>
                </div>
                <dl className="grid grid-cols-2 gap-x-4 gap-y-1.5 text-sm">
                  {isVisible("status") && (
                    <div>
                      <dt className="text-xs text-slate-400">Status</dt>
                      <dd>
                        <span
                          className={`inline-flex items-center rounded border px-2 py-0.5 text-xs font-medium ${
                            task.status === "finished"
                              ? "border-green-500/40 bg-green-950/60 text-green-300"
                              : task.status === "wip"
                                ? "border-blue-500/40 bg-blue-950/60 text-blue-300"
                                : task.status === "cancelled"
                                  ? "border-red-500/40 bg-red-950/60 text-red-300"
                                  : "border-amber-500/40 bg-amber-950/60 text-amber-300"
                          }`}
                        >
                          {task.status}
                        </span>
                      </dd>
                    </div>
                  )}
                  {isVisible("priority") && (
                    <div>
                      <dt className="text-xs text-slate-400">Priority</dt>
                      <dd className="text-slate-300">{task.priority}</dd>
                    </div>
                  )}
                  {isVisible("owner") && (
                    <div>
                      <dt className="text-xs text-slate-400">Owner</dt>
                      <dd className="truncate font-mono text-xs text-slate-300">
                        {task.owner_id || "—"}
                      </dd>
                    </div>
                  )}
                  {isVisible("template") && (
                    <div>
                      <dt className="text-xs text-slate-400">Template</dt>
                      <dd className="truncate font-mono text-xs">
                        {task.template ? (
                          <button
                            type="button"
                            onClick={() =>
                              void handleViewTemplate(task.template!)
                            }
                            className="text-cyan-400 underline decoration-dotted underline-offset-2 transition-colors hover:text-cyan-300"
                          >
                            {task.template}
                          </button>
                        ) : (
                          <span className="text-slate-400">—</span>
                        )}
                      </dd>
                    </div>
                  )}
                  {isVisible("createdBy") && (
                    <div>
                      <dt className="text-xs text-slate-400">Created By</dt>
                      <dd className="truncate font-mono text-xs text-slate-300">
                        {task.created_by || "—"}
                      </dd>
                    </div>
                  )}
                  {isVisible("updated") && (
                    <div>
                      <dt className="text-xs text-slate-400">Updated</dt>
                      <dd className="text-xs text-slate-700">
                        {formatDate(task.updated_at)}
                      </dd>
                    </div>
                  )}
                </dl>
                {isExpanded && (task.metadata || task.description) && (
                  <div className="mt-3 max-h-64 overflow-x-auto rounded-lg border border-cyan-500/15 bg-slate-950/70 px-3 py-2.5 text-xs text-slate-300">
                    {task.description && (
                      <p className="mb-2 whitespace-pre-wrap">
                        {task.description}
                      </p>
                    )}
                    {task.metadata && (
                      <pre className="text-xs text-slate-300">
                        {JSON.stringify(task.metadata, null, 2)}
                      </pre>
                    )}
                  </div>
                )}
              </div>
            );
          })}
        </div>

        {filtered.length === 0 && (
          <div className="py-12 text-center text-sm text-slate-400">
            No tasks match the current filters.
          </div>
        )}
      </div>

      {viewingTemplate && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 backdrop-blur-sm"
          onClick={() => setViewingTemplate(null)}
          role="presentation"
        >
          <div
            className="mx-4 flex max-h-[80vh] w-full max-w-2xl flex-col rounded-xl border border-cyan-500/25 bg-slate-950/95 shadow-[0_0_48px_-12px_rgba(34,211,238,0.35)]"
            onClick={(e) => e.stopPropagation()}
            role="dialog"
            aria-modal
            aria-labelledby="template-modal-title"
          >
            <div className="flex items-center justify-between border-b border-cyan-500/20 px-5 py-4">
              <h3
                id="template-modal-title"
                className="font-semibold text-slate-100"
              >
                Template:{" "}
                <span className="font-mono text-cyan-400">
                  {viewingTemplate}
                </span>
              </h3>
              <button
                type="button"
                onClick={() => setViewingTemplate(null)}
                className="rounded-lg p-1 text-slate-400 transition-colors hover:bg-cyan-950/50 hover:text-cyan-200"
              >
                <X className="h-5 w-5" />
              </button>
            </div>
            <div className="overflow-y-auto p-5">
              {templateLoading && (
                <div className="flex items-center justify-center py-12 text-slate-400">
                  <Loader2 className="h-5 w-5 animate-spin" />
                </div>
              )}
              {templateError && (
                <p className="text-sm text-red-600">{templateError}</p>
              )}
              {templateDetail && !templateLoading && (
                <div className="space-y-4">
                  {!!templateDetail.description && (
                    <div>
                      <h4 className="mb-1 text-xs font-semibold uppercase tracking-wider text-slate-500">
                        Description
                      </h4>
                      <p className="text-sm text-slate-700">
                        {String(templateDetail.description)}
                      </p>
                    </div>
                  )}
                  {!!templateDetail.body && (
                    <div>
                      <h4 className="mb-1 text-xs font-semibold uppercase tracking-wider text-slate-500">
                        Instruction
                      </h4>
                      <pre className="max-h-96 overflow-x-auto whitespace-pre-wrap rounded-lg border border-cyan-500/20 bg-slate-900/80 p-3 text-xs text-slate-300">
                        {String(templateDetail.body)}
                      </pre>
                    </div>
                  )}
                  {!!templateDetail.has_intake &&
                    !!templateDetail.intake_body && (
                      <div>
                        <h4 className="mb-1 text-xs font-semibold uppercase tracking-wider text-slate-500">
                          Intake Instruction
                        </h4>
                        <pre className="max-h-96 overflow-x-auto whitespace-pre-wrap rounded-lg border border-cyan-500/20 bg-slate-900/80 p-3 text-xs text-slate-300">
                          {String(templateDetail.intake_body)}
                        </pre>
                      </div>
                    )}
                  {!!templateDetail.has_intake &&
                    Array.isArray(templateDetail.intake_fields) &&
                    (templateDetail.intake_fields as unknown[]).length > 0 && (
                      <div>
                        <h4 className="mb-1 text-xs font-semibold uppercase tracking-wider text-slate-500">
                          Intake Fields
                        </h4>
                        <pre className="overflow-x-auto whitespace-pre-wrap rounded-lg border border-cyan-500/20 bg-slate-900/80 p-3 text-xs text-slate-300">
                          {JSON.stringify(
                            templateDetail.intake_fields,
                            null,
                            2,
                          )}
                        </pre>
                      </div>
                    )}
                </div>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
