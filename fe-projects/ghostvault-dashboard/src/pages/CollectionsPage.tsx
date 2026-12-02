import {
  AlertTriangle,
  FolderPlus,
  RefreshCw,
  Repeat,
  RotateCcw,
  Trash2,
  Undo2,
  Unplug,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import {
  deleteCollection,
  deleteOrphanCollection,
  getAdminConfig,
  getCollectionStats,
  listCollections,
  listOrphanCollections,
  reindexVault,
  reinitRequiredCollections,
  restoreAdminTenant,
} from "../api/ghostvault";
import type {
  AdminConfig,
  Collection,
  CollectionUsage,
  OrphanCollection,
} from "../api/types";
import CollectionDetailCard from "../components/CollectionDetailCard";
import ConfirmDeleteDialog from "../components/ConfirmDeleteDialog";
import CreateCollectionModal from "../components/CreateCollectionModal";
import TenantBar from "../components/TenantBar";
import { useTenant } from "../context/tenantContext";
import { gits } from "../theme/gvUi";

export default function CollectionsPage() {
  const { tenantId, hasAdminKey, reloadTenants } = useTenant();
  const [clusterConfig, setClusterConfig] = useState<AdminConfig | null>(null);
  const [collections, setCollections] = useState<Collection[]>([]);
  const [orphans, setOrphans] = useState<OrphanCollection[]>([]);
  const [orphanBusy, setOrphanBusy] = useState(false);
  const [orphanDeleteTarget, setOrphanDeleteTarget] =
    useState<OrphanCollection | null>(null);
  const [orphanDeleting, setOrphanDeleting] = useState(false);
  const [orphanDeleteErr, setOrphanDeleteErr] = useState<string | null>(null);
  const [usageById, setUsageById] = useState<Record<string, CollectionUsage>>(
    {},
  );
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [openFailedList, setOpenFailedList] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<Collection | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [deleteErr, setDeleteErr] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [msg, setMsg] = useState<string | null>(null);
  const [detailRefreshKey, setDetailRefreshKey] = useState(0);

  const loadUsage = useCallback(async (tenant: string, cols: Collection[]) => {
    if (cols.length === 0) {
      setUsageById({});
      return;
    }
    const rows = await Promise.all(
      cols.map(async (c) => {
        try {
          const st = await getCollectionStats(tenant, c.ID);
          return [c.ID, st.usage] as const;
        } catch {
          return null;
        }
      }),
    );
    const next: Record<string, CollectionUsage> = {};
    for (const row of rows) {
      if (row) next[row[0]] = row[1];
    }
    setUsageById(next);
  }, []);

  const loadOrphans = useCallback(async () => {
    if (!hasAdminKey) {
      setOrphans([]);
      return;
    }
    try {
      setOrphans(await listOrphanCollections());
    } catch {
      // Non-fatal: the main list should still render if the orphan scan fails.
      setOrphans([]);
    }
  }, [hasAdminKey]);

  const reload = useCallback(async () => {
    if (!tenantId || !hasAdminKey) return;
    setLoading(true);
    setErr(null);
    try {
      const c = await listCollections(tenantId);
      setCollections(c);
      await loadUsage(tenantId, c);
      await loadOrphans();
      setDetailRefreshKey((k) => k + 1);
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Failed to load");
    } finally {
      setLoading(false);
    }
  }, [tenantId, hasAdminKey, loadUsage, loadOrphans]);

  useEffect(() => {
    void reload();
  }, [reload]);

  useEffect(() => {
    if (!hasAdminKey) return;
    void getAdminConfig()
      .then(setClusterConfig)
      .catch(() => setClusterConfig(null));
  }, [hasAdminKey]);

  const confirmRemove = async () => {
    if (!tenantId || !deleteTarget) return;
    setDeleting(true);
    setDeleteErr(null);
    setErr(null);
    try {
      await deleteCollection(tenantId, deleteTarget.ID);
      if (selectedId === deleteTarget.ID) setSelectedId(null);
      setDeleteTarget(null);
      await reload();
    } catch (e) {
      setDeleteErr(e instanceof Error ? e.message : "Delete failed");
    } finally {
      setDeleting(false);
    }
  };

  const onCreated = (c: Collection) => {
    setMsg(`Created collection “${c.Name}”.`);
    setSelectedId(c.ID);
    void reload();
  };

  const restoreTenant = async (orphan: OrphanCollection) => {
    if (
      !window.confirm(
        `Restore tenant “${orphan.TenantName}”? Its collections (including “${orphan.Name}”) become reachable again and reappear in the tenant selector.`,
      )
    ) {
      return;
    }
    setOrphanBusy(true);
    setErr(null);
    setMsg(null);
    try {
      await restoreAdminTenant(orphan.TenantID);
      setMsg(`Restored tenant “${orphan.TenantName}”.`);
      await reloadTenants();
      await loadOrphans();
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Restore failed");
    } finally {
      setOrphanBusy(false);
    }
  };

  const confirmRemoveOrphan = async () => {
    if (!orphanDeleteTarget) return;
    setOrphanDeleting(true);
    setOrphanDeleteErr(null);
    setErr(null);
    try {
      await deleteOrphanCollection(orphanDeleteTarget.ID);
      setMsg(`Deleted orphan collection “${orphanDeleteTarget.Name}”.`);
      setOrphanDeleteTarget(null);
      await loadOrphans();
    } catch (e) {
      setOrphanDeleteErr(e instanceof Error ? e.message : "Delete failed");
    } finally {
      setOrphanDeleting(false);
    }
  };

  const reinit = async () => {
    if (!tenantId) return;
    setBusy(true);
    setErr(null);
    setMsg(null);
    try {
      const created = await reinitRequiredCollections(tenantId);
      if (created.length === 0) {
        setMsg("All required collections already exist.");
      } else {
        setMsg(`Created missing collections: ${created.join(", ")}.`);
      }
      await reload();
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Reinit failed");
    } finally {
      setBusy(false);
    }
  };

  const runReindex = async (scope: "failed" | "all") => {
    if (!tenantId) return;
    const selected = collections.find((c) => c.ID === selectedId);
    if (scope === "all" && !selected) {
      setErr(
        "Select a collection first to force-reindex the entire collection.",
      );
      return;
    }
    const scopeLabel = selected
      ? `collection “${selected.Name}”`
      : "all collections in this tenant";
    const confirmMsg =
      scope === "failed"
        ? `Enqueue indexing for failed document versions in ${scopeLabel}?\n\nPrior test/pivot failures waiting in the backlog will be queued. Workers re-chunk and re-embed; search catches up as jobs finish.`
        : `Force-reindex ALL current document versions in ${scopeLabel}?\n\nThis requeues ready docs too (not only failures). Workers will rebuild chunks/embeddings.`;
    if (!window.confirm(confirmMsg)) return;

    setBusy(true);
    setErr(null);
    setMsg(null);
    try {
      const result = await reindexVault(tenantId, {
        scope,
        ...(selected ? { collection_id: selected.ID } : {}),
      });
      if (result.enqueued === 0) {
        setMsg(
          scope === "failed"
            ? selected
              ? `No failed versions to reindex in “${selected.Name}”.`
              : "No failed versions to reindex in this tenant."
            : `Nothing to enqueue in “${selected!.Name}” (already pending/running, or empty).`,
        );
      } else {
        setMsg(
          `Enqueued ${result.enqueued} version${result.enqueued === 1 ? "" : "s"}` +
            (scope === "failed" ? " (failed only)" : " (force all)") +
            (selected ? ` in “${selected.Name}”` : "") +
            ". They are in the index backlog now — watch Indexing stats as jobs complete.",
        );
      }
      if (tenantId) await loadUsage(tenantId, collections);
      setDetailRefreshKey((k) => k + 1);
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Reindex failed");
    } finally {
      setBusy(false);
    }
  };

  const selectedCollection =
    collections.find((c) => c.ID === selectedId) ?? null;
  const tenantFailed = Object.values(usageById).reduce(
    (n, u) => n + (u.VersionsFailed ?? 0),
    0,
  );

  return (
    <div>
      <h1 className={gits.pageTitle}>Collections</h1>
      <p className={`mt-1 ${gits.pageSub}`}>
        Each collection stores a frozen indexing profile at create time. Click a
        row for statistics and documents. Rows with a warning icon have index
        failures waiting in the backlog.
      </p>

      <TenantBar />

      <div className={`${gits.card} mb-6 p-6`}>
        <h2 className="text-sm font-semibold text-cyan-200/90">
          Defaults for new collections
        </h2>
        <p className="mt-1 text-xs text-slate-500">
          The create dialog pre-fills from cluster config on the{" "}
          <Link to="/config" className="text-cyan-400/90 hover:underline">
            Config
          </Link>{" "}
          tab. Values are copied into the collection and cannot be edited later.
        </p>
        {clusterConfig ? (
          <dl className="mt-4 grid gap-2 text-sm sm:grid-cols-2">
            <div>
              <dt className={gits.hudLabel}>Embedding model</dt>
              <dd className="font-mono text-slate-200">
                {clusterConfig.embedding.model}
                {!clusterConfig.embedding.configured ? (
                  <span className="ml-2 text-amber-400/90">
                    (not configured)
                  </span>
                ) : null}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Embedding dim</dt>
              <dd className="font-mono text-slate-200">
                {clusterConfig.embedding.dim}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Chunk size / overlap</dt>
              <dd className="font-mono text-slate-200">
                {clusterConfig.chunker.size} / {clusterConfig.chunker.overlap}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Markdown-aware</dt>
              <dd className="font-mono text-slate-200">
                {clusterConfig.chunker.markdown_aware ? "yes" : "no"}
              </dd>
            </div>
          </dl>
        ) : (
          <p className="mt-4 text-sm text-slate-500">Loading cluster config…</p>
        )}
      </div>

      <div className={`${gits.card} space-y-5 p-6`}>
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="min-w-0 flex-1">
            <p className="text-xs text-slate-500">
              {tenantFailed > 0 ? (
                <span className="text-amber-400/90">
                  {tenantFailed} failed version
                  {tenantFailed === 1 ? "" : "s"} across collections.
                </span>
              ) : (
                <span>Select a collection row for stats and documents.</span>
              )}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={!hasAdminKey || !tenantId || busy}
              onClick={() => void runReindex("failed")}
              title={
                selectedCollection
                  ? `Enqueue failed versions in “${selectedCollection.Name}”`
                  : "Enqueue all failed versions in this tenant (select a collection to limit scope)"
              }
              className="inline-flex items-center gap-2 rounded-lg border border-amber-500/40 bg-amber-950/40 px-4 py-2 text-sm text-amber-100 hover:bg-amber-950/60 disabled:opacity-50"
            >
              <RotateCcw className="h-4 w-4" />
              Reindex failed
            </button>
            <button
              type="button"
              disabled={
                !hasAdminKey || !tenantId || busy || !selectedCollection
              }
              onClick={() => void runReindex("all")}
              title={
                selectedCollection
                  ? `Force-reindex every current version in “${selectedCollection.Name}”`
                  : "Select a collection first to force-reindex it"
              }
              className="inline-flex items-center gap-2 rounded-lg border border-rose-500/40 bg-rose-950/40 px-4 py-2 text-sm text-rose-100 hover:bg-rose-950/60 disabled:opacity-50"
            >
              <Repeat className="h-4 w-4" />
              Reindex all
            </button>
            <button
              type="button"
              disabled={!hasAdminKey || !tenantId || busy}
              onClick={() => void reinit()}
              title="Idempotently create any required collections that are missing (e.g. user_dialog for ghost-agent dialogs)."
              className="inline-flex items-center gap-2 rounded-lg border border-slate-600/50 bg-slate-900/60 px-4 py-2 text-sm text-slate-200 hover:bg-slate-900/80 disabled:opacity-50"
            >
              <RefreshCw className="h-4 w-4" />
              Reinit required
            </button>
            <button
              type="button"
              disabled={!hasAdminKey || !tenantId}
              onClick={() => setCreateOpen(true)}
              className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/40 bg-cyan-950/50 px-4 py-2 text-sm text-cyan-100 hover:bg-cyan-950/70 disabled:opacity-50"
            >
              <FolderPlus className="h-4 w-4" />
              Create collection
            </button>
          </div>
        </div>

        {(err || msg) && (
          <div
            className={
              err
                ? gits.configErrBanner
                : "rounded-lg border border-emerald-500/30 bg-emerald-950/30 px-4 py-3 text-sm text-emerald-100"
            }
          >
            {err || msg}
          </div>
        )}

        {loading ? (
          <p className="text-sm text-slate-500">Loading collections…</p>
        ) : (
          <table className="w-full text-left text-sm">
            <thead className={gits.tableHead}>
              <tr>
                <th className="px-3 py-2">Name</th>
                <th className="px-3 py-2">Index</th>
                <th className="px-3 py-2">Model</th>
                <th className="px-3 py-2">Created</th>
                <th className="px-3 py-2" />
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/80">
              {collections.map((c) => {
                const active = c.ID === selectedId;
                const usage = usageById[c.ID];
                const failed = usage?.VersionsFailed ?? 0;
                const pending = usage?.VersionsPending ?? 0;
                const pendingJobs = usage?.PendingJobs ?? 0;
                return (
                  <tr
                    key={c.ID}
                    className={`${gits.tableRow} cursor-pointer ${active ? "bg-cyan-950/40" : ""}`}
                    onClick={() => {
                      setSelectedId(c.ID);
                      setOpenFailedList(false);
                    }}
                  >
                    <td className="px-3 py-2 font-medium text-slate-200">
                      <span className="inline-flex items-center gap-2">
                        {failed > 0 ? (
                          <AlertTriangle
                            className="h-4 w-4 shrink-0 text-amber-400"
                            aria-label={`${failed} index failure${failed === 1 ? "" : "s"}`}
                          />
                        ) : null}
                        {c.Name}
                        {active ? (
                          <span className="text-[10px] font-normal uppercase tracking-wide text-cyan-400/80">
                            selected
                          </span>
                        ) : null}
                      </span>
                    </td>
                    <td className="px-3 py-2 text-xs">
                      {usage ? (
                        <span className="inline-flex flex-wrap items-center gap-2">
                          {failed > 0 ? (
                            <button
                              type="button"
                              onClick={(e) => {
                                e.stopPropagation();
                                setSelectedId(c.ID);
                                setOpenFailedList(true);
                              }}
                              className="rounded border border-amber-500/40 bg-amber-950/50 px-1.5 py-0.5 font-mono text-amber-200 hover:bg-amber-900/60"
                              title="Show failed versions"
                            >
                              {failed} failed
                            </button>
                          ) : (
                            <span className="text-slate-500">ok</span>
                          )}
                          {pending > 0 || pendingJobs > 0 ? (
                            <span className="rounded border border-slate-600/50 bg-slate-900/60 px-1.5 py-0.5 font-mono text-slate-300">
                              {pendingJobs > 0
                                ? `${pendingJobs} jobs`
                                : `${pending} pending`}
                            </span>
                          ) : null}
                        </span>
                      ) : (
                        <span className="text-slate-600">…</span>
                      )}
                    </td>
                    <td className="px-3 py-2 font-mono text-xs text-slate-500">
                      {c.EmbeddingModel}
                    </td>
                    <td className="px-3 py-2 text-slate-400">
                      {new Date(c.CreatedAt).toLocaleString()}
                    </td>
                    <td className="px-3 py-2 text-right">
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          setDeleteErr(null);
                          setDeleteTarget(c);
                        }}
                        disabled={busy || deleting}
                        className="inline-flex items-center gap-1 text-xs text-rose-400/90 hover:text-rose-300"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                        Delete
                      </button>
                    </td>
                  </tr>
                );
              })}
              {collections.length === 0 ? (
                <tr>
                  <td
                    colSpan={5}
                    className="px-3 py-6 text-center text-slate-500"
                  >
                    {!tenantId
                      ? "Select a tenant above to list collections."
                      : "No collections yet. Create one to get started."}
                  </td>
                </tr>
              ) : null}
            </tbody>
          </table>
        )}
      </div>

      {hasAdminKey && orphans.length > 0 ? (
        <div className={`${gits.card} mt-6 border-amber-500/30 p-6`}>
          <div className="flex items-center gap-2">
            <Unplug className="h-5 w-5 text-amber-400" />
            <h2 className="text-sm font-semibold text-amber-200/90">
              Orphan collections
            </h2>
          </div>
          <p className="mt-1 text-xs text-slate-500">
            These collections belong to a{" "}
            <span className="text-amber-300/90">soft-deleted tenant</span>, so
            they no longer appear under any tenant. Restore the tenant to bring
            it and its collections back, or delete a collection permanently.
          </p>

          <table className="mt-4 w-full text-left text-sm">
            <thead className={gits.tableHead}>
              <tr>
                <th className="px-3 py-2">Name</th>
                <th className="px-3 py-2">Collection ID</th>
                <th className="px-3 py-2">Dead tenant</th>
                <th className="px-3 py-2" />
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/80">
              {orphans.map((o) => (
                <tr key={o.ID} className={gits.tableRow}>
                  <td className="px-3 py-2 font-medium text-slate-200">
                    {o.Name}
                  </td>
                  <td className="px-3 py-2 font-mono text-xs text-slate-500">
                    {o.ID}
                  </td>
                  <td className="px-3 py-2 text-xs text-slate-400">
                    <span className="text-slate-300">{o.TenantName}</span>
                    <span className="ml-2 text-slate-600">
                      deleted {new Date(o.TenantDeletedAt).toLocaleString()}
                    </span>
                  </td>
                  <td className="px-3 py-2">
                    <div className="flex flex-wrap justify-end gap-2">
                      <button
                        type="button"
                        disabled={orphanBusy || orphanDeleting}
                        onClick={() => void restoreTenant(o)}
                        className="inline-flex items-center gap-1 rounded-lg border border-cyan-500/40 bg-cyan-950/50 px-3 py-1.5 text-xs text-cyan-100 hover:bg-cyan-950/70 disabled:opacity-50"
                        title={`Restore tenant “${o.TenantName}”`}
                      >
                        <Undo2 className="h-3.5 w-3.5" />
                        Restore tenant
                      </button>
                      <button
                        type="button"
                        disabled={orphanBusy || orphanDeleting}
                        onClick={() => {
                          setOrphanDeleteErr(null);
                          setOrphanDeleteTarget(o);
                        }}
                        className="inline-flex items-center gap-1 rounded-lg border border-rose-500/40 bg-rose-950/40 px-3 py-1.5 text-xs text-rose-100 hover:bg-rose-950/60 disabled:opacity-50"
                        title={`Delete collection “${o.Name}” permanently`}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                        Delete collection
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}

      <CreateCollectionModal
        open={createOpen}
        tenantId={tenantId}
        onClose={() => setCreateOpen(false)}
        onCreated={onCreated}
      />

      <ConfirmDeleteDialog
        open={deleteTarget != null}
        title="Delete collection"
        message={
          deleteTarget
            ? `This permanently deletes collection “${deleteTarget.Name}” and its indexed documents. Type the collection name to confirm.`
            : ""
        }
        confirmPhrase={deleteTarget?.Name ?? ""}
        deleting={deleting}
        error={deleteErr}
        onConfirm={() => void confirmRemove()}
        onCancel={() => {
          if (deleting) return;
          setDeleteTarget(null);
          setDeleteErr(null);
        }}
      />

      <ConfirmDeleteDialog
        open={orphanDeleteTarget != null}
        title="Delete orphan collection"
        message={
          orphanDeleteTarget
            ? `This permanently deletes collection “${orphanDeleteTarget.Name}” (from soft-deleted tenant “${orphanDeleteTarget.TenantName}”) and its indexed documents. Type the collection name to confirm.`
            : ""
        }
        confirmPhrase={orphanDeleteTarget?.Name ?? ""}
        deleting={orphanDeleting}
        error={orphanDeleteErr}
        onConfirm={() => void confirmRemoveOrphan()}
        onCancel={() => {
          if (orphanDeleting) return;
          setOrphanDeleteTarget(null);
          setOrphanDeleteErr(null);
        }}
      />

      {tenantId && selectedCollection ? (
        <CollectionDetailCard
          tenantId={tenantId}
          collection={selectedCollection}
          refreshKey={detailRefreshKey}
          openFailedList={openFailedList}
          onClose={() => {
            setSelectedId(null);
            setOpenFailedList(false);
          }}
        />
      ) : null}
    </div>
  );
}
