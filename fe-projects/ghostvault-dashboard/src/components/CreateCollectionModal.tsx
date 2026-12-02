import { FolderPlus, Loader2, X } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { createCollection, getAdminConfig } from "../api/ghostvault";
import type { AdminConfig, Collection } from "../api/types";
import { gits } from "../theme/gvUi";

type Props = {
  open: boolean;
  tenantId: string | null;
  onClose: () => void;
  onCreated: (collection: Collection) => void;
};

export default function CreateCollectionModal({
  open,
  tenantId,
  onClose,
  onCreated,
}: Props) {
  const titleId = useId();
  const dialogRef = useRef<HTMLDivElement>(null);

  const [name, setName] = useState("");
  const [embeddingModel, setEmbeddingModel] = useState("");
  const [chunkSize, setChunkSize] = useState("1200");
  const [chunkOverlap, setChunkOverlap] = useState("200");
  const [markdownAware, setMarkdownAware] = useState(true);
  const [embeddingDim, setEmbeddingDim] = useState<number | null>(null);

  const [loadingDefaults, setLoadingDefaults] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setErr(null);
    setName("");
    const load = async () => {
      setLoadingDefaults(true);
      try {
        const cfg: AdminConfig = await getAdminConfig();
        setEmbeddingModel(cfg.embedding.model);
        setEmbeddingDim(cfg.embedding.dim);
        setChunkSize(String(cfg.chunker.size));
        setChunkOverlap(String(cfg.chunker.overlap));
        setMarkdownAware(cfg.chunker.markdown_aware);
      } catch {
        setEmbeddingModel("text-embedding-3-small");
        setEmbeddingDim(1536);
        setChunkSize("1200");
        setChunkOverlap("200");
        setMarkdownAware(true);
      } finally {
        setLoadingDefaults(false);
      }
    };
    void load();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  useEffect(() => {
    if (open) dialogRef.current?.focus();
  }, [open]);

  if (!open) return null;

  const submit = async () => {
    if (!tenantId) {
      setErr("Select a tenant first.");
      return;
    }
    const n = name.trim();
    if (!n) {
      setErr("Collection name is required.");
      return;
    }
    const cs = Number(chunkSize);
    const co = Number(chunkOverlap);
    if (!Number.isFinite(cs) || cs <= 0) {
      setErr("Chunk size must be a positive number.");
      return;
    }
    if (!Number.isFinite(co) || co < 0 || co >= cs) {
      setErr("Chunk overlap must be non-negative and less than chunk size.");
      return;
    }
    if (!embeddingModel.trim()) {
      setErr("Embedding model ID is required.");
      return;
    }

    setSubmitting(true);
    setErr(null);
    try {
      const col = await createCollection(tenantId, {
        name: n,
        embedding_model: embeddingModel.trim(),
        chunk_size: Math.floor(cs),
        chunk_overlap: Math.floor(co),
        markdown_aware: markdownAware,
      });
      onCreated(col);
      onClose();
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Create failed");
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-[200] flex items-center justify-center bg-black/75 p-4 backdrop-blur-md"
      role="presentation"
      onClick={() => onClose()}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        className={`${gits.card} w-full max-w-lg p-6`}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-start justify-between gap-4">
          <h2 id={titleId} className="text-xl font-semibold text-slate-100">
            Create collection
          </h2>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg border border-slate-600/60 p-1.5 text-slate-400 hover:text-slate-200"
            aria-label="Close"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
        <p className="mt-2 text-sm text-slate-400">
          Indexing settings are copied from cluster defaults and{" "}
          <strong className="font-normal text-slate-300">
            cannot be changed
          </strong>{" "}
          after create.
        </p>

        {loadingDefaults ? (
          <p className="mt-4 flex items-center gap-2 text-sm text-slate-500">
            <Loader2 className="h-4 w-4 animate-spin" />
            Loading defaults…
          </p>
        ) : (
          <div className="mt-4 space-y-4">
            <label className="block">
              <span className={gits.hudLabel}>Name</span>
              <input
                type="text"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="docs"
                className={`mt-2 w-full ${gits.input}`}
              />
            </label>
            <label className="block">
              <span className={gits.hudLabel}>Embedding model ID</span>
              <input
                type="text"
                value={embeddingModel}
                onChange={(e) => setEmbeddingModel(e.target.value)}
                className={`mt-2 w-full ${gits.input} font-mono text-xs`}
              />
              {embeddingDim != null ? (
                <p className="mt-1 text-xs text-slate-500">
                  Vector dimension: {embeddingDim} (cluster-wide, fixed at
                  create)
                </p>
              ) : null}
            </label>
            <div className="grid gap-4 sm:grid-cols-2">
              <label>
                <span className={gits.hudLabel}>Chunk size</span>
                <input
                  type="number"
                  min={1}
                  value={chunkSize}
                  onChange={(e) => setChunkSize(e.target.value)}
                  className={`mt-2 w-full ${gits.input}`}
                />
              </label>
              <label>
                <span className={gits.hudLabel}>Chunk overlap</span>
                <input
                  type="number"
                  min={0}
                  value={chunkOverlap}
                  onChange={(e) => setChunkOverlap(e.target.value)}
                  className={`mt-2 w-full ${gits.input}`}
                />
              </label>
            </div>
            <label className="flex items-center gap-2 text-sm text-slate-400">
              <input
                type="checkbox"
                checked={markdownAware}
                onChange={(e) => setMarkdownAware(e.target.checked)}
                className="rounded border-cyan-500/40"
              />
              Markdown-aware chunking
            </label>
          </div>
        )}

        {err ? (
          <div className={`mt-4 ${gits.configErrBanner}`}>{err}</div>
        ) : null}

        <div className="mt-6 flex justify-end gap-3">
          <button type="button" onClick={onClose} className={gits.btnGhostSm}>
            Cancel
          </button>
          <button
            type="button"
            disabled={submitting || loadingDefaults || !tenantId}
            onClick={() => void submit()}
            className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/40 bg-cyan-950/50 px-4 py-2 text-sm text-cyan-100 hover:bg-cyan-950/70 disabled:opacity-50"
          >
            {submitting ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <FolderPlus className="h-4 w-4" />
            )}
            Create collection
          </button>
        </div>
      </div>
    </div>
  );
}
