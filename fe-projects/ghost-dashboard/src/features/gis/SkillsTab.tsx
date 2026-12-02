import { Fragment, useCallback, useEffect, useState } from "react";
import { CheckCircle2, Loader2, RefreshCw, Sparkles } from "lucide-react";
import { api } from "../../api/client";
import { ghostPaths, unwrapSkillsCatalog } from "../../api/ghostPaths";
import { gits } from "../../theme/gitsUi";
import { SkillKnowledgeMarkdown } from "./skillKnowledgeMarkdown";

interface CatalogEntry {
  name: string;
  description: string;
}

function formatKnowledgeMd(value: unknown): string {
  if (value == null) return "—";
  if (typeof value === "string") return value === "" ? "—" : value;
  return String(value);
}

export function SkillsTab() {
  const [catalog, setCatalog] = useState<CatalogEntry[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [expandedName, setExpandedName] = useState<string | null>(null);
  const [detail, setDetail] = useState<Record<string, unknown> | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    const res = await api.get<unknown>(ghostPaths.skillsCatalog());
    if (res.success && res.data !== undefined) {
      setCatalog(unwrapSkillsCatalog(res.data));
    } else {
      setError(res.error || "Failed to load catalog");
    }
    setLoading(false);
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const toggleDetail = async (name: string) => {
    if (expandedName === name) {
      setExpandedName(null);
      setDetail(null);
      return;
    }
    setExpandedName(name);
    setDetail(null);
    setDetailLoading(true);
    const res = await api.get<Record<string, unknown>>(
      ghostPaths.skillCatalogDetail(name),
    );
    if (res.success && res.data) {
      setDetail(res.data);
    } else {
      setDetail({ error: res.error || "Failed to load" });
    }
    setDetailLoading(false);
  };

  if (loading) {
    return (
      <div
        className={`${gits.card} flex flex-col items-center justify-center gap-4 py-16`}
      >
        <Loader2
          className="h-8 w-8 animate-spin text-violet-400/80"
          aria-hidden
        />
        <p className="text-sm text-slate-400">Loading skills catalog…</p>
      </div>
    );
  }

  if (error) {
    return (
      <div className="space-y-4">
        <div className={gits.configErrBanner}>{error}</div>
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

  if (catalog.length === 0) {
    return (
      <div className="space-y-4">
        <div className="relative overflow-hidden rounded-2xl border border-violet-500/20 bg-gradient-to-br from-violet-950/35 to-slate-950/90 p-6">
          <p className="text-sm text-slate-300">The skills catalog is empty.</p>
          <button
            type="button"
            onClick={() => void load()}
            className="mt-3 inline-flex items-center gap-2 rounded-lg border border-violet-500/35 bg-violet-950/30 px-3 py-2 text-sm text-violet-100 transition hover:border-violet-400/50"
          >
            <RefreshCw className="h-4 w-4" aria-hidden />
            Refresh
          </button>
        </div>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <div className="relative overflow-hidden rounded-2xl border border-violet-500/25 bg-gradient-to-br from-violet-950/45 via-fuchsia-950/20 to-slate-950/90 p-6 shadow-[0_0_40px_-12px_rgba(139,92,246,0.22)]">
        <div className="pointer-events-none absolute -right-10 -top-10 h-40 w-40 rounded-full bg-fuchsia-500/10 blur-3xl" />
        <div className="relative">
          <span className="inline-flex items-center gap-1.5 rounded-full bg-violet-500/15 px-3 py-1 text-xs font-medium text-violet-200 ring-1 ring-violet-400/30">
            <Sparkles className="h-3.5 w-3.5" aria-hidden />
            Global catalog
          </span>
          <h2 className="mt-3 text-lg font-semibold text-slate-50">
            Skills the engine knows about
          </h2>
          <p className="mt-2 max-w-2xl text-sm leading-relaxed text-slate-300">
            Each row is a registered skill. Click a name to expand and view the
            skill&apos;s <span className="text-slate-200">knowledge</span> body
            from SKILL.md (rendered as markdown).
          </p>
          <ul className="mt-4 grid gap-2 sm:grid-cols-2">
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <CheckCircle2
                className="mt-0.5 h-4 w-4 shrink-0 text-fuchsia-400/90"
                aria-hidden
              />
              <span>
                Names are stable identifiers; descriptions are short summaries
                for the table.
              </span>
            </li>
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <CheckCircle2
                className="mt-0.5 h-4 w-4 shrink-0 text-violet-400/90"
                aria-hidden
              />
              <span>
                Per-agent learned skills are separate—this list is the shared
                catalog.
              </span>
            </li>
          </ul>
        </div>
      </div>

      <div className="flex flex-wrap justify-end gap-2">
        <button
          type="button"
          onClick={() => void load()}
          className="inline-flex items-center gap-2 rounded-lg border border-violet-500/35 bg-slate-950/60 px-4 py-2 text-sm text-violet-100 shadow-sm transition hover:border-violet-400/50 hover:bg-violet-950/30"
        >
          <RefreshCw className="h-4 w-4" aria-hidden />
          Refresh catalog
        </button>
      </div>

      <div className={`${gits.card} overflow-hidden p-0`}>
        <div className="border-b border-violet-500/20 bg-gradient-to-r from-slate-950 via-violet-950/30 to-slate-950 px-4 py-3">
          <span className={gits.hudLabel}>Registered skills</span>
          <p className="mt-0.5 text-xs text-slate-500">
            Click a name again to collapse.
          </p>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead>
              <tr className="bg-gradient-to-r from-slate-900/95 to-violet-950/40 text-left text-xs font-semibold uppercase tracking-wider text-violet-200/90">
                <th className="px-5 py-3">Name</th>
                <th className="px-5 py-3">Description</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/90">
              {catalog.map((row) => {
                const isOpen = expandedName === row.name;
                return (
                  <Fragment key={row.name}>
                    <tr className="transition-colors hover:bg-violet-950/15">
                      <td className="px-5 py-3">
                        <button
                          type="button"
                          onClick={() => void toggleDetail(row.name)}
                          aria-expanded={isOpen}
                          className={`rounded-md border px-2 py-1 font-mono text-sm transition ${
                            isOpen
                              ? "border-cyan-400/55 bg-cyan-950/55 text-cyan-100"
                              : "border-cyan-500/20 bg-cyan-950/25 text-cyan-200 hover:border-cyan-400/45 hover:bg-cyan-950/45"
                          }`}
                        >
                          {row.name}
                        </button>
                      </td>
                      <td className="max-w-xl px-5 py-3 text-slate-400">
                        {row.description || "—"}
                      </td>
                    </tr>
                    {isOpen && (
                      <tr className="bg-slate-950/40">
                        <td
                          colSpan={2}
                          className="border-t border-violet-500/15 px-5 py-4"
                        >
                          <div className="text-[11px] font-medium uppercase tracking-wider text-violet-300/80">
                            Knowledge
                          </div>
                          {detailLoading && (
                            <div className="flex justify-center py-8 text-slate-400">
                              <Loader2
                                className="h-6 w-6 animate-spin text-violet-400/80"
                                aria-hidden
                              />
                            </div>
                          )}
                          {detail && !detailLoading && "error" in detail && (
                            <p className="text-sm text-rose-300/90">
                              {String(detail.error)}
                            </p>
                          )}
                          {detail && !detailLoading && !("error" in detail) && (
                            <SkillKnowledgeMarkdown
                              source={formatKnowledgeMd(detail.knowledge)}
                            />
                          )}
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  );
}
