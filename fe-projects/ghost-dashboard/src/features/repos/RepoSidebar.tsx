import { useCallback, useEffect, useState } from "react";
import {
  ChevronLeft,
  ChevronRight,
  Loader2,
  Plus,
  RefreshCw,
  Settings,
} from "lucide-react";
import { gits } from "../../theme/gitsUi";
import type { RepoContext } from "../chat/types";
import { CredentialSettings } from "./CredentialSettings";
import { RepoCard } from "./RepoCard";
import { cloneWorkspaceRepo, fetchWorkspaceRepos } from "./repoApi";
import type { WorkspaceRepoEntry } from "./types";

export function RepoSidebar({
  agentId,
  selected,
  onSelect,
}: {
  agentId: string;
  selected: RepoContext | null;
  onSelect: (ctx: RepoContext | null) => void;
}) {
  const [collapsed, setCollapsed] = useState(false);
  const [repos, setRepos] = useState<WorkspaceRepoEntry[]>([]);
  const [loading, setLoading] = useState(true);
  const [cloneUrl, setCloneUrl] = useState("");
  const [cloneBranch, setCloneBranch] = useState("");
  const [cloneBusy, setCloneBusy] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [listError, setListError] = useState<string | null>(null);

  const refresh = useCallback(async () => {
    setLoading(true);
    setListError(null);
    try {
      setRepos(await fetchWorkspaceRepos(agentId));
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setListError(msg);
      console.error(e);
    } finally {
      setLoading(false);
    }
  }, [agentId]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const doClone = async () => {
    const url = cloneUrl.trim();
    if (!url) return;
    setCloneBusy(true);
    try {
      await cloneWorkspaceRepo(agentId, {
        url,
        branch: cloneBranch.trim() || undefined,
      });
      setCloneUrl("");
      setCloneBranch("");
      await refresh();
    } catch (e) {
      alert(e instanceof Error ? e.message : String(e));
    } finally {
      setCloneBusy(false);
    }
  };

  if (collapsed) {
    return (
      <div className="flex min-h-0 w-12 shrink-0 flex-col self-stretch border-l border-cyan-500/15 bg-slate-950/90 py-1.5">
        <div className="flex shrink-0 flex-col items-center gap-1 px-0.5">
          <button
            type="button"
            title="Expand repos"
            onClick={() => setCollapsed(false)}
            className="rounded-lg p-1.5 text-cyan-400/80 hover:bg-slate-900"
          >
            <ChevronLeft className="h-4 w-4" />
          </button>
          <div
            className="flex h-5 w-full items-center justify-center font-mono text-[10px] text-slate-400"
            title={
              listError ??
              `${repos.length} repo${repos.length === 1 ? "" : "s"}`
            }
          >
            {loading ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin text-cyan-500/70" />
            ) : listError ? (
              <span className="cursor-help text-amber-400" title={listError}>
                !
              </span>
            ) : (
              <span>{repos.length}</span>
            )}
          </div>
          <button
            type="button"
            title="Expand to clone"
            onClick={() => setCollapsed(false)}
            className="rounded-lg p-1.5 text-slate-500 hover:bg-slate-900 hover:text-cyan-400"
          >
            <Plus className="h-4 w-4" />
          </button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-1 pb-1">
          {repos.map((r) => {
            const isSel = selected?.name === r.name;
            return (
              <button
                key={r.name}
                type="button"
                title={`${r.name}${r.branch ? ` (${r.branch})` : ""}`}
                onClick={() =>
                  isSel
                    ? onSelect(null)
                    : onSelect({
                        name: r.name,
                        branch: r.branch,
                        path: `repos/${r.name}`,
                      })
                }
                className={`mb-1 w-full max-w-full truncate rounded border px-1 py-0.5 text-left font-mono text-[10px] leading-tight transition-colors ${
                  isSel
                    ? "border-cyan-500/50 bg-cyan-950/45 text-cyan-100"
                    : "border-transparent bg-slate-900/40 text-slate-400 hover:border-cyan-500/20 hover:text-slate-200"
                }`}
              >
                {r.name}
              </button>
            );
          })}
        </div>
      </div>
    );
  }

  return (
    <div className="flex min-h-0 w-72 shrink-0 flex-col self-stretch border-l border-cyan-500/15 bg-slate-950/90">
      <div className="flex items-center justify-between border-b border-cyan-500/15 px-2 py-2">
        <span className={gits.hudLabel}>Repos</span>
        <div className="flex items-center gap-0.5">
          <button
            type="button"
            title="Refresh list"
            onClick={() => void refresh()}
            className="rounded-lg p-1.5 text-slate-500 hover:bg-slate-900 hover:text-cyan-400"
          >
            {loading ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <RefreshCw className="h-4 w-4" />
            )}
          </button>
          <button
            type="button"
            title="GitHub token"
            onClick={() => setSettingsOpen(true)}
            className="rounded-lg p-1.5 text-slate-500 hover:bg-slate-900 hover:text-cyan-400"
          >
            <Settings className="h-4 w-4" />
          </button>
          <button
            type="button"
            title="Collapse"
            onClick={() => setCollapsed(true)}
            className="rounded-lg p-1.5 text-slate-500 hover:bg-slate-900"
          >
            <ChevronRight className="h-4 w-4" />
          </button>
        </div>
      </div>

      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto p-2">
        <div className="rounded-lg border border-cyan-500/15 bg-slate-900/40 p-2">
          <p className="mb-1.5 text-[10px] font-medium uppercase tracking-wide text-slate-500">
            Add repo
          </p>
          <input
            value={cloneUrl}
            onChange={(e) => setCloneUrl(e.target.value)}
            placeholder="https://github.com/org/repo.git"
            className={`${gits.input} mb-1.5 w-full !py-1.5 !text-xs`}
          />
          <input
            value={cloneBranch}
            onChange={(e) => setCloneBranch(e.target.value)}
            placeholder="Branch (optional)"
            className={`${gits.input} mb-2 w-full !py-1.5 !text-xs`}
          />
          <button
            type="button"
            disabled={cloneBusy || !cloneUrl.trim()}
            onClick={() => void doClone()}
            className={`${gits.btnGhostSm} w-full !text-xs`}
          >
            {cloneBusy ? (
              <Loader2 className="mx-auto h-4 w-4 animate-spin" />
            ) : (
              "Clone"
            )}
          </button>
        </div>

        {repos.length === 0 && !loading && (
          <p className="px-1 text-center text-xs text-slate-500">
            No repos cloned yet.
          </p>
        )}

        {repos.map((r) => (
          <RepoCard
            key={r.name}
            agentId={agentId}
            repo={r}
            selected={selected?.name === r.name}
            onSelect={() =>
              selected?.name === r.name
                ? onSelect(null)
                : onSelect({
                    name: r.name,
                    branch: r.branch,
                    path: `repos/${r.name}`,
                  })
            }
            onActionDone={() => void refresh()}
          />
        ))}
        {selected?.name && (
          <button
            type="button"
            onClick={() => onSelect(null)}
            className="w-full py-1 text-center text-[10px] text-slate-500 hover:text-slate-300"
          >
            Clear active repo for chat
          </button>
        )}
      </div>

      <CredentialSettings
        agentId={agentId}
        open={settingsOpen}
        onClose={() => setSettingsOpen(false)}
      />
    </div>
  );
}
