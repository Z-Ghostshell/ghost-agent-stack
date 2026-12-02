import { Loader2, Search } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  getDocumentMetadata,
  getDocumentRaw,
  getDocumentText,
  listCollections,
  searchVault,
} from "../api/ghostvault";
import type {
  Collection,
  GetDocumentMetadataResponse,
  SearchHit,
  SearchMode,
} from "../api/types";
import TenantBar from "../components/TenantBar";
import { useTenant } from "../context/tenantContext";
import { gits } from "../theme/gvUi";

const SEARCH_MODES: SearchMode[] = [
  "hybrid",
  "dense",
  "lexical",
  "grep",
  "exact",
];

type ContentView = "text" | "metadata" | "raw";

async function resolveCollectionId(
  tenantId: string,
  collections: Collection[],
  docPath: string,
  scopeNames: string[],
): Promise<string | null> {
  const targets =
    scopeNames.length > 0
      ? collections.filter((c) => scopeNames.includes(c.Name))
      : collections;
  for (const c of targets) {
    try {
      await getDocumentMetadata(tenantId, c.ID, docPath);
      return c.ID;
    } catch {
      // try next collection
    }
  }
  return null;
}

export default function RetrievalPage() {
  const { tenantId, hasAdminKey } = useTenant();

  const [collections, setCollections] = useState<Collection[]>([]);
  const [loadingLists, setLoadingLists] = useState(false);
  const [listErr, setListErr] = useState<string | null>(null);

  const [query, setQuery] = useState("");
  const [mode, setMode] = useState<SearchMode>("hybrid");
  const [k, setK] = useState("10");
  const [pathPrefix, setPathPrefix] = useState("");
  const [returnFull, setReturnFull] = useState(true);
  const [searchCollectionNames, setSearchCollectionNames] = useState<string[]>(
    [],
  );
  const [hits, setHits] = useState<SearchHit[]>([]);
  const [searching, setSearching] = useState(false);

  const [fetchCollectionId, setFetchCollectionId] = useState("");
  const [fetchPath, setFetchPath] = useState("");
  const [contentView, setContentView] = useState<ContentView>("text");
  const [fetching, setFetching] = useState(false);
  const [meta, setMeta] = useState<GetDocumentMetadataResponse | null>(null);
  const [textBody, setTextBody] = useState<string | null>(null);
  const [rawNote, setRawNote] = useState<string | null>(null);

  const [err, setErr] = useState<string | null>(null);

  const loadCollections = useCallback(async () => {
    if (!tenantId || !hasAdminKey) return;
    setLoadingLists(true);
    setListErr(null);
    try {
      const c = await listCollections(tenantId);
      setCollections(c);
      setFetchCollectionId((prev) => prev || c[0]?.ID || "");
    } catch (e) {
      setListErr(e instanceof Error ? e.message : "Failed to load collections");
    } finally {
      setLoadingLists(false);
    }
  }, [tenantId, hasAdminKey]);

  useEffect(() => {
    void loadCollections();
  }, [loadCollections]);

  const toggleSearchCollection = (name: string) => {
    setSearchCollectionNames((prev) =>
      prev.includes(name) ? prev.filter((n) => n !== name) : [...prev, name],
    );
  };

  const runSearch = async () => {
    if (!tenantId) return;
    const q = query.trim();
    if (!q) {
      setErr("Enter a search query.");
      return;
    }
    const kNum = Number(k);
    if (!Number.isFinite(kNum) || kNum < 1) {
      setErr("k must be a positive number.");
      return;
    }
    setSearching(true);
    setErr(null);
    setHits([]);
    setMeta(null);
    setTextBody(null);
    setRawNote(null);
    try {
      const body: Parameters<typeof searchVault>[1] = {
        query: q,
        mode,
        k: Math.floor(kNum),
        return: returnFull ? "full" : "metadata",
      };
      if (pathPrefix.trim()) body.path_prefix = pathPrefix.trim();
      if (searchCollectionNames.length > 0) {
        body.collections = searchCollectionNames;
      }
      const result = await searchVault(tenantId, body);
      setHits(result);
      if (result.length === 0) {
        setErr("No hits. Try another mode, query, or collection scope.");
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Search failed");
    } finally {
      setSearching(false);
    }
  };

  const loadDocument = async (
    collectionId: string,
    docPath: string,
    view: ContentView = contentView,
  ) => {
    if (!tenantId || !collectionId || !docPath.trim()) {
      setErr("Select collection and document path.");
      return;
    }
    const path = docPath.trim();
    setFetching(true);
    setErr(null);
    setMeta(null);
    setTextBody(null);
    setRawNote(null);
    setFetchCollectionId(collectionId);
    setFetchPath(path);
    try {
      if (view === "metadata") {
        setMeta(await getDocumentMetadata(tenantId, collectionId, path));
      } else if (view === "text") {
        const res = await getDocumentText(tenantId, collectionId, path);
        setMeta({ document: res.document, version: res.version });
        setTextBody(res.text);
      } else {
        const { bytes, mime } = await getDocumentRaw(
          tenantId,
          collectionId,
          path,
        );
        setMeta(await getDocumentMetadata(tenantId, collectionId, path));
        if (
          mime.startsWith("text/") ||
          mime === "application/json" ||
          mime === "application/yaml"
        ) {
          setTextBody(new TextDecoder().decode(bytes));
        } else {
          setRawNote(
            `Binary content (${mime}, ${(bytes.byteLength / 1024).toFixed(1)} KiB). Use metadata view or download via API.`,
          );
        }
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Failed to load document");
    } finally {
      setFetching(false);
    }
  };

  const openHit = async (hit: SearchHit) => {
    if (!tenantId) return;
    setErr(null);
    const cid = await resolveCollectionId(
      tenantId,
      collections,
      hit.path,
      searchCollectionNames,
    );
    if (!cid) {
      setErr(
        `Could not find collection for path “${hit.path}”. Narrow search to one collection or pick it below.`,
      );
      return;
    }
    await loadDocument(cid, hit.path, "text");
  };

  return (
    <div>
      <h1 className={gits.pageTitle}>Retrieval</h1>
      <p className={`mt-1 ${gits.pageSub}`}>
        Hybrid search across collections or fetch a document by path (extracted
        text, metadata, or raw bytes).
      </p>

      <TenantBar />

      {!hasAdminKey ? (
        <div className={`mt-4 ${gits.configErrBanner}`}>
          Set the admin API key in the header to search and read documents.
        </div>
      ) : null}

      {listErr ? (
        <div className={`mt-4 ${gits.configErrBanner}`}>{listErr}</div>
      ) : null}

      <div className={`${gits.card} mt-6 space-y-4 p-6`}>
        <h2 className="text-sm font-semibold text-cyan-200/90">Search</h2>
        <label className="block">
          <span className={gits.hudLabel}>Query</span>
          <input
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") void runSearch();
            }}
            placeholder="memory consolidation"
            className={`mt-2 w-full ${gits.input}`}
          />
        </label>
        <div className="grid gap-4 md:grid-cols-3">
          <label>
            <span className={gits.hudLabel}>Mode</span>
            <select
              value={mode}
              onChange={(e) => setMode(e.target.value as SearchMode)}
              className={`mt-2 w-full ${gits.input}`}
            >
              {SEARCH_MODES.map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
            </select>
          </label>
          <label>
            <span className={gits.hudLabel}>Top k</span>
            <input
              type="number"
              min={1}
              max={100}
              value={k}
              onChange={(e) => setK(e.target.value)}
              className={`mt-2 w-full ${gits.input}`}
            />
          </label>
          <label>
            <span className={gits.hudLabel}>Path prefix</span>
            <input
              type="text"
              value={pathPrefix}
              onChange={(e) => setPathPrefix(e.target.value)}
              placeholder="notes/"
              className={`mt-2 w-full ${gits.input} font-mono text-sm`}
            />
          </label>
        </div>
        <div>
          <span className={gits.hudLabel}>Collections (empty = all)</span>
          <div className="mt-2 flex flex-wrap gap-2">
            {collections.map((c) => {
              const on = searchCollectionNames.includes(c.Name);
              return (
                <button
                  key={c.ID}
                  type="button"
                  disabled={loadingLists}
                  onClick={() => toggleSearchCollection(c.Name)}
                  className={`rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                    on
                      ? "border-cyan-400/50 bg-cyan-950/60 text-cyan-100"
                      : "border-slate-600/60 bg-slate-900/50 text-slate-400 hover:border-slate-500"
                  }`}
                >
                  {c.Name}
                </button>
              );
            })}
            {collections.length === 0 && !loadingLists ? (
              <span className="text-xs text-slate-500">No collections</span>
            ) : null}
          </div>
        </div>
        <label className="flex items-center gap-2 text-sm text-slate-400">
          <input
            type="checkbox"
            checked={returnFull}
            onChange={(e) => setReturnFull(e.target.checked)}
            className="rounded border-cyan-500/40"
          />
          Return full chunk text (not just snippet)
        </label>
        <button
          type="button"
          disabled={searching || !hasAdminKey || !tenantId}
          onClick={() => void runSearch()}
          className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/40 bg-cyan-950/50 px-4 py-2 text-sm text-cyan-100 hover:bg-cyan-950/70 disabled:opacity-50"
        >
          {searching ? (
            <Loader2 className="h-4 w-4 animate-spin" />
          ) : (
            <Search className="h-4 w-4" />
          )}
          Search
        </button>
      </div>

      {hits.length > 0 ? (
        <div className={`${gits.card} mt-6 overflow-x-auto p-0`}>
          <table className="w-full min-w-[36rem] text-left text-sm">
            <thead className={gits.tableHead}>
              <tr>
                <th className="px-3 py-2">Score</th>
                <th className="px-3 py-2">Path</th>
                <th className="px-3 py-2">Excerpt</th>
                <th className="px-3 py-2" />
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/80">
              {hits.map((hit) => (
                <tr key={hit.chunk_id} className={gits.tableRow}>
                  <td className="px-3 py-2 font-mono text-xs text-cyan-300/80">
                    {hit.score.toFixed(3)}
                  </td>
                  <td className="px-3 py-2 font-mono text-xs text-slate-300">
                    {hit.path}
                  </td>
                  <td className="max-w-md px-3 py-2 text-slate-400">
                    <p className="line-clamp-3 whitespace-pre-wrap text-xs">
                      {hit.text ?? hit.snippet ?? "—"}
                    </p>
                  </td>
                  <td className="px-3 py-2 text-right">
                    <button
                      type="button"
                      disabled={fetching}
                      onClick={() => void openHit(hit)}
                      className="text-xs text-cyan-400/90 hover:text-cyan-300"
                    >
                      Open
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}

      <div className={`${gits.card} mt-6 space-y-4 p-6`}>
        <h2 className="text-sm font-semibold text-cyan-200/90">
          Fetch by path
        </h2>
        <div className="grid gap-4 md:grid-cols-2">
          <label>
            <span className={gits.hudLabel}>Collection</span>
            <select
              value={fetchCollectionId}
              onChange={(e) => setFetchCollectionId(e.target.value)}
              disabled={loadingLists}
              className={`mt-2 w-full ${gits.input}`}
            >
              <option value="">Select collection…</option>
              {collections.map((c) => (
                <option key={c.ID} value={c.ID}>
                  {c.Name}
                </option>
              ))}
            </select>
          </label>
          <label>
            <span className={gits.hudLabel}>Path</span>
            <input
              type="text"
              value={fetchPath}
              onChange={(e) => setFetchPath(e.target.value)}
              placeholder="notes/example.md"
              className={`mt-2 w-full ${gits.input} font-mono text-sm`}
            />
          </label>
        </div>
        <div className="flex flex-wrap items-end gap-3">
          <label>
            <span className={gits.hudLabel}>Content</span>
            <select
              value={contentView}
              onChange={(e) => setContentView(e.target.value as ContentView)}
              className={`mt-2 block min-w-[10rem] ${gits.input}`}
            >
              <option value="text">Extracted text</option>
              <option value="metadata">Metadata only</option>
              <option value="raw">Raw bytes</option>
            </select>
          </label>
          <button
            type="button"
            disabled={fetching || !hasAdminKey || !fetchCollectionId}
            onClick={() =>
              void loadDocument(fetchCollectionId, fetchPath, contentView)
            }
            className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/40 bg-cyan-950/50 px-4 py-2 text-sm text-cyan-100 hover:bg-cyan-950/70 disabled:opacity-50"
          >
            {fetching ? <Loader2 className="h-4 w-4 animate-spin" /> : null}
            Load document
          </button>
        </div>
      </div>

      {err ? <div className={`mt-4 ${gits.configErrBanner}`}>{err}</div> : null}

      {meta ? (
        <div className={`${gits.card} mt-6 space-y-3 p-6`}>
          <h2 className="text-sm font-semibold text-cyan-200/90">Document</h2>
          <dl className="grid gap-2 text-sm sm:grid-cols-2">
            <div>
              <dt className={gits.hudLabel}>Path</dt>
              <dd className="font-mono text-slate-200">{meta.document.Path}</dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Version status</dt>
              <dd className="font-mono text-slate-200">
                {meta.version.Status}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Content format</dt>
              <dd className="font-mono text-slate-200">
                {meta.version.ContentFormat || "—"}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>MIME</dt>
              <dd className="font-mono text-slate-200">
                {meta.version.MimeType}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Size</dt>
              <dd className="font-mono text-slate-200">
                {(meta.version.SizeBytes / 1024).toFixed(1)} KiB
              </dd>
            </div>
          </dl>
          {textBody != null ? (
            <pre className="max-h-[28rem] overflow-auto rounded-lg border border-slate-700/80 bg-slate-950/80 p-4 font-mono text-xs leading-relaxed text-slate-200 whitespace-pre-wrap">
              {textBody}
            </pre>
          ) : null}
          {rawNote ? <p className="text-sm text-slate-400">{rawNote}</p> : null}
          {contentView === "metadata" && textBody == null && !rawNote ? (
            <pre className="max-h-96 overflow-auto rounded-lg border border-slate-700/80 bg-slate-950/80 p-4 font-mono text-xs text-slate-300">
              {JSON.stringify(meta, null, 2)}
            </pre>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
