import {
  contentFormatFromExtension,
  contentFormatLabel,
  type ContentFormat,
} from "./format";
import {
  extensionFromFilename,
  extensionLabel,
  isSupportedExtension,
  mimeFromFile,
} from "./mime";

export const MAX_INGEST_BYTES = 64 * 1024 * 1024;

const SKIP_DIR_NAMES = new Set([
  ".git",
  "node_modules",
  ".venv",
  "__pycache__",
  "dist",
  "build",
  ".next",
  ".turbo",
]);

export interface ScannedFile {
  id: string;
  file: File;
  relativePath: string;
  vaultPath: string;
  ext: string;
  mime: string;
  contentFormat: ContentFormat;
  supported: boolean;
  selected: boolean;
  skipReason?: string;
}

export interface ExtensionGroup {
  ext: string;
  label: string;
  contentFormat: ContentFormat;
  formatLabel: string;
  count: number;
  totalBytes: number;
  supported: boolean;
}

export interface FormatGroup {
  format: ContentFormat;
  label: string;
  count: number;
  totalBytes: number;
}

export interface FolderTreeNode {
  name: string;
  path: string;
  type: "folder" | "file";
  children?: FolderTreeNode[];
  file?: ScannedFile;
}

export interface SkippedSummary {
  hiddenPaths: number;
  vendorPaths: number;
  unsupported: number;
  oversize: number;
}

export interface ScanStats {
  totalFiles: number;
  folderCount: number;
  totalBytes: number;
  selectedCount: number;
  selectedBytes: number;
}

export interface FolderScanResult {
  files: ScannedFile[];
  tree: FolderTreeNode[];
  groups: ExtensionGroup[];
  formatGroups: FormatGroup[];
  skipped: SkippedSummary;
  stats: ScanStats;
  rootFolderName: string;
}

export interface ScanFolderOptions {
  pathPrefix?: string;
  includeHiddenVendor?: boolean;
}

function normalizePosixPath(path: string): string {
  return path.replace(/\\/g, "/").replace(/^\/+/, "").replace(/\/+/g, "/");
}

function joinVaultPath(prefix: string, relativePath: string): string {
  const normPrefix = normalizePosixPath(prefix.trim()).replace(/\/+$/, "");
  const normRel = normalizePosixPath(relativePath);
  if (!normPrefix) return normRel;
  if (!normRel) return normPrefix;
  return `${normPrefix}/${normRel}`;
}

function shouldSkipPath(
  relativePath: string,
  includeHiddenVendor: boolean,
): { skip: boolean; reason?: "hidden" | "vendor" } {
  const segments = normalizePosixPath(relativePath).split("/");
  for (const seg of segments.slice(0, -1)) {
    if (!includeHiddenVendor && SKIP_DIR_NAMES.has(seg)) {
      return { skip: true, reason: "vendor" };
    }
    if (!includeHiddenVendor && seg.startsWith(".")) {
      return { skip: true, reason: "hidden" };
    }
  }
  const fileName = segments[segments.length - 1] ?? "";
  if (!includeHiddenVendor && fileName.startsWith(".")) {
    return { skip: true, reason: "hidden" };
  }
  return { skip: false };
}

function buildTree(files: ScannedFile[]): FolderTreeNode[] {
  const root: FolderTreeNode[] = [];

  for (const scanned of files) {
    const parts = scanned.relativePath.split("/");
    let level = root;
    let currentPath = "";

    for (let i = 0; i < parts.length; i++) {
      const part = parts[i];
      const isFile = i === parts.length - 1;
      currentPath = currentPath ? `${currentPath}/${part}` : part;

      if (isFile) {
        level.push({
          name: part,
          path: currentPath,
          type: "file",
          file: scanned,
        });
        continue;
      }

      let folder = level.find((n) => n.type === "folder" && n.name === part);
      if (!folder) {
        folder = {
          name: part,
          path: currentPath,
          type: "folder",
          children: [],
        };
        level.push(folder);
      }
      level = folder.children ?? [];
    }
  }

  sortTree(root);
  return root;
}

function sortTree(nodes: FolderTreeNode[]): void {
  nodes.sort((a, b) => {
    if (a.type !== b.type) return a.type === "folder" ? -1 : 1;
    return a.name.localeCompare(b.name);
  });
  for (const node of nodes) {
    if (node.children) sortTree(node.children);
  }
}

function countFolders(tree: FolderTreeNode[]): number {
  let count = 0;
  for (const node of tree) {
    if (node.type === "folder") {
      count += 1;
      if (node.children) count += countFolders(node.children);
    }
  }
  return count;
}

function buildExtensionGroups(files: ScannedFile[]): ExtensionGroup[] {
  const map = new Map<string, ExtensionGroup>();
  for (const f of files) {
    const key = f.ext || "(none)";
    const existing = map.get(key);
    if (existing) {
      existing.count += 1;
      existing.totalBytes += f.file.size;
    } else {
      map.set(key, {
        ext: f.ext,
        label: extensionLabel(f.ext),
        contentFormat: f.contentFormat,
        formatLabel: contentFormatLabel(f.contentFormat),
        count: 1,
        totalBytes: f.file.size,
        supported: f.supported,
      });
    }
  }
  return [...map.values()].sort((a, b) => b.count - a.count);
}

