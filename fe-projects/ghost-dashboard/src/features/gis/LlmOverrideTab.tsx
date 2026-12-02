import { useCallback, useEffect, useMemo, useState } from "react";
import { Cpu, Loader2, RefreshCw, Sparkles, X } from "lucide-react";
import { api } from "../../api/client";
import { ghostPaths, unwrapAgentsList } from "../../api/ghostPaths";
import { SearchableSelect } from "../../components/SearchableSelect";
import { gits } from "../../theme/gitsUi";
import {
  DEFAULT_MODEL_BY_PROVIDER,
  LLM_PROVIDERS,
  MODELS_BY_PROVIDER,
  normalizeProvider,
  type LlmProviderId,
} from "../../data/llmOverrideCatalog";

type AgentModelRow = {
  id: string;
  name?: string;
  archetype?: string;
  status?: string;
  provider: string;
  model: string;
  whisperModel: string;
  isOverride: boolean;
  modelLoading: boolean;
  modelError?: string;
};

type ModelInfoResponse = {
  provider?: string;
  model?: string;
  whisper_model?: string;
  is_override?: boolean;
  has_global_override?: boolean;
  global?: { provider?: string; model?: string; whisper_model?: string };
  base?: { provider?: string; model?: string; whisper_model?: string };
};

type GlobalModelResponse = {
  has_global_override?: boolean;
  provider?: string;
  model?: string;
  whisper_model?: string;
};

