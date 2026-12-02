import type {
  ExtensionGroup,
  FolderScanResult,
  SkippedSummary,
} from "../lib/folderImport";
import { formatBytes } from "../lib/folderImport";
import { gits } from "../theme/gvUi";

function SkippedBlock({ skipped }: { skipped: SkippedSummary }) {
  const items: string[] = [];
  if (skipped.hiddenPaths > 0) {
    items.push(`${skipped.hiddenPaths} hidden path(s)`);
  }
  if (skipped.vendorPaths > 0) {
    items.push(`${skipped.vendorPaths} vendor dir path(s)`);
  }
  if (skipped.unsupported > 0) {
    items.push(`${skipped.unsupported} unsupported extension(s)`);
  }
  if (skipped.oversize > 0) {
    items.push(`${skipped.oversize} oversize file(s)`);
  }
  if (items.length === 0) return null;

  return (
    <div className="rounded-lg border border-amber-500/25 bg-amber-950/20 px-3 py-2 text-sm text-amber-100/90">
      <span className="font-medium text-amber-200/90">Skipped: </span>
      {items.join(" · ")}
    </div>
  );
}

function GroupLine({ group }: { group: ExtensionGroup }) {
  const extLabel = group.ext ? `.${group.ext}` : "(no ext)";
  return (
    <div
      className={`rounded-lg border px-3 py-2 text-sm ${
        group.supported
          ? "border-cyan-500/20 bg-slate-900/60 text-slate-200"
          : "border-slate-600/30 bg-slate-900/40 text-slate-500"
      }`}
    >
      <span className="font-mono text-cyan-300/90">{extLabel}</span>
      <span className="mx-2 text-slate-600">·</span>
      <span>
        {group.count} file{group.count === 1 ? "" : "s"}
      </span>
      <span className="mx-2 text-slate-600">·</span>
      <span>{formatBytes(group.totalBytes)}</span>
      <span className="mx-2 text-slate-600">·</span>
      <span className="text-slate-400">
        {group.label} · {group.formatLabel}
      </span>
    </div>
  );
}

interface FolderScanSummaryProps {
  scan: FolderScanResult;
}

export default function FolderScanSummary({ scan }: FolderScanSummaryProps) {
  const { stats, groups, formatGroups, skipped, rootFolderName } = scan;

  return (
    <div className="space-y-3">
      <span className={gits.hudLabel}>Scan summary</span>
      <div className="max-h-64 space-y-2 overflow-y-auto rounded-xl border border-cyan-500/15 bg-slate-950/50 p-3">
        <div className="rounded-lg border border-cyan-500/30 bg-cyan-950/30 px-3 py-2 text-sm text-cyan-100">
          Scanned <strong>{stats.totalFiles}</strong> file
          {stats.totalFiles === 1 ? "" : "s"} in{" "}
          <strong>{stats.folderCount}</strong> folder
          {stats.folderCount === 1 ? "" : "s"} (
          <strong>{formatBytes(stats.totalBytes)}</strong> total)
          {rootFolderName ? (
            <>
              {" "}
              from <code className="text-cyan-200/80">{rootFolderName}</code>
            </>
          ) : null}
        </div>

        {groups.map((g) => (
          <GroupLine key={g.ext || "(none)"} group={g} />
        ))}

        {formatGroups.length > 0 ? (
          <div className="rounded-lg border border-slate-700/60 bg-slate-900/40 px-3 py-2 text-xs text-slate-400">
            <span className="font-medium text-slate-300">By format: </span>
            {formatGroups.map((fg, i) => (
              <span key={fg.format}>
                {i > 0 ? " · " : ""}
                {fg.label} ({fg.count})
              </span>
            ))}
          </div>
        ) : null}

        <SkippedBlock skipped={skipped} />

        <div className="rounded-lg border border-emerald-500/25 bg-emerald-950/20 px-3 py-2 text-sm text-emerald-100/90">
          Ready to import: <strong>{stats.selectedCount}</strong> file
          {stats.selectedCount === 1 ? "" : "s"} (
          {formatBytes(stats.selectedBytes)})
        </div>
      </div>
    </div>
  );
}
