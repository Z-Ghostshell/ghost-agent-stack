import { FileUp, FolderUp, Loader2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { listCollections, putDocument } from "../api/ghostvault";
import type { Collection } from "../api/types";
import FolderImportPanel from "../components/FolderImportPanel";
import TenantBar from "../components/TenantBar";
import { useTenant } from "../context/tenantContext";
import { useUserWriteKey } from "../hooks/useUserWriteKey";
import {
  CONTENT_FORMATS,
  contentFormatLabel,
  mimeForFormat,
  resolveContentFormat,
  type ContentFormat,
} from "../lib/format";
import {
  defaultPathFromFilename,
  extensionFromFilename,
  mimeFromFilename,
  SUPPORTED_FILE_ACCEPT,
  SUPPORTED_MIME_HINT,
} from "../lib/mime";
import { gits } from "../theme/gvUi";

type InjectMode = "single" | "folder";

export default function InjectPage() {
  const { tenantId, hasAdminKey, userId, user: selectedUser } = useTenant();
  const {
    resolveWriteKey,
    busy: keyBusy,
    err: keyErr,
  } = useUserWriteKey(tenantId);

  const [mode, setMode] = useState<InjectMode>("single");
  const [collections, setCollections] = useState<Collection[]>([]);
  const [collectionId, setCollectionId] = useState("");
  const [docPath, setDocPath] = useState("");
  const [contentFormat, setContentFormat] = useState<ContentFormat>("plain");
  const [detectedMime, setDetectedMime] = useState("text/plain");
  const [textBody, setTextBody] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [waitIndex, setWaitIndex] = useState(true);
  const [loadingLists, setLoadingLists] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [listErr, setListErr] = useState<string | null>(null);
  const [result, setResult] = useState<string | null>(null);
  const [submitErr, setSubmitErr] = useState<string | null>(null);

  const loadLists = useCallback(async () => {
    if (!tenantId || !hasAdminKey) return;
    setLoadingLists(true);
    setListErr(null);
    try {
      const c = await listCollections(tenantId);
      setCollections(c);
      setCollectionId((prev) =>
        prev && c.some((col) => col.ID === prev) ? prev : c[0]?.ID || "",
      );
    } catch (e) {
      setListErr(e instanceof Error ? e.message : "Failed to load");
    } finally {
      setLoadingLists(false);
    }
  }, [tenantId, hasAdminKey]);

  useEffect(() => {
    void loadLists();
  }, [loadLists]);

  const syncFormatFromPath = useCallback((path: string, mimeHint?: string) => {
    const ext = extensionFromFilename(path);
    const cf = resolveContentFormat({
      ext,
      mime: mimeHint,
    });
    setContentFormat(cf);
    setDetectedMime(mimeHint?.trim() || mimeForFormat(cf, ext));
  }, []);

  const onFileChange = (f: File | null) => {
    setFile(f);
    if (f) {
      const path = defaultPathFromFilename(f.name);
      setDocPath(path);
      const mime = f.type
        ? f.type.split(";")[0].trim()
        : mimeFromFilename(f.name);
      syncFormatFromPath(path, mime);
    }
  };

  const switchMode = (next: InjectMode) => {
    setMode(next);
    if (next === "folder") setWaitIndex(false);
    else setWaitIndex(true);
  };

  const submit = async () => {
    setSubmitErr(null);
    setResult(null);
    if (!tenantId || !userId || !collectionId) {
      setSubmitErr("Select tenant, active user, and collection.");
      return;
    }
    const path = docPath.trim();
    if (!path) {
      setSubmitErr("Document path is required (POSIX, no leading slash).");
      return;
    }
    if (path.startsWith("/") || path.includes("..")) {
      setSubmitErr("Path must be POSIX without leading slash or '..'.");
      return;
    }

    let body: BodyInit;
    const mime = mimeForFormat(contentFormat, extensionFromFilename(path));
    if (file) {
      body = await file.arrayBuffer();
    } else if (textBody.trim()) {
      body = textBody;
    } else {
      setSubmitErr("Choose a file or enter text.");
      return;
    }

    setSubmitting(true);
    try {
      const writeKey = await resolveWriteKey(
        userId,
        selectedUser?.grants ?? [],
      );
      const res = await putDocument(tenantId, collectionId, path, body, {
        mime,
        content_format: contentFormat,
        wait: waitIndex,
        bearer: writeKey,
      });
      setResult(
        `Uploaded ${path} — status ${res.status}, version ${res.version.ID.slice(0, 8)}…`,
      );
      setTextBody("");
      setFile(null);
    } catch (e) {
      setSubmitErr(e instanceof Error ? e.message : "Upload failed");
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div>
      <h1 className={gits.pageTitle}>Inject document</h1>
      <p className={`mt-1 ${gits.pageSub}`}>
        Upload or paste content for the active tenant user (chosen in the bar
        above). Writes use a per-user API key (minted on first upload for that
        user).
      </p>

      <TenantBar />

      {!hasAdminKey ? (
        <div className={gits.configErrBanner}>
          Set the admin API key in the header (GV_ADMIN_KEY) to load tenants and
          users.
        </div>
      ) : null}

      <div className={`${gits.card} space-y-5 p-6`}>
        <div className="flex gap-2 border-b border-cyan-500/15 pb-4">
          <button
            type="button"
            onClick={() => switchMode("single")}
            className={`inline-flex items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium transition-all ${
              mode === "single"
                ? "border border-cyan-400/35 bg-cyan-950/50 text-cyan-200"
                : "border border-transparent text-slate-400 hover:text-slate-200"
            }`}
          >
            <FileUp className="h-4 w-4" />
            Single document
          </button>
          <button
            type="button"
            onClick={() => switchMode("folder")}
            className={`inline-flex items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium transition-all ${
              mode === "folder"
                ? "border border-cyan-400/35 bg-cyan-950/50 text-cyan-200"
                : "border border-transparent text-slate-400 hover:text-slate-200"
            }`}
          >
            <FolderUp className="h-4 w-4" />
            Folder import
          </button>
        </div>

        <div className="grid gap-4 md:grid-cols-2">
          <div>
            <span className={gits.hudLabel}>Active user</span>
            <p className="mt-2 font-mono text-sm text-slate-200">
              {selectedUser
                ? `${selectedUser.user.Handle} [${selectedUser.grants.join(", ") || "no grants"}]`
                : tenantId
                  ? "Select an active user in the bar above"
                  : "Select a tenant first"}
            </p>
            {selectedUser && !selectedUser.grants.includes("write") ? (
              <p className="mt-1 text-xs text-amber-400/90">
                User lacks write grant; upload may fail until grants are
                updated.
              </p>
            ) : null}
          </div>

          <label>
            <span className={gits.hudLabel}>Collection</span>
            <select
              value={collectionId}
              onChange={(e) => setCollectionId(e.target.value)}
              disabled={loadingLists || collections.length === 0}
              className={`mt-2 w-full ${gits.input}`}
            >
              <option value="">Select collection…</option>
              {collections.map((c) => (
                <option key={c.ID} value={c.ID}>
                  {c.Name}
                </option>
              ))}
            </select>
            {collections.length === 0 && tenantId ? (
              <p className="mt-1 text-xs text-slate-500">
                No collections yet — create one on the Collections tab.
              </p>
            ) : null}
          </label>
        </div>

        {mode === "single" ? (
          <>
            <label className="block">
              <span className={gits.hudLabel}>Path</span>
              <input
                type="text"
                value={docPath}
                onChange={(e) => {
                  const next = e.target.value;
                  setDocPath(next);
                  syncFormatFromPath(next);
                }}
                placeholder="notes/example.md"
                className={`mt-2 w-full ${gits.input} font-mono text-sm`}
              />
            </label>

            <div className="grid gap-4 sm:grid-cols-2">
              <label className="block">
                <span className={gits.hudLabel}>Format</span>
                <select
                  value={contentFormat}
                  onChange={(e) => {
                    const cf = e.target.value as ContentFormat;
                    setContentFormat(cf);
                    setDetectedMime(
                      mimeForFormat(cf, extensionFromFilename(docPath)),
                    );
                  }}
                  className={`mt-2 w-full ${gits.input}`}
                >
                  {CONTENT_FORMATS.map((cf) => (
                    <option key={cf} value={cf}>
                      {contentFormatLabel(cf)}
                    </option>
                  ))}
                </select>
                <p className="mt-1 text-xs text-slate-500">
                  Controls chunking strategy; set at ingest and cannot change
                  without re-upload.
                </p>
              </label>
              <label className="block">
                <span className={gits.hudLabel}>MIME (sent on upload)</span>
                <input
                  type="text"
                  readOnly
                  value={detectedMime}
                  className={`mt-2 w-full ${gits.input} font-mono text-sm opacity-80`}
                />
                <p className="mt-1 text-xs text-slate-500">
                  Derived from format and path; used by extractors.
                </p>
              </label>
            </div>

            <div className="grid gap-4 lg:grid-cols-2">
              <label className="block">
                <span className={gits.hudLabel}>File</span>
                <input
                  type="file"
                  accept={SUPPORTED_FILE_ACCEPT}
                  onChange={(e) => onFileChange(e.target.files?.[0] ?? null)}
                  className={`mt-2 w-full text-sm text-slate-300 file:mr-3 file:rounded-lg file:border-0 file:bg-cyan-950/60 file:px-3 file:py-1.5 file:text-cyan-100`}
                />
                <p className="mt-1 text-xs text-slate-500">
                  {SUPPORTED_MIME_HINT}
                </p>
                {file ? (
                  <p className="mt-1 text-xs text-slate-400">
                    {file.name} ({(file.size / 1024).toFixed(1)} KiB)
                  </p>
                ) : null}
              </label>

              <label className="block">
                <span className={gits.hudLabel}>Or paste text</span>
                <textarea
                  value={textBody}
                  onChange={(e) => setTextBody(e.target.value)}
                  rows={6}
                  placeholder="Plain or markdown text…"
                  className={`mt-2 w-full resize-y ${gits.input} font-mono text-xs`}
                />
              </label>
            </div>

            <label className="flex items-center gap-2 text-sm text-slate-400">
              <input
                type="checkbox"
                checked={waitIndex}
                onChange={(e) => setWaitIndex(e.target.checked)}
                className="rounded border-cyan-500/40"
              />
              Wait for indexing (
              <code className="text-slate-500">?wait=true</code>)
            </label>

            {(listErr || keyErr || submitErr) && (
              <div className={gits.configErrBanner}>
                {listErr || keyErr || submitErr}
              </div>
            )}

            {result ? (
              <div className="rounded-lg border border-emerald-500/30 bg-emerald-950/30 px-4 py-3 text-sm text-emerald-100">
                {result}
              </div>
            ) : null}

            <button
              type="button"
              disabled={submitting || keyBusy || !hasAdminKey}
              onClick={() => void submit()}
              className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/40 bg-cyan-950/50 px-4 py-2.5 text-sm font-medium text-cyan-100 hover:bg-cyan-950/70 disabled:opacity-50"
            >
              {submitting || keyBusy ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <FileUp className="h-4 w-4" />
              )}
              Upload document
            </button>
          </>
        ) : (
          <>
            <label className="flex items-center gap-2 text-sm text-slate-400">
              <input
                type="checkbox"
                checked={waitIndex}
                onChange={(e) => setWaitIndex(e.target.checked)}
                className="rounded border-cyan-500/40"
              />
              Wait for indexing (
              <code className="text-slate-500">?wait=true</code>) — off by
              default for folder batches
            </label>

            {listErr || keyErr ? (
              <div className={gits.configErrBanner}>{listErr || keyErr}</div>
            ) : null}

            {tenantId ? (
              <FolderImportPanel
                tenantId={tenantId}
                collectionId={collectionId}
                userId={userId ?? ""}
                hasAdminKey={hasAdminKey}
                waitIndex={waitIndex}
                resolveWriteKey={resolveWriteKey}
                grants={selectedUser?.grants ?? []}
                keyBusy={keyBusy}
              />
            ) : null}
          </>
        )}
      </div>
    </div>
  );
}