export function LlmOverrideTab() {
  const [rows, setRows] = useState<AgentModelRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [listError, setListError] = useState<string | null>(null);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [providerFilter, setProviderFilter] = useState<LlmProviderId | "">("");
  const [modelFilter, setModelFilter] = useState("");
  const [titleSearch, setTitleSearch] = useState("");

  const [modalOpen, setModalOpen] = useState(false);
  /** `global` uses the same modal body but PATCHes `/api/model/global`. */
  const [applyTarget, setApplyTarget] = useState<"selection" | "global">(
    "selection",
  );
  const [applyBusy, setApplyBusy] = useState(false);
  const [resetBusy, setResetBusy] = useState(false);
  const [globalBusy, setGlobalBusy] = useState(false);
  const [globalInfo, setGlobalInfo] = useState<{
    loading: boolean;
    hasGlobal: boolean;
    provider: string;
    model: string;
    whisperModel: string;
  }>({
    loading: true,
    hasGlobal: false,
    provider: "",
    model: "",
    whisperModel: "",
  });

  const [pickProvider, setPickProvider] = useState<LlmProviderId>("gemini");
  const [pickModel, setPickModel] = useState(DEFAULT_MODEL_BY_PROVIDER.gemini);
  const [pickModelCustom, setPickModelCustom] = useState("");
  const [pickWhisper, setPickWhisper] = useState(false);
  const [pickWhisperModel, setPickWhisperModel] = useState("");
  const [pickWhisperCustom, setPickWhisperCustom] = useState("");

  const loadModelFor = useCallback(async (id: string) => {
    const res = await api.get<ModelInfoResponse>(ghostPaths.agentModel(id));
    return res;
  }, []);

  const loadGlobal = useCallback(async () => {
    setGlobalInfo((g) => ({ ...g, loading: true }));
    const res = await api.get<GlobalModelResponse>(ghostPaths.globalModel());
    if (!res.success || res.data === undefined) {
      setGlobalInfo({
        loading: false,
        hasGlobal: false,
        provider: "",
        model: "",
        whisperModel: "",
      });
      return;
    }
    const d = res.data;
    setGlobalInfo({
      loading: false,
      hasGlobal: Boolean(d.has_global_override),
      provider: String(d.provider ?? ""),
      model: String(d.model ?? ""),
      whisperModel: String(d.whisper_model ?? ""),
    });
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    setListError(null);
    try {
      void loadGlobal();
      const res = await api.get<unknown>(ghostPaths.agents());
      if (!res.success || res.data === undefined) {
        setListError(res.error || "Failed to load agents");
        setRows([]);
        return;
      }
      const raw = unwrapAgentsList(res.data);
      const base: AgentModelRow[] = raw.map((r) => ({
        id: String(r.id ?? ""),
        name: r.name != null ? String(r.name) : undefined,
        archetype: r.archetype != null ? String(r.archetype) : undefined,
        status: r.status != null ? String(r.status) : undefined,
        provider: "",
        model: "",
        whisperModel: "",
        isOverride: false,
        modelLoading: true,
      }));

      setRows(base);
      setSelected(new Set());

      await Promise.all(
        base.map(async (b) => {
          const mr = await loadModelFor(b.id);
          setRows((prev) =>
            prev.map((row) => {
              if (row.id !== b.id) return row;
              if (!mr.success || mr.data === undefined) {
                return {
                  ...row,
                  modelLoading: false,
                  modelError: mr.error || "Failed to load model info",
                };
              }
              const d = mr.data;
              return {
                ...row,
                provider: String(d.provider ?? ""),
                model: String(d.model ?? ""),
                whisperModel: String(d.whisper_model ?? ""),
                isOverride: Boolean(d.is_override),
                modelLoading: false,
              };
            }),
          );
        }),
      );
    } finally {
      setLoading(false);
    }
  }, [loadModelFor, loadGlobal]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!modalOpen) return;
    const def = DEFAULT_MODEL_BY_PROVIDER[pickProvider];
    setPickModel(
      MODELS_BY_PROVIDER[pickProvider].includes(def)
        ? def
        : (MODELS_BY_PROVIDER[pickProvider][0] ?? def),
    );
    setPickModelCustom("");
    setPickWhisper(false);
    setPickWhisperModel("");
    setPickWhisperCustom("");
  }, [modalOpen, pickProvider]);

  const modelFilterLower = modelFilter.trim().toLowerCase();
  const titleLower = titleSearch.trim().toLowerCase();

  const filtered = useMemo(() => {
    const list = rows.filter((r) => {
      if (providerFilter) {
        const p = normalizeProvider(r.provider);
        if (p !== providerFilter) return false;
      }
      if (modelFilterLower && !r.model.toLowerCase().includes(modelFilterLower))
        return false;
      if (titleLower) {
        const name = (r.name ?? "").toLowerCase();
        const id = r.id.toLowerCase();
        const arch = (r.archetype ?? "").toLowerCase();
        if (
          !name.includes(titleLower) &&
          !id.includes(titleLower) &&
          !arch.includes(titleLower)
        )
          return false;
      }
      return true;
    });
    return [...list].sort((a, b) => {
      if (a.isOverride !== b.isOverride) return a.isOverride ? -1 : 1;
      const an = (a.name ?? a.id).toLowerCase();
      const bn = (b.name ?? b.id).toLowerCase();
      if (an !== bn) return an.localeCompare(bn);
      return a.id.localeCompare(b.id);
    });
  }, [rows, providerFilter, modelFilterLower, titleLower]);

  const filteredIds = useMemo(
    () => new Set(filtered.map((r) => r.id)),
    [filtered],
  );

  const toggle = (id: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const selectAllFiltered = () => {
    setSelected((prev) => {
      const next = new Set(prev);
      for (const id of filteredIds) next.add(id);
      return next;
    });
  };

  const unselectAllFiltered = () => {
    setSelected((prev) => {
      const next = new Set(prev);
      for (const id of filteredIds) next.delete(id);
      return next;
    });
  };

  const effectiveMainModel = pickModelCustom.trim() || pickModel;
  const effectiveWhisperModel = pickWhisper
    ? pickWhisperCustom.trim() || pickWhisperModel || effectiveMainModel
    : "";

  const runOverwrite = async () => {
    const body: { provider: string; model: string; whisper_model?: string } = {
      provider: pickProvider,
      model: effectiveMainModel,
    };
    if (pickWhisper && effectiveWhisperModel) {
      body.whisper_model = effectiveWhisperModel;
    }

    if (applyTarget === "global") {
      setApplyBusy(true);
      const res = await api.patch<GlobalModelResponse>(
        ghostPaths.globalModel(),
        body,
      );
      setApplyBusy(false);
      setModalOpen(false);
      if (!res.success) {
        window.alert(res.error ?? "Global override failed");
      }
      void load();
      return;
    }

    const ids = [...selected].filter((id) => rows.some((r) => r.id === id));
    if (ids.length === 0) {
      window.alert("Select at least one agent.");
      return;
    }

    setApplyBusy(true);
    const errors: string[] = [];
    for (const id of ids) {
      const res = await api.patch<ModelInfoResponse>(
        ghostPaths.agentModel(id),
        body,
      );
      if (!res.success) {
        errors.push(`${id}: ${res.error ?? "failed"}`);
      }
    }
    setApplyBusy(false);
    setModalOpen(false);
    if (errors.length > 0) {
      window.alert(
        `Some overrides failed:\n${errors.slice(0, 8).join("\n")}${errors.length > 8 ? "\n…" : ""}`,
      );
    }
    void load();
  };

  const runResetGlobal = async () => {
    if (!window.confirm("Clear global LLM override for all agents?")) return;
    setGlobalBusy(true);
    const res = await api.delete<GlobalModelResponse>(ghostPaths.globalModel());
    setGlobalBusy(false);
    if (!res.success) {
      window.alert(res.error ?? "Failed to reset global override");
      return;
    }
    void load();
  };

  const runResetSelected = async () => {
    const ids = [...selected].filter((id) => rows.some((r) => r.id === id));
    if (ids.length === 0) {
      window.alert("Select at least one agent.");
      return;
    }
    if (
      !window.confirm(
        `Reset LLM override to config.md for ${ids.length} agent(s)?`,
      )
    )
      return;
    setResetBusy(true);
    const errors: string[] = [];
    for (const id of ids) {
      const res = await api.delete<ModelInfoResponse>(
        ghostPaths.agentModel(id),
      );
      if (!res.success) {
        errors.push(`${id}: ${res.error ?? "failed"}`);
      }
    }
    setResetBusy(false);
    if (errors.length > 0) {
      window.alert(
        `Some resets failed:\n${errors.slice(0, 8).join("\n")}${errors.length > 8 ? "\n…" : ""}`,
      );
    }
    void load();
  };

  const catalogModels = MODELS_BY_PROVIDER[pickProvider];

  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <button
          type="button"
          onClick={() => void load()}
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
          With PostgreSQL, overrides persist in{" "}
          <code className="text-cyan-400/90">agents.config_overrides</code> and{" "}
          <code className="text-cyan-400/90">world_llm_global</code>. Without a
          DB (local tests), they are in-memory only. API:{" "}
          <code className="text-cyan-400/90">PATCH /api/agents/…/model</code>,{" "}
          <code className="text-cyan-400/90">PATCH /api/model/global</code>.
        </span>
      </div>

      <div
        className={`mb-4 flex flex-wrap items-start justify-between gap-4 rounded-xl border border-amber-500/25 bg-amber-950/20 p-4`}
      >
        <div className="min-w-0 flex-1">
          <div className="text-sm font-medium text-amber-100/95">
            Global override (all agents)
          </div>
          <p className="mt-1 text-xs text-slate-500">
            When set, every agent uses this unless it has a per-agent override.
            New agents pick it up immediately. Persisted when using PostgreSQL.
          </p>
          {globalInfo.loading ? (
            <p className="mt-2 text-xs text-slate-500">
              <Loader2 className="inline h-3.5 w-3.5 animate-spin" /> Loading…
            </p>
          ) : globalInfo.hasGlobal ? (
            <dl className="mt-2 grid gap-1 font-mono text-xs text-slate-300 sm:grid-cols-3">
              <div>
                <dt className="text-slate-500">provider</dt>
                <dd>{globalInfo.provider || "—"}</dd>
              </div>
              <div>
                <dt className="text-slate-500">model</dt>
                <dd className="truncate" title={globalInfo.model}>
                  {globalInfo.model || "—"}
                </dd>
              </div>
              <div>
                <dt className="text-slate-500">whisper</dt>
                <dd className="truncate" title={globalInfo.whisperModel}>
                  {globalInfo.whisperModel || "—"}
                </dd>
              </div>
            </dl>
          ) : (
            <p className="mt-2 text-xs text-slate-600">
              No global override active.
            </p>
          )}
        </div>
        <div className="flex shrink-0 flex-wrap gap-2">
          <button
            type="button"
            onClick={() => {
              setApplyTarget("global");
              setModalOpen(true);
            }}
            disabled={loading}
            className="inline-flex items-center gap-2 rounded-lg border border-amber-500/40 bg-amber-950/40 px-3 py-2 text-sm font-medium text-amber-100 hover:border-amber-400/55 disabled:opacity-40"
          >
            <Sparkles className="h-4 w-4" />
            Set global…
          </button>
          <button
            type="button"
            onClick={() => void runResetGlobal()}
            disabled={globalBusy || globalInfo.loading || !globalInfo.hasGlobal}
            className={`inline-flex items-center gap-2 ${gits.btnGhostSm} disabled:opacity-40`}
          >
            {globalBusy ? <Loader2 className="h-4 w-4 animate-spin" /> : null}
            Reset global
          </button>
        </div>
      </div>

      {listError && (
        <div className={`mb-4 ${gits.configErrBanner}`} role="alert">
          {listError}
        </div>
      )}

      <div
        className={`mb-4 grid gap-3 rounded-xl border border-cyan-500/20 bg-slate-950/50 p-4 sm:grid-cols-2 lg:grid-cols-4`}
      >
        <label className="flex flex-col gap-1 text-xs">
          <span className={gits.hudLabel}>Search</span>
          <input
            className={gits.inputSm}
            placeholder="Name, id, archetype…"
            value={titleSearch}
            onChange={(e) => setTitleSearch(e.target.value)}
          />
        </label>
        <label className="flex flex-col gap-1 text-xs">
          <span className={gits.hudLabel}>Filter by provider</span>
          <SearchableSelect
            className="min-w-0"
            triggerClassName={gits.inputSm}
            value={providerFilter}
            onChange={(v) => setProviderFilter(v as LlmProviderId | "")}
            items={LLM_PROVIDERS.map((p) => ({ value: p.id, title: p.label }))}
            allowEmpty
            emptyLabel="All providers"
          />
        </label>
        <label className="flex flex-col gap-1 text-xs">
          <span className={gits.hudLabel}>Filter by model (substring)</span>
          <input
            className={gits.inputSm}
            placeholder="e.g. flash, gpt-4, claude"
            value={modelFilter}
            onChange={(e) => setModelFilter(e.target.value)}
          />
        </label>
        <div className="flex flex-col justify-end gap-2 sm:flex-row sm:items-end">
          <button
            type="button"
            className={gits.btnGhostSm}
            onClick={selectAllFiltered}
          >
            Select all (filtered)
          </button>
          <button
            type="button"
            className={gits.btnGhostSm}
            onClick={unselectAllFiltered}
          >
            Unselect all (filtered)
          </button>
        </div>
      </div>

      <div className="mb-4 flex flex-wrap items-center gap-3">
        <button
          type="button"
          onClick={() => {
            setApplyTarget("selection");
            setModalOpen(true);
          }}
          disabled={selected.size === 0 || loading}
          className="inline-flex items-center gap-2 rounded-lg border border-fuchsia-500/40 bg-fuchsia-950/30 px-4 py-2 text-sm font-medium text-fuchsia-100 shadow-[0_0_20px_-6px_rgba(232,121,250,0.35)] hover:border-fuchsia-400/60 disabled:opacity-40"
        >
          <Sparkles className="h-4 w-4" />
          Overwrite…
        </button>
        <button
          type="button"
          onClick={() => void runResetSelected()}
          disabled={selected.size === 0 || loading || resetBusy}
          className={`inline-flex items-center gap-2 ${gits.btnGhostSm} disabled:opacity-40`}
        >
          {resetBusy ? <Loader2 className="h-4 w-4 animate-spin" /> : null}
          Reset to config.md
        </button>
        <span className="text-xs text-slate-500">
          {selected.size} selected · {filtered.length} shown / {rows.length}{" "}
          agents
        </span>
      </div>

      <div className="overflow-x-auto rounded-xl border border-cyan-500/15">
        <table className="min-w-full divide-y divide-slate-800/90 text-sm">
          <thead className={gits.tableHead}>
            <tr>
              <th className="w-10 px-3 py-2" scope="col">
                <span className="sr-only">Select</span>
              </th>
              <th className="px-3 py-2">Agent</th>
              <th className="px-3 py-2">Status</th>
              <th className="px-3 py-2">Provider</th>
              <th className="px-3 py-2">Model</th>
              <th className="px-3 py-2">Whisper</th>
              <th className="px-3 py-2">Override</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-800/80 bg-slate-950/40">
            {filtered.map((r) => (
              <tr
                key={r.id}
                className={`${gits.tableRow} ${r.isOverride ? "bg-fuchsia-950/15" : ""}`}
              >
                <td className="px-3 py-2">
                  <input
                    type="checkbox"
                    className="h-4 w-4 rounded border-slate-600 bg-slate-900 text-cyan-600 focus:ring-cyan-500/40"
                    checked={selected.has(r.id)}
                    onChange={() => toggle(r.id)}
                    disabled={r.modelLoading}
                  />
                </td>
                <td className="px-3 py-2 text-slate-200">
                  <div className="font-medium">{r.name || r.id}</div>
                  <div className="font-mono text-xs text-slate-500">{r.id}</div>
                  {r.archetype ? (
                    <div className="text-xs text-slate-500">{r.archetype}</div>
                  ) : null}
                </td>
                <td className="px-3 py-2 text-slate-400">{r.status ?? "—"}</td>
                <td className="px-3 py-2 font-mono text-xs text-cyan-200/90">
                  {r.modelLoading ? (
                    <Loader2 className="h-4 w-4 animate-spin text-slate-500" />
                  ) : (
                    r.provider || "—"
                  )}
                </td>
                <td
                  className="max-w-[14rem] truncate px-3 py-2 font-mono text-xs text-slate-300"
                  title={r.model}
                >
                  {r.modelLoading ? "…" : r.model || "—"}
                </td>
                <td
                  className="max-w-[12rem] truncate px-3 py-2 font-mono text-xs text-slate-400"
                  title={r.whisperModel}
                >
                  {r.modelLoading ? "…" : r.whisperModel || "—"}
                </td>
                <td className="px-3 py-2">
                  {r.modelError ? (
                    <span
                      className="text-xs text-amber-400"
                      title={r.modelError}
                    >
                      err
                    </span>
                  ) : r.isOverride ? (
                    <span className="rounded bg-fuchsia-950/50 px-2 py-0.5 text-xs text-fuchsia-300">
                      yes
                    </span>
                  ) : (
                    <span className="text-xs text-slate-600">no</span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {filtered.length === 0 && !loading && (
          <p className="px-4 py-8 text-center text-sm text-slate-500">
            No agents match the current filters.
          </p>
        )}
      </div>

      {modalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
          <button
            type="button"
            className="absolute inset-0 bg-black/65"
            aria-label="Close"
            onClick={() => !applyBusy && setModalOpen(false)}
          />
          <div
            className={`relative max-h-[90vh] w-full max-w-lg overflow-y-auto p-6 ${gits.card}`}
            role="dialog"
            aria-labelledby="llm-override-title"
            aria-modal="true"
          >
            <div className="mb-4 flex items-start justify-between gap-3">
              <div className="flex items-center gap-3">
                <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-cyan-950/80 ring-1 ring-cyan-500/35">
                  <Cpu className="h-5 w-5 text-cyan-300" />
                </div>
                <div>
                  <h3
                    id="llm-override-title"
                    className="text-lg font-semibold text-slate-100"
                  >
                    {applyTarget === "global"
                      ? "Global LLM override"
                      : "LLM override"}
                  </h3>
                  <p className="text-xs text-slate-500">
                    {applyTarget === "global" ? (
                      <>
                        Applies to all agents unless a per-agent override is
                        set.{" "}
                      </>
                    ) : (
                      <>
                        Applies to {selected.size} selected agent
                        {selected.size === 1 ? "" : "s"}.{" "}
                      </>
                    )}
                    Provider must match a Ghost registry name (API keys in
                    devtools).
                  </p>
                </div>
              </div>
              <button
                type="button"
                className="rounded p-1 text-slate-500 hover:bg-slate-800 hover:text-slate-200"
                onClick={() => !applyBusy && setModalOpen(false)}
                aria-label="Close"
              >
                <X className="h-5 w-5" />
              </button>
            </div>

            <div className="space-y-4">
              <label className="flex flex-col gap-1 text-xs">
                <span className={gits.hudLabel}>Provider</span>
                <SearchableSelect
                  className="w-full"
                  triggerClassName={gits.input}
                  value={pickProvider}
                  onChange={(v) => setPickProvider(v as LlmProviderId)}
                  items={LLM_PROVIDERS.map((p) => ({
                    value: p.id,
                    title: p.label,
                  }))}
                  disabled={applyBusy}
                />
              </label>

              <label className="flex flex-col gap-1 text-xs">
                <span className={gits.hudLabel}>Model</span>
                <SearchableSelect
                  className="w-full"
                  triggerClassName={gits.input}
                  value={pickModel}
                  onChange={setPickModel}
                  items={catalogModels.map((m) => ({ value: m, title: m }))}
                  disabled={applyBusy}
                />
              </label>

              <label className="flex flex-col gap-1 text-xs">
                <span className={gits.hudLabel}>
                  Custom model ID (optional)
                </span>
                <input
                  className={gits.input}
                  placeholder="Overrides dropdown when non-empty"
                  value={pickModelCustom}
                  onChange={(e) => setPickModelCustom(e.target.value)}
                  disabled={applyBusy}
                />
              </label>

              <label className="flex cursor-pointer items-center gap-2 text-sm text-slate-300">
                <input
                  type="checkbox"
                  className="h-4 w-4 rounded border-slate-600 bg-slate-900 text-cyan-600"
                  checked={pickWhisper}
                  onChange={(e) => {
                    const on = e.target.checked;
                    setPickWhisper(on);
                    if (on) {
                      const main = pickModelCustom.trim() || pickModel;
                      setPickWhisperModel(main);
                      setPickWhisperCustom("");
                    }
                  }}
                  disabled={applyBusy}
                />
                Set Ghost Whisper / consolidation model separately
              </label>

              {pickWhisper && (
                <>
                  <label className="flex flex-col gap-1 text-xs">
                    <span className={gits.hudLabel}>Whisper model</span>
                    <SearchableSelect
                      className="w-full"
                      triggerClassName={gits.input}
                      value={pickWhisperModel || catalogModels[0]!}
                      onChange={setPickWhisperModel}
                      items={catalogModels.map((m) => ({ value: m, title: m }))}
                      disabled={applyBusy}
                    />
                  </label>
                  <label className="flex flex-col gap-1 text-xs">
                    <span className={gits.hudLabel}>
                      Custom whisper model (optional)
                    </span>
                    <input
                      className={gits.input}
                      placeholder="Overrides whisper dropdown when non-empty"
                      value={pickWhisperCustom}
                      onChange={(e) => setPickWhisperCustom(e.target.value)}
                      disabled={applyBusy}
                    />
                  </label>
                </>
              )}
            </div>

            <div className="mt-6 flex justify-end gap-3 border-t border-slate-800/80 pt-4">
              <button
                type="button"
                className="rounded-lg bg-slate-800/90 px-4 py-2 text-sm text-slate-200 hover:bg-slate-700 disabled:opacity-50"
                onClick={() => setModalOpen(false)}
                disabled={applyBusy}
              >
                Cancel
              </button>
              <button
                type="button"
                className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/40 bg-cyan-950/40 px-4 py-2 text-sm font-medium text-cyan-100 hover:border-cyan-400/60 disabled:opacity-50"
                onClick={() => void runOverwrite()}
                disabled={applyBusy}
              >
                {applyBusy ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Sparkles className="h-4 w-4" />
                )}
                {applyTarget === "global"
                  ? "Apply global override"
                  : "Apply override"}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