function buildFormatGroups(files: ScannedFile[]): FormatGroup[] {
  const map = new Map<ContentFormat, FormatGroup>();
  for (const f of files) {
    const existing = map.get(f.contentFormat);
    if (existing) {
      existing.count += 1;
      existing.totalBytes += f.file.size;
    } else {
      map.set(f.contentFormat, {
        format: f.contentFormat,
        label: contentFormatLabel(f.contentFormat),
        count: 1,
        totalBytes: f.file.size,
      });
    }
  }
  return [...map.values()].sort((a, b) => b.count - a.count);
}

export function scanFolderFiles(
  fileList: FileList | File[],
  opts: ScanFolderOptions = {},
): FolderScanResult {
  const { pathPrefix = "", includeHiddenVendor = false } = opts;
  const rawFiles = Array.from(fileList);
  const skipped: SkippedSummary = {
    hiddenPaths: 0,
    vendorPaths: 0,
    unsupported: 0,
    oversize: 0,
  };

  const scanned: ScannedFile[] = [];

  for (let i = 0; i < rawFiles.length; i++) {
    const file = rawFiles[i];
    const relativePath = normalizePosixPath(
      file.webkitRelativePath || file.name,
    );
    const pathCheck = shouldSkipPath(relativePath, includeHiddenVendor);
    if (pathCheck.skip) {
      if (pathCheck.reason === "hidden") skipped.hiddenPaths += 1;
      else skipped.vendorPaths += 1;
      continue;
    }

    const ext = extensionFromFilename(file.name);
    const supported = isSupportedExtension(ext);
    const mime = mimeFromFile(file);
    const contentFormat = contentFormatFromExtension(ext);
    let skipReason: string | undefined;
    let selected = supported;

    if (!supported) {
      skipReason = "Unsupported extension";
      selected = false;
      skipped.unsupported += 1;
    } else if (file.size > MAX_INGEST_BYTES) {
      skipReason = "File exceeds 64 MiB limit";
      selected = false;
      skipped.oversize += 1;
    }

    scanned.push({
      id: `${relativePath}-${i}`,
      file,
      relativePath,
      vaultPath: joinVaultPath(pathPrefix, relativePath),
      ext,
      mime,
      contentFormat,
      supported,
      selected,
      skipReason,
    });
  }

  scanned.sort((a, b) => a.relativePath.localeCompare(b.relativePath));

  const tree = buildTree(scanned);
  const rootFolderName =
    scanned[0]?.relativePath.split("/")[0] ?? rawFiles[0]?.name ?? "";

  const selectedFiles = scanned.filter((f) => f.selected);
  const stats: ScanStats = {
    totalFiles: scanned.length,
    folderCount: countFolders(tree),
    totalBytes: scanned.reduce((s, f) => s + f.file.size, 0),
    selectedCount: selectedFiles.length,
    selectedBytes: selectedFiles.reduce((s, f) => s + f.file.size, 0),
  };

  return {
    files: scanned,
    tree,
    groups: buildExtensionGroups(scanned),
    formatGroups: buildFormatGroups(scanned),
    skipped,
    stats,
    rootFolderName,
  };
}

export function buildTreeFromFiles(files: ScannedFile[]): FolderTreeNode[] {
  return buildTree(files);
}

function collectFilesInNode(node: FolderTreeNode): ScannedFile[] {
  if (node.type === "file" && node.file) return [node.file];
  const out: ScannedFile[] = [];
  for (const child of node.children ?? []) {
    out.push(...collectFilesInNode(child));
  }
  return out;
}

export function updateFolderSelection(
  files: ScannedFile[],
  node: FolderTreeNode,
  selected: boolean,
): ScannedFile[] {
  const ids = new Set(collectFilesInNode(node).map((f) => f.id));
  return files.map((f) => {
    if (!ids.has(f.id) || f.skipReason) return f;
    return { ...f, selected };
  });
}

export function resyncScanResult(
  scan: FolderScanResult,
  files: ScannedFile[],
): FolderScanResult {
  const tree = buildTree(files);
  return {
    ...scan,
    files,
    tree,
    groups: buildExtensionGroups(files),
    formatGroups: buildFormatGroups(files),
    stats: {
      totalFiles: files.length,
      folderCount: countFolders(tree),
      totalBytes: files.reduce((s, f) => s + f.file.size, 0),
      selectedCount: files.filter((f) => f.selected).length,
      selectedBytes: files
        .filter((f) => f.selected)
        .reduce((s, f) => s + f.file.size, 0),
    },
  };
}

export function updateFileSelection(
  files: ScannedFile[],
  fileId: string,
  selected: boolean,
): ScannedFile[] {
  return files.map((f) => (f.id === fileId ? { ...f, selected } : f));
}

export function setAllSupportedSelected(
  files: ScannedFile[],
  selected: boolean,
): ScannedFile[] {
  return files.map((f) =>
    f.supported && !f.skipReason
      ? { ...f, selected }
      : { ...f, selected: false },
  );
}

export function setAllSelected(
  files: ScannedFile[],
  selected: boolean,
): ScannedFile[] {
  return files.map((f) =>
    f.skipReason ? f : { ...f, selected: selected && f.supported },
  );
}

export function computeStats(files: ScannedFile[]): ScanStats {
  const selectedFiles = files.filter((f) => f.selected);
  return {
    totalFiles: files.length,
    folderCount: 0,
    totalBytes: files.reduce((s, f) => s + f.file.size, 0),
    selectedCount: selectedFiles.length,
    selectedBytes: selectedFiles.reduce((s, f) => s + f.file.size, 0),
  };
}

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
}
