import { Loader2, X } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import {
  getCollectionStats,
  listDocuments,
  listFailedVersions,
} from "../api/ghostvault";
import type {
  Collection,
  CollectionStatsResponse,
  Document,
  FailedVersionRow,
} from "../api/types";
import { gits } from "../theme/gvUi";

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 ** 2) return `${(n / 1024).toFixed(1)} KiB`;
  if (n < 1024 ** 3) return `${(n / 1024 ** 2).toFixed(1)} MiB`;
  return `${(n / 1024 ** 3).toFixed(2)} GiB`;
}

type Props = {
  tenantId: string;
  collection: Collection;
  /** Bump to reload stats/docs after reindex. */
  refreshKey?: number;
  /** When true, open the failed-versions list on load. */
  openFailedList?: boolean;
  onClose: () => void;
};

export default function CollectionDetailCard({
  tenantId,
  collection,
  refreshKey = 0,
  openFailedList = false,
  onClose,
}: Props) {
  const [stats, setStats] = useState<CollectionStatsResponse | null>(null);
  const [documents, setDocuments] = useState<Document[]>([]);
  const [failed, setFailed] = useState<FailedVersionRow[] | null>(null);
  const [failedOpen, setFailedOpen] = useState(openFailedList);
  const [failedLoading, setFailedLoading] = useState(false);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setErr(null);
    try {
      const [st, docs] = await Promise.all([
        getCollectionStats(tenantId, collection.ID),
        listDocuments(tenantId, collection.ID),
      ]);
      setStats(st);
      setDocuments(docs);
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Failed to load collection");
      setStats(null);
      setDocuments([]);
    } finally {
      setLoading(false);
    }
  }, [tenantId, collection.ID]);

  const loadFailed = useCallback(async () => {
    setFailedLoading(true);
    try {
      const rows = await listFailedVersions(tenantId, collection.ID);
      setFailed(rows);
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Failed to load failed versions");
      setFailed([]);
    } finally {
      setFailedLoading(false);
    }
  }, [tenantId, collection.ID]);

  useEffect(() => {
    void load();
    setFailed(null);
  }, [load, refreshKey]);

  useEffect(() => {
    setFailedOpen(openFailedList);
  }, [openFailedList, collection.ID]);

  useEffect(() => {
    if (failedOpen && failed === null && !failedLoading) {
      void loadFailed();
    }
  }, [failedOpen, failed, failedLoading, loadFailed]);

  useEffect(() => {
    if (refreshKey > 0 && failedOpen) {
      void loadFailed();
    }
  }, [refreshKey, failedOpen, loadFailed]);

  const usage = stats?.usage;

  const toggleFailed = () => {
    setFailedOpen((open) => {
      const next = !open;
      if (next && failed === null) {
        void loadFailed();
      }
      return next;
    });
  };

  return (
    <div className={`${gits.card} mt-6 border-cyan-500/30 p-6`}>
      <div className="flex items-start justify-between gap-4">
        <div>
          <h2 className="text-lg font-semibold text-slate-100">
            {collection.Name}
          </h2>
          <p className="mt-1 font-mono text-xs text-slate-500">
            {collection.ID}
          </p>
        </div>
        <button
          type="button"
          onClick={onClose}
          className="rounded-lg border border-slate-600/60 p-1.5 text-slate-400 hover:border-slate-500 hover:text-slate-200"
          aria-label="Close collection detail"
        >
          <X className="h-4 w-4" />
        </button>
      </div>

      <dl className="mt-4 grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-3">
        <div>
          <dt className={gits.hudLabel}>Created</dt>
          <dd className="text-slate-200">
            {new Date(collection.CreatedAt).toLocaleString()}
          </dd>
        </div>
        <div>
          <dt className={gits.hudLabel}>Embedding model</dt>
          <dd className="font-mono text-xs text-slate-200">
            {collection.EmbeddingModel}
          </dd>
        </div>
        <div>
          <dt className={gits.hudLabel}>Vector dim</dt>
          <dd className="font-mono text-slate-200">
            {collection.EmbeddingDim}
          </dd>
        </div>
        <div>
          <dt className={gits.hudLabel}>Chunk size / overlap</dt>
          <dd className="font-mono text-slate-200">
            {collection.ChunkSize} / {collection.ChunkOverlap}
          </dd>
        </div>
        <div>
          <dt className={gits.hudLabel}>Markdown-aware</dt>
          <dd className="text-slate-200">
            {collection.MarkdownAware ? "yes" : "no"}
          </dd>
        </div>
      </dl>
      <p className="mt-2 text-xs text-slate-500">
        Indexing settings are fixed at create time and cannot be changed. Chunk
        size and overlap apply to all documents; content format (plain,
        markdown, code, etc.) is set per document at ingest.
      </p>

      {loading ? (
        <p className="mt-6 flex items-center gap-2 text-sm text-slate-500">
          <Loader2 className="h-4 w-4 animate-spin" />
          Loading statistics…
        </p>
      ) : err && !usage ? (
        <div className={`mt-4 ${gits.configErrBanner}`}>{err}</div>
      ) : usage ? (
        <>
          <h3 className="mt-6 text-sm font-semibold text-cyan-200/90">
            Statistics
          </h3>
          <dl className="mt-3 grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-4">
            <div>
              <dt className={gits.hudLabel}>Documents</dt>
              <dd className="text-2xl font-semibold tabular-nums text-slate-100">
                {usage.DocumentCount}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Versions</dt>
              <dd className="text-2xl font-semibold tabular-nums text-slate-100">
                {usage.VersionCount}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Storage (current)</dt>
              <dd className="text-2xl font-semibold tabular-nums text-slate-100">
                {formatBytes(usage.BytesUsed)}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Chunks / embeddings</dt>
              <dd className="text-2xl font-semibold tabular-nums text-slate-100">
                {usage.ChunkCount} / {usage.EmbeddingCount}
              </dd>
            </div>
          </dl>

          <h3 className="mt-6 text-sm font-semibold text-cyan-200/90">
            Indexing
          </h3>
          <dl className="mt-3 grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-5">
            <div>
              <dt className={gits.hudLabel}>Ready</dt>
              <dd className="font-mono text-lg text-emerald-300/90">
                {usage.VersionsReady}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Pending</dt>
              <dd className="font-mono text-lg text-amber-300/90">
                {usage.VersionsPending}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Failed</dt>
              <dd>
                {usage.VersionsFailed > 0 ? (
                  <button
                    type="button"
                    onClick={toggleFailed}
                    className="font-mono text-lg text-rose-300/90 underline decoration-rose-500/50 underline-offset-2 hover:text-rose-200"
                    title={
                      failedOpen
                        ? "Hide failed versions"
                        : "Show failed versions"
                    }
                  >
                    {usage.VersionsFailed}
                  </button>
                ) : (
                  <span className="font-mono text-lg text-rose-300/90">0</span>
                )}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Jobs (pending)</dt>
              <dd className="font-mono text-lg text-slate-200">
                {usage.PendingJobs}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Jobs (failed)</dt>
              <dd className="font-mono text-lg text-slate-200">
                {usage.FailedJobs}
              </dd>
            </div>
          </dl>

          {failedOpen ? (
            <div className="mt-4">
              <h4 className="text-xs font-semibold uppercase tracking-wide text-rose-300/80">
                Failed versions
                {failed && failed.length >= 500 ? (
                  <span className="ml-2 font-normal normal-case text-slate-500">
                    (showing first 500)
                  </span>
                ) : null}
              </h4>
              {failedLoading ? (
                <p className="mt-2 flex items-center gap-2 text-sm text-slate-500">
                  <Loader2 className="h-4 w-4 animate-spin" />
                  Loading failed versions…
                </p>
              ) : failed && failed.length === 0 ? (
                <p className="mt-2 text-sm text-slate-500">
                  No failed current versions.
                </p>
              ) : failed ? (
                <ul className="mt-2 max-h-64 overflow-y-auto rounded-lg border border-rose-500/30 bg-rose-950/20">
                  {failed.map((row) => (
                    <li
                      key={row.version_id}
                      className="border-b border-rose-900/40 px-3 py-2 last:border-0"
                    >
                      <div className="font-mono text-xs text-slate-200">
                        {row.path}
                      </div>
                      <div className="mt-0.5 text-xs text-rose-300/90">
                        {row.error?.trim() || "(no error message)"}
                      </div>
                    </li>
                  ))}
                </ul>
              ) : null}
            </div>
          ) : null}

          <div className="mt-6 flex flex-wrap gap-3 text-xs">
            <Link to="/" className="text-cyan-400/90 hover:text-cyan-300">
              Inject documents →
            </Link>
            <Link
              to="/retrieval"
              className="text-cyan-400/90 hover:text-cyan-300"
            >
              Search tenant →
            </Link>
          </div>

          <h3 className="mt-6 text-sm font-semibold text-cyan-200/90">
            Documents
            {documents.length >= 200 ? (
              <span className="ml-2 font-normal text-slate-500">
                (showing first 200)
              </span>
            ) : null}
          </h3>
          {documents.length === 0 ? (
            <p className="mt-2 text-sm text-slate-500">No documents yet.</p>
          ) : (
            <ul className="mt-2 max-h-48 overflow-y-auto rounded-lg border border-slate-800/80 bg-slate-950/50">
              {documents.map((d) => (
                <li
                  key={d.ID}
                  className="border-b border-slate-800/60 px-3 py-1.5 font-mono text-xs text-slate-300 last:border-0"
                >
                  {d.Path}
                </li>
              ))}
            </ul>
          )}
        </>
      ) : null}
    </div>
  );
}
