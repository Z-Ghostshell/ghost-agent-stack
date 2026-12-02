import { ChevronDown, ChevronRight, FileText, Folder } from "lucide-react";
import { useMemo, useState } from "react";
import type { FolderTreeNode, ScannedFile } from "../lib/folderImport";
import { formatBytes } from "../lib/folderImport";

type CheckState = boolean | "indeterminate";

function folderCheckState(node: FolderTreeNode): CheckState {
  const files = collectFiles(node);
  if (files.length === 0) return false;
  const selectable = files.filter((f) => !f.skipReason);
  if (selectable.length === 0) return false;
  const selected = selectable.filter((f) => f.selected);
  if (selected.length === 0) return false;
  if (selected.length === selectable.length) return true;
  return "indeterminate";
}

function collectFiles(node: FolderTreeNode): ScannedFile[] {
  if (node.type === "file" && node.file) return [node.file];
  const out: ScannedFile[] = [];
  for (const child of node.children ?? []) {
    out.push(...collectFiles(child));
  }
  return out;
}

function collectFolderPaths(nodes: FolderTreeNode[]): string[] {
  const paths: string[] = [];
  for (const node of nodes) {
    if (node.type === "folder") {
      paths.push(node.path);
      paths.push(...collectFolderPaths(node.children ?? []));
    }
  }
  return paths;
}

interface TreeNodeProps {
  node: FolderTreeNode;
  depth: number;
  expanded: Set<string>;
  onToggleExpand: (path: string) => void;
  onToggleFile: (fileId: string, selected: boolean) => void;
  onToggleFolder: (node: FolderTreeNode, selected: boolean) => void;
}

function TreeNodeRow({
  node,
  depth,
  expanded,
  onToggleExpand,
  onToggleFile,
  onToggleFolder,
}: TreeNodeProps) {
  const isFolder = node.type === "folder";
  const isOpen = isFolder && expanded.has(node.path);
  const checkState = isFolder
    ? folderCheckState(node)
    : (node.file?.selected ?? false);

  const muted = node.file?.skipReason != null;
  const paddingLeft = depth * 16 + 4;

  const handleCheck = () => {
    if (isFolder) {
      const next = checkState !== true;
      onToggleFolder(node, next);
    } else if (node.file && !node.file.skipReason) {
      onToggleFile(node.file.id, !node.file.selected);
    }
  };

  return (
    <>
      <div
        className={`flex items-center gap-1.5 rounded py-0.5 pr-2 hover:bg-cyan-950/30 ${
          muted ? "text-slate-500" : "text-slate-300"
        }`}
        style={{ paddingLeft }}
        title={node.file?.skipReason}
      >
        {isFolder ? (
          <button
            type="button"
            onClick={() => onToggleExpand(node.path)}
            className="shrink-0 rounded p-0.5 text-slate-400 hover:text-cyan-300"
            aria-label={isOpen ? "Collapse" : "Expand"}
          >
            {isOpen ? (
              <ChevronDown className="h-3.5 w-3.5" />
            ) : (
              <ChevronRight className="h-3.5 w-3.5" />
            )}
          </button>
        ) : (
          <span className="w-5 shrink-0" />
        )}

        <input
          type="checkbox"
          checked={checkState === true}
          ref={(el) => {
            if (el) el.indeterminate = checkState === "indeterminate";
          }}
          disabled={!!node.file?.skipReason}
          onChange={handleCheck}
          className="rounded border-cyan-500/40 disabled:opacity-40"
        />

        {isFolder ? (
          <Folder className="h-3.5 w-3.5 shrink-0 text-cyan-500/70" />
        ) : (
          <FileText className="h-3.5 w-3.5 shrink-0 text-slate-500" />
        )}

        <span className="min-w-0 flex-1 truncate font-mono text-xs">
          {node.name}
        </span>

        {node.file ? (
          <span className="shrink-0 text-[10px] text-slate-500">
            {formatBytes(node.file.file.size)}
          </span>
        ) : null}
      </div>

      {isFolder && isOpen
        ? (node.children ?? []).map((child) => (
            <TreeNodeRow
              key={child.path}
              node={child}
              depth={depth + 1}
              expanded={expanded}
              onToggleExpand={onToggleExpand}
              onToggleFile={onToggleFile}
              onToggleFolder={onToggleFolder}
            />
          ))
        : null}
    </>
  );
}

interface FolderImportTreeProps {
  tree: FolderTreeNode[];
  onToggleFile: (fileId: string, selected: boolean) => void;
  onToggleFolder: (node: FolderTreeNode, selected: boolean) => void;
  onSelectAllSupported: () => void;
  onDeselectAll: () => void;
}

export default function FolderImportTree({
  tree,
  onToggleFile,
  onToggleFolder,
  onSelectAllSupported,
  onDeselectAll,
}: FolderImportTreeProps) {
  const allFolderPaths = useMemo(() => collectFolderPaths(tree), [tree]);
  const [expanded, setExpanded] = useState<Set<string>>(
    () => new Set(allFolderPaths),
  );

  const toggleExpand = (path: string) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(path)) next.delete(path);
      else next.add(path);
      return next;
    });
  };

  const expandAll = () => setExpanded(new Set(allFolderPaths));
  const collapseAll = () => setExpanded(new Set());

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-[10px] font-semibold uppercase tracking-[0.2em] text-cyan-500/80">
          Confirm import
        </span>
        <div className="ml-auto flex flex-wrap gap-2">
          <button
            type="button"
            onClick={onSelectAllSupported}
            className="rounded border border-cyan-500/25 bg-slate-950/50 px-2 py-1 text-xs text-slate-300 hover:bg-cyan-950/30"
          >
            Select all supported
          </button>
          <button
            type="button"
            onClick={onDeselectAll}
            className="rounded border border-cyan-500/25 bg-slate-950/50 px-2 py-1 text-xs text-slate-300 hover:bg-cyan-950/30"
          >
            Deselect all
          </button>
          <button
            type="button"
            onClick={expandAll}
            className="rounded border border-cyan-500/25 bg-slate-950/50 px-2 py-1 text-xs text-slate-300 hover:bg-cyan-950/30"
          >
            Expand all
          </button>
          <button
            type="button"
            onClick={collapseAll}
            className="rounded border border-cyan-500/25 bg-slate-950/50 px-2 py-1 text-xs text-slate-300 hover:bg-cyan-950/30"
          >
            Collapse all
          </button>
        </div>
      </div>

      <div className="max-h-80 overflow-y-auto rounded-xl border border-cyan-500/15 bg-slate-950/50 p-2">
        {tree.map((node) => (
          <TreeNodeRow
            key={node.path}
            node={node}
            depth={0}
            expanded={expanded}
            onToggleExpand={toggleExpand}
            onToggleFile={onToggleFile}
            onToggleFolder={onToggleFolder}
          />
        ))}
      </div>
    </div>
  );
}
