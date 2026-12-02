import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type MouseEvent,
} from "react";
import {
  Box,
  Check,
  ChevronRight,
  Copy,
  Loader2,
  RefreshCw,
} from "lucide-react";
import { api } from "../../api/client";
import { ghostPaths, unwrapAgentsList } from "../../api/ghostPaths";
import { SearchableAgentSelect } from "../../components/SearchableAgentSelect";
import { gits } from "../../theme/gitsUi";

interface ActionEnvListItem {
  agent_id: string;
  run_id: string;
  world_id?: string;
  task_id?: string;
  trigger?: string;
  terminal?: string;
  captured_at?: string;
}

interface AssetRow {
  path: string;
  size_bytes: number;
}

function formatBytes(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KiB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MiB`;
}

function formatWhen(iso: string | undefined) {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString();
}

function joinPathParts(...parts: string[]) {
  return parts
    .map((p) => p.replace(/\/+$/g, ""))
    .filter(Boolean)
    .join("/");
}

/** Absolute bundle dir on the Ghost host (for replay-cli --bundle). */
function bundleDirForItem(
  r: ActionEnvListItem,
  agentEnvSubdir: string,
  promptDebugDir: string | null,
): string | null {
  if (promptDebugDir) {
    return joinPathParts(promptDebugDir, agentEnvSubdir, r.agent_id, r.run_id);
  }
  return null;
}

function shSingleQuote(s: string) {
  return `'${s.replace(/'/g, `'\\''`)}'`;
}

function replayCLICommand(bundleDir: string) {
  return `replay-cli run --bundle ${shSingleQuote(bundleDir)}`;
}

