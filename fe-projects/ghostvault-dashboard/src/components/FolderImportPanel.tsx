import { FolderUp, Loader2 } from "lucide-react";
import { useRef, useState } from "react";
import { putDocument } from "../api/ghostvault";
import {
  computeStats,
  formatBytes,
  resyncScanResult,
  scanFolderFiles,
  setAllSelected,
  setAllSupportedSelected,
  updateFileSelection,
  updateFolderSelection,
  type FolderScanResult,
  type FolderTreeNode,
  type ScannedFile,
} from "../lib/folderImport";
import type { UploadProgress, UploadResult } from "../lib/folderImportUpload";
import { uploadFolderFiles } from "../lib/folderImportUpload";
import { SUPPORTED_FILE_ACCEPT, SUPPORTED_MIME_HINT } from "../lib/mime";
import { gits } from "../theme/gvUi";
import FolderImportTree from "./FolderImportTree";
import FolderScanSummary from "./FolderScanSummary";

interface FolderImportPanelProps {
  tenantId: string;
  collectionId: string;
  userId: string;
  hasAdminKey: boolean;
  waitIndex: boolean;
  resolveWriteKey: (userId: string, grants: string[]) => Promise<string>;
  grants: string[];
  keyBusy: boolean;
}

export default function FolderImportPanel({
  tenantId,
  collectionId,
  userId,
  hasAdminKey,
  waitIndex,
  resolveWriteKey,
  grants,
  keyBusy,
}: FolderImportPanelProps) {
  const folderInputRef = useRef<HTMLInputElement>(null);
  const [pathPrefix, setPathPrefix] = useState("");
  const [includeHiddenVendor, setIncludeHiddenVendor] = useState(false);
  const [lastFileList, setLastFileList] = useState<FileList | null>(null);
  const [scan, setScan] = useState<FolderScanResult | null>(null);
  const [files, setFiles] = useState<ScannedFile[]>([]);
  const [submitErr, setSubmitErr] = useState<string | null>(null);
  const [importing, setImporting] = useState(false);
  const [progress, setProgress] = useState<UploadProgress | null>(null);
  const [results, setResults] = useState<UploadResult[] | null>(null);

  const rescan = (
    fileList: FileList,
    prefix: string,
    includeHidden: boolean,
  ) => {
    const result = scanFolderFiles(fileList, {
      pathPrefix: prefix,
      includeHiddenVendor: includeHidden,
    });
    setLastFileList(fileList);
    setScan(result);
    setFiles(result.files);
    setResults(null);
    setSubmitErr(null);
  };

  const onFolderPick = (fileList: FileList | null) => {
    if (!fileList || fileList.length === 0) return;
    rescan(fileList, pathPrefix, includeHiddenVendor);
  };

  const refreshScan = (nextFiles: ScannedFile[]) => {
    setFiles(nextFiles);
    if (scan) setScan(resyncScanResult(scan, nextFiles));
  };

  const onToggleFile = (fileId: string, selected: boolean) => {
    refreshScan(updateFileSelection(files, fileId, selected));
  };

  const onToggleFolder = (node: FolderTreeNode, selected: boolean) => {
    refreshScan(updateFolderSelection(files, node, selected));
  };

  const importFiles = async () => {
    setSubmitErr(null);
    setResults(null);
    if (!tenantId || !userId || !collectionId) {
      setSubmitErr("Select tenant, user, and collection.");
      return;
    }
    const prefix = pathPrefix.trim();
    if (prefix.startsWith("/") || prefix.includes("..")) {
      setSubmitErr("Path prefix must be POSIX without leading slash or '..'.");
      return;
    }
    const selected = files.filter(
      (f) => f.selected && f.supported && !f.skipReason,
    );
    if (selected.length === 0) {
      setSubmitErr("No files selected for import.");
      return;
    }

    setImporting(true);
    setProgress({ completed: 0, total: selected.length, currentPath: "" });
    try {
      const writeKey = await resolveWriteKey(userId, grants);
      const uploadResults = await uploadFolderFiles({
        files,
        concurrency: 4,
        onProgress: setProgress,
        upload: async (file, body) =>
          putDocument(tenantId, collectionId, file.vaultPath, body, {
            mime: file.mime,
            content_format: file.contentFormat,
            wait: waitIndex,
            bearer: writeKey,
          }),
      });
      setResults(uploadResults);
    } catch (e) {
      setSubmitErr(e instanceof Error ? e.message : "Import failed");
    } finally {
      setImporting(false);
      setProgress(null);
    }
  };

  const stats = scan?.stats ?? computeStats(files);
  const failCount = results?.filter((r) => !r.ok).length ?? 0;
  const okCount = results?.filter((r) => r.ok).length ?? 0;

  return (
    <div className="space-y-5">
      <label className="block">
        <span className={gits.hudLabel}>Path prefix (optional)</span>
        <input
          type="text"
          value={pathPrefix}
          onChange={(e) => {
            const next = e.target.value;
            setPathPrefix(next);
            if (lastFileList) {
              rescan(lastFileList, next, includeHiddenVendor);
            }
          }}
          placeholder="imports/my-repo"
          className={`mt-2 w-full ${gits.input} font-mono text-sm`}
        />
        <p className="mt-1 text-xs text-slate-500">
          Vault path = prefix + relative path from folder pick.
        </p>
      </label>

      <div>
        <input
          ref={folderInputRef}
          type="file"
          accept={SUPPORTED_FILE_ACCEPT}
          className="hidden"
          {...({
            webkitdirectory: "",
          } as React.InputHTMLAttributes<HTMLInputElement>)}
          onChange={(e) => {
            onFolderPick(e.target.files);
            e.target.value = "";
          }}
        />
        <button
          type="button"
          disabled={!hasAdminKey}
          onClick={() => folderInputRef.current?.click()}
          className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/40 bg-cyan-950/50 px-4 py-2.5 text-sm font-medium text-cyan-100 hover:bg-cyan-950/70 disabled:opacity-50"
        >
          <FolderUp className="h-4 w-4" />
          Upload folder
        </button>
        <p className="mt-1 text-xs text-slate-500">{SUPPORTED_MIME_HINT}</p>
      </div>

      <label className="flex items-center gap-2 text-sm text-slate-400">
        <input
          type="checkbox"
          checked={includeHiddenVendor}
          onChange={(e) => {
            const next = e.target.checked;
            setIncludeHiddenVendor(next);
            if (lastFileList) {
              rescan(lastFileList, pathPrefix, next);
            }
          }}
          className="rounded border-cyan-500/40"
        />
        Include skipped hidden/vendor paths
      </label>

      {scan ? (
        <>
          <FolderScanSummary scan={scan} />
          <FolderImportTree
            tree={scan.tree}
            onToggleFile={onToggleFile}
            onToggleFolder={onToggleFolder}
            onSelectAllSupported={() =>
              refreshScan(setAllSupportedSelected(files, true))
            }
            onDeselectAll={() => refreshScan(setAllSelected(files, false))}
          />
        </>
      ) : null}

      {progress ? (
        <div className="space-y-2">
          <div className="flex justify-between gap-2 text-xs text-slate-400">
            <span>
              Importing {progress.completed}/{progress.total}
            </span>
            <span className="truncate font-mono">{progress.currentPath}</span>
          </div>
          <div className="h-2 overflow-hidden rounded-full bg-slate-800">
            <div
              className="h-full bg-cyan-500/70 transition-all"
              style={{
                width: `${progress.total ? (progress.completed / progress.total) * 100 : 0}%`,
              }}
            />
          </div>
        </div>
      ) : null}

      {submitErr ? (
        <div className={gits.configErrBanner}>{submitErr}</div>
      ) : null}

      {results ? (
        <div className="space-y-2">
          <div
            className={`rounded-lg border px-4 py-3 text-sm ${
              failCount > 0
                ? "border-amber-500/30 bg-amber-950/30 text-amber-100"
                : "border-emerald-500/30 bg-emerald-950/30 text-emerald-100"
            }`}
          >
            Imported {okCount} of {results.length} file
            {results.length === 1 ? "" : "s"}
            {failCount > 0 ? ` (${failCount} failed)` : ""}
          </div>
          {failCount > 0 ? (
            <ul className="max-h-40 space-y-1 overflow-y-auto rounded-lg border border-slate-700/50 bg-slate-950/50 p-3 text-xs text-red-300/90">
              {results
                .filter((r) => !r.ok)
                .map((r) => (
                  <li key={r.path} className="font-mono">
                    {r.path}: {r.error}
                  </li>
                ))}
            </ul>
          ) : null}
        </div>
      ) : null}

      {scan ? (
        <button
          type="button"
          disabled={
            importing || keyBusy || !hasAdminKey || stats.selectedCount === 0
          }
          onClick={() => void importFiles()}
          className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/40 bg-cyan-950/50 px-4 py-2.5 text-sm font-medium text-cyan-100 hover:bg-cyan-950/70 disabled:opacity-50"
        >
          {importing || keyBusy ? (
            <Loader2 className="h-4 w-4 animate-spin" />
          ) : (
            <FolderUp className="h-4 w-4" />
          )}
          Import {stats.selectedCount} file
          {stats.selectedCount === 1 ? "" : "s"} (
          {formatBytes(stats.selectedBytes)})
        </button>
      ) : null}
    </div>
  );
}
