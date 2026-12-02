import { Loader2, Save } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { getAdminConfig, patchAdminConfig } from "../api/ghostvault";
import type { AdminConfig } from "../api/types";
import { useTenant } from "../context/tenantContext";
import { gits } from "../theme/gvUi";

export default function ConfigPage() {
  const { hasAdminKey } = useTenant();

  const [config, setConfig] = useState<AdminConfig | null>(null);
  const [baseUrl, setBaseUrl] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [defaultModel, setDefaultModel] = useState("");
  const [dim, setDim] = useState("1536");

  const [loading, setLoading] = useState(false);
  const [savingCluster, setSavingCluster] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [msg, setMsg] = useState<string | null>(null);

  const loadConfig = useCallback(async () => {
    if (!hasAdminKey) return;
    setLoading(true);
    setErr(null);
    try {
      const c = await getAdminConfig();
      setConfig(c);
      setBaseUrl(c.embedding.base_url);
      setDefaultModel(c.embedding.model);
      setDim(String(c.embedding.dim));
      setApiKey("");
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Failed to load config");
    } finally {
      setLoading(false);
    }
  }, [hasAdminKey]);

  useEffect(() => {
    void loadConfig();
  }, [loadConfig]);

  const saveCluster = async () => {
    setSavingCluster(true);
    setErr(null);
    setMsg(null);
    try {
      const body: Parameters<typeof patchAdminConfig>[0] = {
        embedding_base_url: baseUrl.trim(),
        embedding_model: defaultModel.trim(),
      };
      const dimNum = Number(dim);
      if (Number.isFinite(dimNum) && dimNum > 0) {
        body.embedding_dim = Math.floor(dimNum);
      }
      if (apiKey.trim()) {
        body.embedding_api_key = apiKey.trim();
      }
      await patchAdminConfig(body);
      setApiKey("");
      setMsg(
        "Cluster config saved. New collections pre-fill from these defaults; existing collections are unchanged.",
      );
      await loadConfig();
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Save failed");
    } finally {
      setSavingCluster(false);
    }
  };

  return (
    <div>
      <h1 className={gits.pageTitle}>Config</h1>
      <p className={`mt-1 ${gits.pageSub}`}>
        LLM router URL and API key for embeddings, plus cluster defaults that
        pre-fill the{" "}
        <Link to="/collections" className="text-cyan-400/90 hover:underline">
          Create collection
        </Link>{" "}
        dialog.
      </p>

      {!hasAdminKey ? (
        <div className={`mt-4 ${gits.configErrBanner}`}>
          Set the admin API key in the header to change cluster config.
        </div>
      ) : null}

      <div className={`${gits.card} mt-6 space-y-4 p-6`}>
        <h2 className="text-sm font-semibold text-cyan-200/90">
          Embedding provider (cluster-wide)
        </h2>
        <p className="text-xs text-slate-500">
          Base URL must include <code className="text-slate-400">/v1</code>{" "}
          (e.g.{" "}
          <code className="text-slate-400">
            https://llm-router.example.com/v1
          </code>
          ). Persisted in gvsvd Postgres and applied immediately to workers.
        </p>
        {config && !config.embedding.configured ? (
          <div className={gits.configErrBanner}>
            Embedding is not configured. Index jobs will fail until base URL and
            API key are set.
          </div>
        ) : null}
        <div className="grid gap-4 md:grid-cols-2">
          <label className="md:col-span-2">
            <span className={gits.hudLabel}>LLM router / OpenAI base URL</span>
            <input
              type="url"
              value={baseUrl}
              onChange={(e) => setBaseUrl(e.target.value)}
              placeholder="https://llm-router.example.com/v1"
              className={`mt-2 w-full ${gits.input} font-mono text-xs`}
            />
          </label>
          <label className="md:col-span-2">
            <span className={gits.hudLabel}>API key</span>
            <input
              type="password"
              value={apiKey}
              onChange={(e) => setApiKey(e.target.value)}
              placeholder={
                config?.embedding.api_key_set
                  ? "Leave blank to keep current key"
                  : "Router or OpenAI API key"
              }
              autoComplete="off"
              className={`mt-2 w-full ${gits.input} font-mono text-xs`}
            />
          </label>
          <label>
            <span className={gits.hudLabel}>Default embedding model ID</span>
            <input
              type="text"
              value={defaultModel}
              onChange={(e) => setDefaultModel(e.target.value)}
              placeholder="text-embedding-3-small"
              className={`mt-2 w-full ${gits.input} font-mono text-xs`}
            />
            <p className="mt-1 text-xs text-slate-500">
              Copied into each new collection at create time.
            </p>
          </label>
          <label>
            <span className={gits.hudLabel}>Vector dimension</span>
            <input
              type="number"
              min={1}
              value={dim}
              onChange={(e) => setDim(e.target.value)}
              className={`mt-2 w-full ${gits.input}`}
            />
            <p className="mt-1 text-xs text-slate-500">
              Shared by all collections. Changing after data exists requires a
              clean vault.
            </p>
          </label>
        </div>
        <button
          type="button"
          disabled={savingCluster || loading || !hasAdminKey}
          onClick={() => void saveCluster()}
          className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/40 bg-cyan-950/50 px-4 py-2 text-sm text-cyan-100 hover:bg-cyan-950/70 disabled:opacity-50"
        >
          {savingCluster ? (
            <Loader2 className="h-4 w-4 animate-spin" />
          ) : (
            <Save className="h-4 w-4" />
          )}
          Save cluster config
        </button>
      </div>

      {config ? (
        <div className={`${gits.card} mt-6 p-6`}>
          <h2 className="text-sm font-semibold text-cyan-200/90">
            Chunking defaults (new collections)
          </h2>
          <p className="mt-1 text-xs text-slate-500">
            Pre-fill values for the create-collection dialog. From{" "}
            <code className="text-slate-400">configs/gvsvd.yaml</code> on the
            gvsvd process; adjust per collection only at create on the{" "}
            <Link
              to="/collections"
              className="text-cyan-400/90 hover:underline"
            >
              Collections
            </Link>{" "}
            tab.
          </p>
          <dl className="mt-4 grid gap-2 text-sm sm:grid-cols-2">
            <div>
              <dt className={gits.hudLabel}>Chunk size / overlap</dt>
              <dd className="font-mono text-slate-200">
                {config.chunker.size} / {config.chunker.overlap}
              </dd>
            </div>
            <div>
              <dt className={gits.hudLabel}>Markdown-aware</dt>
              <dd className="font-mono text-slate-200">
                {config.chunker.markdown_aware ? "yes" : "no"}
              </dd>
            </div>
          </dl>
        </div>
      ) : null}

      {(err || msg) && (
        <div
          className={`mt-4 ${
            err
              ? gits.configErrBanner
              : "rounded-lg border border-emerald-500/30 bg-emerald-950/30 px-4 py-3 text-sm text-emerald-100"
          }`}
        >
          {err || msg}
        </div>
      )}
    </div>
  );
}
