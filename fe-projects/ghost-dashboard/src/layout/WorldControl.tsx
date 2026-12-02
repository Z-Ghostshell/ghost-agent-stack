import { Loader2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { apiFetch } from "../api/client";
import { ghostPaths } from "../api/ghostPaths";
import { SearchableSelect } from "../components/SearchableSelect";

const RELOAD_DELAY_MS = 1000;

export function WorldControl() {
  const [status, setStatus] = useState<{
    loaded: boolean;
    config_file?: string;
    world_name?: string;
  } | null>(null);
  const [configs, setConfigs] = useState<string[]>([]);
  const [selected, setSelected] = useState("");
  const [loading, setLoading] = useState(false);
  const [reloadOverlay, setReloadOverlay] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  const scheduleReloadAfterDelay = useCallback(async () => {
    setReloadOverlay(true);
    await new Promise<void>((resolve) => setTimeout(resolve, RELOAD_DELAY_MS));
    window.location.reload();
  }, []);

  const refresh = useCallback(async () => {
    try {
      const r = await apiFetch(ghostPaths.worldsStatus());
      if (!r.ok) {
        throw new Error(await r.text());
      }
      const j = (await r.json()) as {
        loaded?: boolean;
        config_file?: string;
        world_name?: string;
      };
      setStatus({
        loaded: !!j.loaded,
        config_file: j.config_file,
        world_name: j.world_name,
      });
    } catch (e) {
      setErr(e instanceof Error ? e.message : "status failed");
    }
  }, []);

  const loadConfigs = useCallback(async () => {
    try {
      const r = await apiFetch(ghostPaths.worldsConfigs());
      if (!r.ok) {
        throw new Error(await r.text());
      }
      const j = (await r.json()) as { configs?: string[] };
      setConfigs(j.configs ?? []);
    } catch (e) {
      setErr(e instanceof Error ? e.message : "configs failed");
    }
  }, []);

  useEffect(() => {
    void refresh();
    void loadConfigs();
  }, [refresh, loadConfigs]);

  // Keep the select in sync with the server so a loaded world shows the active YAML (disabled selects often won't open).
  useEffect(() => {
    const f = status?.config_file?.trim();
    if (status?.loaded && f) {
      setSelected(f);
    }
  }, [status?.loaded, status?.config_file]);

  const loadWorld = async () => {
    if (!selected) {
      return;
    }
    setLoading(true);
    setErr(null);
    try {
      const r = await apiFetch(ghostPaths.worldsLoad(), {
        method: "POST",
        body: JSON.stringify({ config: selected }),
      });
      if (!r.ok) {
        throw new Error(await r.text());
      }
      await scheduleReloadAfterDelay();
    } catch (e) {
      setErr(e instanceof Error ? e.message : "load failed");
    } finally {
      setLoading(false);
    }
  };

  const unloadWorld = async () => {
    setLoading(true);
    setErr(null);
    try {
      const r = await apiFetch(ghostPaths.worldsUnload(), { method: "POST" });
      if (!r.ok) {
        throw new Error(await r.text());
      }
      await scheduleReloadAfterDelay();
    } catch (e) {
      setErr(e instanceof Error ? e.message : "unload failed");
    } finally {
      setLoading(false);
    }
  };

  const loaded = status?.loaded;
  const needsWorld = status !== null && !status.loaded;
  const statusLine = loaded ? (
    <span className="text-slate-200">
      {status?.world_name ?? "?"}
      {status?.config_file ? (
        <span className="text-slate-400"> ({status.config_file})</span>
      ) : null}
    </span>
  ) : (
    <span>
      <span
        className={
          needsWorld
            ? "world-loader-idle-text font-medium text-cyan-200"
            : "text-slate-200"
        }
      >
        Idle
      </span>
      <span className="text-slate-400"> (no world)</span>
    </span>
  );

  return (
    <>
      {reloadOverlay && (
        <div
          className="fixed inset-0 z-[9999] flex items-center justify-center bg-slate-950/85 backdrop-blur-sm"
          role="status"
          aria-live="polite"
          aria-label="Reloading"
        >
          <Loader2 className="h-10 w-10 animate-spin text-cyan-400" />
        </div>
      )}
      <div
        className={`min-w-[236px] rounded-lg border bg-slate-900/60 px-3.5 py-3 text-sm text-slate-300 ${
          needsWorld ? "world-loader-idle-attention" : "border-cyan-500/20"
        }`}
      >
        <div className="font-mono text-[11px] uppercase tracking-wider text-cyan-500/80">
          World
        </div>
        <div className="mt-1.5 break-words text-[13px] leading-snug">
          {statusLine}
        </div>
        {needsWorld && (
          <p className="world-loader-idle-hint mt-2 rounded border bg-amber-950/35 px-2 py-2 text-[12px] leading-relaxed text-amber-100/95">
            <span className="font-medium text-amber-200">
              Load a world first
            </span>{" "}
            — choose a YAML above, then{" "}
            <span className="font-mono text-amber-100/90">Load</span>, before
            agents and schedules run.
          </p>
        )}
        {err && <div className="mt-1.5 text-[12px] text-red-400/90">{err}</div>}
        <div className="mt-3 flex flex-wrap items-center gap-2.5">
          <SearchableSelect
            className="max-w-[200px] shrink-0"
            triggerClassName="max-w-[200px] min-h-[2rem] w-full shrink-0 rounded border border-slate-600 bg-slate-950 px-2 py-1.5 text-[12px] text-slate-200"
            value={selected}
            onChange={setSelected}
            items={configs.map((c) => ({ value: c, title: c }))}
            allowEmpty
            emptyLabel="Select YAML…"
            disabled={loading}
          />
          <button
            type="button"
            className="rounded border border-cyan-600/50 bg-cyan-950/50 px-3 py-1.5 text-[12px] text-cyan-200 hover:bg-cyan-900/50 disabled:opacity-40"
            disabled={loading || !selected || !!loaded}
            onClick={() => void loadWorld()}
          >
            Load
          </button>
          <button
            type="button"
            className="rounded border border-amber-700/50 bg-amber-950/40 px-3 py-1.5 text-[12px] text-amber-200 hover:bg-amber-900/40 disabled:opacity-40"
            disabled={loading || !loaded}
            onClick={() => void unloadWorld()}
          >
            Unload
          </button>
          <button
            type="button"
            className="text-[11px] text-slate-500 underline hover:text-slate-300"
            onClick={() => {
              void refresh();
              void loadConfigs();
            }}
          >
            Refresh
          </button>
        </div>
      </div>
    </>
  );
}
