import { useState } from "react";
import { GitBranch, Loader2 } from "lucide-react";
import { gits } from "../../theme/gitsUi";
import type { WorkspaceRepoEntry } from "./types";
import { workspaceRepoAction } from "./repoApi";

export function RepoCard({
  agentId,
  repo,
  selected,
  onSelect,
  onActionDone,
}: {
  agentId: string;
  repo: WorkspaceRepoEntry;
  selected: boolean;
  onSelect: () => void;
  onActionDone: () => void;
}) {
  const [busy, setBusy] = useState<string | null>(null);

  const run = async (action: "pull" | "push" | "status" | "remove") => {
    setBusy(action);
    try {
      await workspaceRepoAction(agentId, repo.name, action);
      onActionDone();
    } catch (e) {
      console.error(e);
      alert(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(null);
    }
  };

  return (
    <div
      className={`rounded-lg border px-2.5 py-2 transition-colors ${
        selected
          ? "border-cyan-500/50 bg-cyan-950/35"
          : "border-cyan-500/15 bg-slate-900/50"
      }`}
    >
      <button type="button" onClick={onSelect} className="w-full text-left">
        <div className="flex items-center gap-1.5 font-medium text-slate-200">
          <GitBranch className="h-3.5 w-3.5 shrink-0 text-cyan-500/70" />
          <span className="truncate text-sm">{repo.name}</span>
        </div>
        <p className="mt-0.5 truncate font-mono text-[10px] text-slate-500">
          {repo.branch}
        </p>
        <p className="truncate text-[10px] text-slate-500">{repo.status}</p>
      </button>
      <div className="mt-2 flex flex-wrap gap-1">
        {(["pull", "push", "status"] as const).map((a) => (
          <button
            key={a}
            type="button"
            disabled={busy !== null}
            onClick={() => void run(a)}
            className={
              gits.btnGhostSm + " !px-2 !py-0.5 !text-[10px] capitalize"
            }
          >
            {busy === a ? <Loader2 className="h-3 w-3 animate-spin" /> : a}
          </button>
        ))}
        <button
          type="button"
          disabled={busy !== null}
          onClick={() => {
            if (confirm(`Remove ${repo.name} from workspace?`))
              void run("remove");
          }}
          className={
            gits.btnGhostSm +
            " !px-2 !py-0.5 !text-[10px] text-red-300/90 hover:border-red-500/40"
          }
        >
          {busy === "remove" ? (
            <Loader2 className="h-3 w-3 animate-spin" />
          ) : (
            "Remove"
          )}
        </button>
      </div>
    </div>
  );
}