export function ActionEnvDebugTab() {
  const [items, setItems] = useState<ActionEnvListItem[]>([]);
  const [total, setTotal] = useState(0);
  const [promptDebugDir, setPromptDebugDir] = useState<string | null>(null);
  const [agentEnvSubdir, setAgentEnvSubdir] = useState<string | null>(null);
  const [agentNames, setAgentNames] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [agentFilter, setAgentFilter] = useState("");

  const [sel, setSel] = useState<{ agentId: string; runId: string } | null>(
    null,
  );
  const [assets, setAssets] = useState<AssetRow[]>([]);
  const [assetsLoading, setAssetsLoading] = useState(false);
  const [assetsError, setAssetsError] = useState<string | null>(null);
  const [limit, setLimit] = useState(100);
  const [copiedReplayKey, setCopiedReplayKey] = useState<string | null>(null);
  const [partialManifestListing, setPartialManifestListing] = useState(false);
  const [manifestsReadHint, setManifestsReadHint] = useState<string | null>(
    null,
  );

  const loadAgents = useCallback(async () => {
    const res = await api.get<unknown>(ghostPaths.agents());
    if (res.success && res.data) {
      const list = unwrapAgentsList(res.data);
      const m: Record<string, string> = {};
      for (const r of list) {
        const id = r.id;
        if (typeof id === "string") {
          const n = r.name;
          m[id] = typeof n === "string" && n.trim() ? n : id;
        }
      }
      setAgentNames(m);
    }
  }, []);

  const loadList = useCallback(async () => {
    setLoading(true);
    setError(null);
    const res = await api.get<{
      items?: ActionEnvListItem[];
      total?: number;
      prompt_debug_dir?: string;
      agent_environment?: string;
      partial_manifest_read?: boolean;
      bundles_scanned?: number;
      manifests_read?: number;
    }>(ghostPaths.actionEnvList(limit, agentFilter || undefined));
    if (res.success && res.data) {
      setItems(Array.isArray(res.data.items) ? res.data.items : []);
      setTotal(typeof res.data.total === "number" ? res.data.total : 0);
      setPromptDebugDir(res.data.prompt_debug_dir ?? null);
      setAgentEnvSubdir(
        typeof res.data.agent_environment === "string" &&
          res.data.agent_environment !== ""
          ? res.data.agent_environment
          : "agent-environment",
      );
      setPartialManifestListing(!!res.data.partial_manifest_read);
      const bs = res.data.bundles_scanned;
      const mr = res.data.manifests_read;
      if (
        !!res.data.partial_manifest_read &&
        typeof bs === "number" &&
        typeof mr === "number"
      ) {
        setManifestsReadHint(
          `read manifests ${mr}/${bs}; raise Limit for broader ranking`,
        );
      } else {
        setManifestsReadHint(null);
      }
    } else {
      setError(
        res.error ||
          "Action-env list unavailable (check Ghost, admin key, and paths.prompt_debug / GHOST_PROMPT_DEBUG_DIR).",
      );
      setPartialManifestListing(false);
      setManifestsReadHint(null);
    }
    setLoading(false);
  }, [limit, agentFilter]);

  const loadAssets = useCallback(async (agentId: string, runId: string) => {
    setAssetsLoading(true);
    setAssetsError(null);
    setAssets([]);
    const res = await api.get<{ assets?: AssetRow[]; count?: number }>(
      ghostPaths.actionEnvAssets(agentId, runId),
    );
    if (res.success && res.data && Array.isArray(res.data.assets)) {
      setAssets(res.data.assets);
    } else {
      setAssetsError(res.error || "Failed to load bundle assets");
    }
    setAssetsLoading(false);
  }, []);

  useEffect(() => {
    void loadAgents();
  }, [loadAgents]);

  useEffect(() => {
    void loadList();
  }, [loadList]);

  const onSelectRow = (r: ActionEnvListItem) => {
    setSel({ agentId: r.agent_id, runId: r.run_id });
    void loadAssets(r.agent_id, r.run_id);
  };

  const copyReplayCommand = useCallback(
    async (rowKey: string, cmd: string, e: MouseEvent) => {
      e.stopPropagation();
      try {
        await navigator.clipboard.writeText(cmd);
        setCopiedReplayKey(rowKey);
        setTimeout(() => {
          setCopiedReplayKey((k) => (k === rowKey ? null : k));
        }, 2000);
      } catch {
        // ignore
      }
    },
    [],
  );

  const agentIdOptions = useMemo(() => {
    const s = new Set<string>();
    for (const it of items) {
      s.add(it.agent_id);
    }
    for (const k of Object.keys(agentNames)) {
      s.add(k);
    }
    return [...s].sort((a, b) => a.localeCompare(b));
  }, [items, agentNames]);

  return (
    <div className="space-y-6">
      <p className="text-sm text-slate-500">
        Action-env deep-debug bundles (manifest +{" "}
        <code className="text-slate-400">db/</code>,{" "}
        <code className="text-slate-400">workspace/</code>, links) live only
        under the prompt debug root (with{" "}
        <code className="text-slate-400">llm/</code> and{" "}
        <code className="text-slate-400">cursor-cli/</code>).
        {promptDebugDir != null &&
        promptDebugDir !== "" &&
        agentEnvSubdir != null ? (
          <>
            {" "}
            <code className="text-amber-300/90">{promptDebugDir}</code>
            <code className="text-slate-500">
              /{agentEnvSubdir}/&lt;agent_id&gt;/&lt;run_id&gt;/
            </code>
          </>
        ) : (
          <span>
            {" "}
            Set <code className="text-slate-400">
              GHOST_PROMPT_DEBUG_DIR
            </code>{" "}
            or <code className="text-slate-400">paths.prompt_debug</code> in the
            world (required for this tab to list and for captures to be
            written).
          </span>
        )}{" "}
        Execution ID is the <code className="text-slate-400">run_id</code> (same
        prefix as LLM dump filenames).
      </p>

      <div className="flex flex-wrap items-end gap-3">
        <div>
          <label className="mb-1 block text-xs text-slate-500">Limit</label>
          <input
            type="number"
            min={1}
            max={500}
            className="w-20 rounded border border-slate-700/80 bg-slate-900/80 px-2 py-1.5 text-sm text-slate-200"
            value={limit}
            onChange={(e) =>
              setLimit(
                Math.min(500, Math.max(1, Number(e.target.value) || 100)),
              )
            }
          />
        </div>
        <div>
          <label className="mb-1 block text-xs text-slate-500">Agent</label>
          <SearchableAgentSelect
            value={agentFilter}
            onChange={setAgentFilter}
            items={agentIdOptions.map((id) => ({ id, name: agentNames[id] }))}
            allowEmpty
            emptyLabel="All"
            className="min-w-[12rem]"
            triggerClassName="min-w-[12rem] rounded border border-slate-700/80 bg-slate-900/80 px-2 py-1.5 text-sm text-slate-200 focus:border-cyan-400 focus:outline-none focus:ring-1 focus:ring-cyan-500/35"
          />
        </div>
        <button
          type="button"
          onClick={() => void loadList()}
          disabled={loading}
          className={`inline-flex items-center gap-2 ${gits.btnGhostSm}`}
        >
          {loading ? (
            <Loader2 className="h-4 w-4 animate-spin" />
          ) : (
            <RefreshCw className="h-4 w-4" />
          )}
          Refresh
        </button>
        <span className="text-xs text-slate-500">
          {total} bundle{total === 1 ? "" : "s"}
          {partialManifestListing && manifestsReadHint
            ? ` · ${manifestsReadHint}`
            : ""}
        </span>
      </div>

      {error && (
        <div className="rounded-lg border border-rose-900/50 bg-rose-950/30 px-3 py-2 text-sm text-rose-200">
          {error}
        </div>
      )}

      <div className="grid gap-6 lg:grid-cols-2">
        <div>
          <h2 className="mb-2 text-sm font-medium text-slate-300">Bundles</h2>
          <div className="overflow-x-auto rounded-xl border border-slate-800/80 bg-slate-950/40">
            <table className="w-full min-w-[32rem] text-left text-sm">
              <thead>
                <tr className="border-b border-slate-800/80 text-xs uppercase tracking-wide text-slate-500">
                  <th className="px-3 py-2">Execution (run_id)</th>
                  <th className="px-3 py-2">Agent</th>
                  <th className="px-3 py-2">Terminal</th>
                  <th className="px-3 py-2">Captured</th>
                  <th className="px-3 py-2">Replay (replay-cli)</th>
                </tr>
              </thead>
              <tbody>
                {loading && items.length === 0 ? (
                  <tr>
                    <td
                      colSpan={5}
                      className="px-3 py-8 text-center text-slate-500"
                    >
                      <Loader2 className="mx-auto h-5 w-5 animate-spin" />
                    </td>
                  </tr>
                ) : items.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="px-3 py-6 text-slate-500">
                      No action-env bundles on disk. You need a prompt debug
                      root, then enable deep debug for an agent, run a think–act
                      inbox turn, and refresh.
                    </td>
                  </tr>
                ) : (
                  items.map((r) => {
                    const isSel =
                      sel?.agentId === r.agent_id && sel?.runId === r.run_id;
                    const name = agentNames[r.agent_id];
                    const aes = agentEnvSubdir ?? "agent-environment";
                    const bundleDir = bundleDirForItem(r, aes, promptDebugDir);
                    const replayCmd =
                      bundleDir != null ? replayCLICommand(bundleDir) : null;
                    const rowKey = `${r.agent_id}/${r.run_id}`;
                    return (
                      <tr
                        key={`${r.agent_id}/${r.run_id}`}
                        className={`cursor-pointer border-b border-slate-800/40 transition-colors ${
                          isSel ? "bg-amber-950/25" : "hover:bg-slate-900/50"
                        }`}
                        onClick={() => onSelectRow(r)}
                      >
                        <td className="px-3 py-2 font-mono text-xs text-amber-200/90">
                          {r.run_id}
                          <ChevronRight className="ml-1 inline h-3 w-3 -translate-y-px text-slate-500" />
                        </td>
                        <td className="px-3 py-2 text-slate-200">
                          {name && name !== r.agent_id ? (
                            <>
                              <span className="text-slate-200">{name}</span>
                              <br />
                              <span className="font-mono text-xs text-slate-500">
                                {r.agent_id}
                              </span>
                            </>
                          ) : (
                            <span className="font-mono text-xs">
                              {r.agent_id}
                            </span>
                          )}
                        </td>
                        <td className="px-3 py-2 text-slate-400">
                          {r.terminal ?? "—"}
                        </td>
                        <td className="px-3 py-2 text-xs text-slate-500">
                          {formatWhen(r.captured_at)}
                        </td>
                        <td
                          className="max-w-[14rem] px-2 py-2 align-top"
                          onClick={(e) => e.stopPropagation()}
                        >
                          {replayCmd == null ? (
                            <span className="text-slate-600">—</span>
                          ) : (
                            <div className="flex flex-col gap-1.5">
                              <code
                                className="block truncate text-[0.7rem] leading-tight text-slate-400"
                                title={replayCmd}
                              >
                                {replayCmd}
                              </code>
                              <button
                                type="button"
                                onClick={(e) =>
                                  void copyReplayCommand(rowKey, replayCmd, e)
                                }
                                className="inline-flex w-max items-center gap-1 rounded border border-slate-600/80 bg-slate-900/80 px-2 py-0.5 text-[0.7rem] text-slate-300 hover:bg-slate-800/90"
                              >
                                {copiedReplayKey === rowKey ? (
                                  <>
                                    <Check className="h-3 w-3 text-emerald-400" />
                                    Copied
                                  </>
                                ) : (
                                  <>
                                    <Copy className="h-3 w-3" />
                                    Copy
                                  </>
                                )}
                              </button>
                            </div>
                          )}
                        </td>
                      </tr>
                    );
                  })
                )}
              </tbody>
            </table>
          </div>
        </div>

        <div>
          <h2 className="mb-2 flex items-center gap-2 text-sm font-medium text-slate-300">
            <Box className="h-4 w-4 text-amber-400/80" />
            Assets
            {sel != null && (
              <span className="font-mono text-xs font-normal text-slate-500">
                {sel.runId} / {sel.agentId}
              </span>
            )}
          </h2>
          <div className="min-h-[12rem] rounded-xl border border-slate-800/80 bg-slate-950/40 p-3">
            {sel == null && (
              <p className="text-sm text-slate-500">
                Select a bundle to list files and sizes (no file contents).
              </p>
            )}
            {sel != null && assetsLoading && (
              <div className="flex items-center gap-2 text-slate-500">
                <Loader2 className="h-4 w-4 animate-spin" />
                Loading&hellip;
              </div>
            )}
            {sel != null && !assetsLoading && assetsError && (
              <p className="text-sm text-rose-300">{assetsError}</p>
            )}
            {sel != null &&
              !assetsLoading &&
              !assetsError &&
              assets.length === 0 && (
                <p className="text-sm text-slate-500">No files in bundle.</p>
              )}
            {sel != null &&
              !assetsLoading &&
              !assetsError &&
              assets.length > 0 && (
                <ul className="max-h-[28rem] space-y-1 overflow-y-auto font-mono text-xs text-slate-300">
                  {assets.map((a) => (
                    <li
                      key={a.path}
                      className="flex justify-between gap-2 border-b border-slate-800/30 py-0.5"
                    >
                      <span className="break-all text-emerald-200/80">
                        {a.path}
                      </span>
                      <span className="shrink-0 text-slate-500">
                        {formatBytes(a.size_bytes)}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
          </div>
        </div>
      </div>
    </div>
  );
}
