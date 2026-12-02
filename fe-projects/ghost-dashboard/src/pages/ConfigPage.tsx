import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import {
  Bot,
  Brain,
  CheckCircle2,
  Cpu,
  Database,
  FolderGit2,
  GitBranch,
  KeyRound,
  Layers,
  Loader2,
  Lock,
  MessageSquare,
  Plus,
  Radio,
  RefreshCw,
  Route,
  Sparkles,
  Wrench,
  Zap,
} from "lucide-react";
import { Link } from "react-router-dom";
import { SearchableAgentSelect } from "../components/SearchableAgentSelect";
import { SearchableSelect } from "../components/SearchableSelect";
import { gits } from "../theme/gitsUi";
import { useTabParam } from "../hooks/useTabParam";
import { ghostPaths, unwrapAgentsList } from "../api/ghostPaths";
import { apiGetJson } from "../api/client";
import {
  fetchWorkspaceRepos,
  workspaceRepoAction,
} from "../features/repos/repoApi";
import type { WorkspaceRepoEntry } from "../features/repos/types";
import {
  deleteDevtoolsSecret,
  listDevtoolsSecrets,
  upsertDevtoolsSecret,
  type DevtoolsSecretRow,
} from "../features/config/secretsApi";

const CONFIG_TABS = [
  "llm",
  "multimodel",
  "channel",
  "devtools",
  "secrets",
  "repos",
] as const;

// Meta router config. When set, every provider below (and the TTS router) is
// derived from this single endpoint + key. Individual provider fields override it.
const LLM_ROUTER_CONFIG = {
  baseUrlKey: "LLM_ROUTER_BASE_URL",
  apiKeyKey: "LLM_ROUTER_API_KEY",
  baseUrlPlaceholder: "https://llm-router.example.com",
  baseUrlHint:
    "Router origin only (scheme + host; no /v1). Ghost appends each provider's native subpath. Must resolve from the Ghost container.",
  apiKeyPlaceholder: "Paste the shared inbound router key",
  apiKeyHint:
    "Sent as Bearer / x-api-key. Reused as the fallback credential for any provider whose own key is empty, plus the TTS router.",
} as const;

const LLM_PROVIDER_CONFIG = [
  {
    apiKeyKey: "OPENAI_API_KEY",
    baseUrlKey: "OPENAI_BASE_URL",
    label: "OpenAI",
    blurb: "Use this for GPT-family models when your agents point at OpenAI.",
    baseUrlPlaceholder: "https://api.openai.com/v1",
    baseUrlHint:
      "Optional. OpenAI-compatible root (usually ends in /v1); Ghost appends /chat/completions. Leave blank to use the router or the public default.",
    docsHref: "https://platform.openai.com/api-keys",
    docsLabel: "Create a key in the OpenAI dashboard",
    theme: {
      card: "border-emerald-500/25 bg-gradient-to-br from-emerald-950/35 via-slate-950/50 to-slate-950 shadow-[0_0_32px_-8px_rgba(16,185,129,0.18)]",
      iconWrap: "bg-emerald-500/20 text-emerald-300 ring-1 ring-emerald-400/30",
      title: "text-emerald-100",
      badgeOn: "bg-emerald-500/20 text-emerald-200 ring-1 ring-emerald-400/25",
      badgeOff: "bg-slate-800/80 text-slate-500 ring-1 ring-slate-600/40",
      inputRing: "focus:border-emerald-400/60 focus:ring-emerald-500/30",
    },
  },
  {
    apiKeyKey: "ANTHROPIC_API_KEY",
    baseUrlKey: "ANTHROPIC_BASE_URL",
    label: "Anthropic",
    blurb: "Claude and other Anthropic models use this key.",
    baseUrlPlaceholder: "https://api.anthropic.com",
    baseUrlHint:
      "Optional. API origin or prefix; Ghost builds .../v1/messages. Leave blank to use the router or the public default.",
    docsHref: "https://console.anthropic.com/settings/keys",
    docsLabel: "Create a key in Anthropic Console",
    theme: {
      card: "border-amber-500/25 bg-gradient-to-br from-amber-950/30 via-slate-950/50 to-slate-950 shadow-[0_0_32px_-8px_rgba(245,158,11,0.15)]",
      iconWrap: "bg-amber-500/20 text-amber-200 ring-1 ring-amber-400/30",
      title: "text-amber-100",
      badgeOn: "bg-amber-500/20 text-amber-100 ring-1 ring-amber-400/25",
      badgeOff: "bg-slate-800/80 text-slate-500 ring-1 ring-slate-600/40",
      inputRing: "focus:border-amber-400/60 focus:ring-amber-500/30",
    },
  },
  {
    apiKeyKey: "GOOGLE_API_KEY",
    baseUrlKey: "GEMINI_BASE_URL",
    label: "Google Gemini",
    blurb: "Google AI Studio / Gemini API key for Gemini models.",
    baseUrlPlaceholder: "https://generativelanguage.googleapis.com",
    baseUrlHint:
      "Optional origin; Ghost appends /v1beta/models. Leave blank to use the router or the public default.",
    docsHref: "https://ai.google.dev/gemini-api/docs/api-key",
    docsLabel: "Get a Gemini API key (Google AI)",
    theme: {
      card: "border-sky-500/25 bg-gradient-to-br from-sky-950/35 via-violet-950/20 to-slate-950 shadow-[0_0_32px_-8px_rgba(56,189,248,0.18)]",
      iconWrap: "bg-sky-500/20 text-sky-200 ring-1 ring-sky-400/35",
      title: "text-sky-100",
      badgeOn: "bg-sky-500/20 text-sky-100 ring-1 ring-sky-400/25",
      badgeOff: "bg-slate-800/80 text-slate-500 ring-1 ring-slate-600/40",
      inputRing: "focus:border-sky-400/60 focus:ring-sky-500/30",
    },
  },
] as const;

const LLM_PROVIDER_ICONS = [Zap, Brain, Sparkles] as const;

// All global secret keys the LLM tab can write, in save order (router first).
const LLM_TAB_SAVE_KEYS = [
  LLM_ROUTER_CONFIG.baseUrlKey,
  LLM_ROUTER_CONFIG.apiKeyKey,
  ...LLM_PROVIDER_CONFIG.flatMap((c) => [c.apiKeyKey, c.baseUrlKey]),
] as const;

const MULTI_MODEL_TTS_CONFIG = [
  {
    key: "GIS_TTS_ROUTER_BASE_URL",
    label: "TTS router base URL",
    blurb:
      "LLM router origin only (scheme + host; optional port). Use https (not http). Typical dev ingress (must resolve from the Ghost container): https://llm-router.example.com - no /v1 suffix; Ghost appends paths. Trailing slash optional.",
    placeholder: "https://llm-router.example.com",
    password: false,
    docsHref: "" as const,
    docsLabel: "" as const,
    theme: {
      card: "border-teal-500/25 bg-gradient-to-br from-teal-950/35 via-slate-950/50 to-slate-950 shadow-[0_0_32px_-8px_rgba(45,212,191,0.16)]",
      iconWrap: "bg-teal-500/20 text-teal-200 ring-1 ring-teal-400/30",
      title: "text-teal-100",
      badgeOn: "bg-teal-500/20 text-teal-100 ring-1 ring-teal-400/25",
      badgeOff: "bg-slate-800/80 text-slate-500 ring-1 ring-slate-600/40",
      inputRing: "focus:border-teal-400/60 focus:ring-teal-500/30",
    },
  },
  {
    key: "GIS_TTS_ROUTER_API_KEY",
    label: "TTS router API key",
    blurb:
      "Inbound API key for the router (sent as Bearer). Same credential family as other router-backed tools.",
    placeholder: "Paste inbound API key",
    password: true,
    docsHref: "" as const,
    docsLabel: "" as const,
    theme: {
      card: "border-fuchsia-500/25 bg-gradient-to-br from-fuchsia-950/30 via-slate-950/50 to-slate-950 shadow-[0_0_32px_-8px_rgba(217,70,239,0.18)]",
      iconWrap: "bg-fuchsia-500/20 text-fuchsia-200 ring-1 ring-fuchsia-400/30",
      title: "text-fuchsia-100",
      badgeOn: "bg-fuchsia-500/20 text-fuchsia-100 ring-1 ring-fuchsia-400/25",
      badgeOff: "bg-slate-800/80 text-slate-500 ring-1 ring-slate-600/40",
      inputRing: "focus:border-fuchsia-400/60 focus:ring-fuchsia-500/30",
    },
  },
] as const;

const MULTI_MODEL_TTS_ICONS = [Route, KeyRound] as const;

const SLACK_CHANNEL_CONFIG = [
  {
    key: "SLACK_API_KEY",
    label: "Slack bot token",
    blurb: "Bot user OAuth token — used for posting and reading as the bot.",
    prefixHint: "xoxb-",
    docsHref: "https://api.slack.com/authentication/token-types#bot",
    docsLabel: "Slack — bot user OAuth tokens",
    theme: {
      card: "border-violet-500/25 bg-gradient-to-br from-violet-950/35 via-slate-950/50 to-slate-950 shadow-[0_0_32px_-8px_rgba(139,92,246,0.2)]",
      iconWrap: "bg-violet-500/20 text-violet-200 ring-1 ring-violet-400/30",
      title: "text-violet-100",
      badgeOn: "bg-violet-500/20 text-violet-100 ring-1 ring-violet-400/25",
      badgeOff: "bg-slate-800/80 text-slate-500 ring-1 ring-slate-600/40",
      inputRing: "focus:border-violet-400/60 focus:ring-violet-500/30",
    },
  },
  {
    key: "SLACK_BOT_APP_TOKEN",
    label: "Slack app token",
    blurb: "App-level token for Socket Mode (real-time connection).",
    prefixHint: "xapp-1-",
    docsHref: "https://api.slack.com/authentication/token-types#app",
    docsLabel: "Slack — app-level tokens",
    theme: {
      card: "border-indigo-500/25 bg-gradient-to-br from-indigo-950/35 via-fuchsia-950/15 to-slate-950 shadow-[0_0_32px_-8px_rgba(99,102,241,0.18)]",
      iconWrap: "bg-indigo-500/20 text-indigo-200 ring-1 ring-indigo-400/30",
      title: "text-indigo-100",
      badgeOn: "bg-indigo-500/20 text-indigo-100 ring-1 ring-indigo-400/25",
      badgeOff: "bg-slate-800/80 text-slate-500 ring-1 ring-slate-600/40",
      inputRing: "focus:border-indigo-400/60 focus:ring-indigo-500/30",
    },
  },
] as const;

const SLACK_CHANNEL_ICONS = [Bot, Radio] as const;

const CURSOR_DEVTOOLS_KEY = {
  key: "CURSOR_API_KEY",
  label: "Cursor API key",
  prefixHint: "crsr_",
  docsHref: "https://cursor.com/docs/settings/api-keys",
  docsLabel: "Cursor — API keys",
} as const;

const GITHUB_PAT_DOC = {
  href: "https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens",
  label: "GitHub — managing personal access tokens",
} as const;

/** Both names are written with the same value so tools that read either env var work. */
const GITHUB_PAT_MIRROR_KEYS = ["GITHUB_TOKEN", "GH_TOKEN"] as const;

function maskedFor(rows: DevtoolsSecretRow[], key: string): string | null {
  const r = rows.find((x) => x.scope === "global" && x.secret_key === key);
  return r ? r.masked_value : null;
}

function DocLink(props: { href: string; children: ReactNode }) {
  return (
    <a
      href={props.href}
      target="_blank"
      rel="noopener noreferrer"
      className={gits.linkCyan}
    >
      {props.children}
    </a>
  );
}

function formatTs(iso: string): string {
  try {
    return new Date(iso).toLocaleString();
  } catch {
    return iso;
  }
}

export default function ConfigPage() {
  const [tab, setTab] = useTabParam(CONFIG_TABS, "secrets");

  return (
    <div>
      <div className="mb-6">
        <h1 className={gits.pageTitle}>Config</h1>
        <p className={gits.pageSub}>
          Operational settings. Scoped devtools secrets require PostgreSQL and
          an admin API key on Ghost.
        </p>
      </div>
      <div className={gits.tabBar}>
        <button
          type="button"
          className={`${gits.tabBtn} ${tab === "llm" ? gits.tabActive : gits.tabIdle}`}
          onClick={() => setTab("llm")}
        >
          LLM Provider
        </button>
        <button
          type="button"
          className={`${gits.tabBtn} ${tab === "multimodel" ? gits.tabActive : gits.tabIdle}`}
          onClick={() => setTab("multimodel")}
        >
          Multi-model config
        </button>
        <button
          type="button"
          className={`${gits.tabBtn} ${tab === "channel" ? gits.tabActive : gits.tabIdle}`}
          onClick={() => setTab("channel")}
        >
          Channel
        </button>
        <button
          type="button"
          className={`${gits.tabBtn} ${tab === "devtools" ? gits.tabActive : gits.tabIdle}`}
          onClick={() => setTab("devtools")}
        >
          Devtools
        </button>
        <button
          type="button"
          className={`${gits.tabBtn} ${tab === "secrets" ? gits.tabActive : gits.tabIdle}`}
          onClick={() => setTab("secrets")}
        >
          Secrets
        </button>
        <button
          type="button"
          className={`${gits.tabBtn} ${tab === "repos" ? gits.tabActive : gits.tabIdle}`}
          onClick={() => setTab("repos")}
        >
          Repos
        </button>
      </div>
      {tab === "llm" ? <LlmProviderTab /> : null}
      {tab === "multimodel" ? <MultiModelConfigTab /> : null}
      {tab === "channel" ? <ChannelTab /> : null}
      {tab === "devtools" ? <DevtoolsTab /> : null}
      {tab === "secrets" ? <SecretsTab /> : null}
      {tab === "repos" ? (
        <ReposTab onGoToSecrets={() => setTab("secrets")} />
      ) : null}
    </div>
  );
}

function LlmProviderTab() {
  const [rows, setRows] = useState<DevtoolsSecretRow[]>([]);
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const routerConfigured = Boolean(
    maskedFor(rows, LLM_ROUTER_CONFIG.baseUrlKey) &&
    maskedFor(rows, LLM_ROUTER_CONFIG.apiKeyKey),
  );

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const sec = await listDevtoolsSecrets();
      setRows(sec);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const save = async () => {
    setError(null);
    setSaving(true);
    try {
      for (const key of LLM_TAB_SAVE_KEYS) {
        const v = (draft[key] ?? "").trim();
        if (v === "") continue;
        await upsertDevtoolsSecret({ scope: "global", key, value: v });
      }
      setDraft({});
      await load();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Save failed");
    } finally {
      setSaving(false);
    }
  };

  const routerBaseMasked = maskedFor(rows, LLM_ROUTER_CONFIG.baseUrlKey);
  const routerKeyMasked = maskedFor(rows, LLM_ROUTER_CONFIG.apiKeyKey);

  return (
    <div className="space-y-6">
      <div className="relative overflow-hidden rounded-2xl border border-cyan-500/25 bg-gradient-to-br from-cyan-950/50 via-slate-950/80 to-violet-950/40 p-6 shadow-[0_0_40px_-12px_rgba(34,211,238,0.2)]">
        <div className="pointer-events-none absolute -right-16 -top-16 h-48 w-48 rounded-full bg-cyan-500/10 blur-3xl" />
        <div className="pointer-events-none absolute -bottom-12 -left-12 h-40 w-40 rounded-full bg-fuchsia-500/10 blur-3xl" />
        <div className="relative">
          <div className="flex flex-wrap items-center gap-2">
            <span className="inline-flex items-center gap-1.5 rounded-full bg-cyan-500/15 px-3 py-1 text-xs font-medium text-cyan-200 ring-1 ring-cyan-400/30">
              <KeyRound className="h-3.5 w-3.5" aria-hidden />
              LLM credentials
            </span>
          </div>
          <h2 className="mt-3 text-xl font-semibold tracking-tight text-slate-50">
            Connect the models your agents use
          </h2>
          <p className="mt-2 max-w-2xl text-sm leading-relaxed text-slate-300/90">
            Configure a single llm-router endpoint and key to power every
            provider and TTS, or set individual provider keys and base URLs
            below. Individual settings always take priority over the router.
          </p>
          <ul className="mt-4 grid gap-2 sm:grid-cols-2">
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <CheckCircle2
                className="mt-0.5 h-4 w-4 shrink-0 text-emerald-400/90"
                aria-hidden
              />
              <span>
                Optional: only fill in providers your{" "}
                <span className="font-mono text-cyan-200/90">config.md</span>{" "}
                actually calls.
              </span>
            </li>
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <CheckCircle2
                className="mt-0.5 h-4 w-4 shrink-0 text-sky-400/90"
                aria-hidden
              />
              <span>
                Saved as global secrets; picked up on the next request with no
                Ghost restart.
              </span>
            </li>
          </ul>
        </div>
      </div>

      {error ? <div className={gits.configErrBanner}>{error}</div> : null}

      <div className={`${gits.card} overflow-hidden p-0`}>
        <div className="flex flex-col gap-4 border-b border-fuchsia-500/20 bg-gradient-to-r from-slate-950/90 via-fuchsia-950/25 to-slate-950/90 px-5 py-4 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <span className={gits.hudLabel}>llm-router</span>
            <p className="mt-1 text-sm text-slate-400">
              One endpoint + key for OpenAI, Anthropic, Gemini, and TTS. Leave
              provider fields below empty to use this router automatically.
            </p>
          </div>
          <button
            type="button"
            className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/35 bg-slate-950/60 px-3 py-2 text-sm text-cyan-100 shadow-sm transition hover:border-cyan-400/55 hover:bg-cyan-950/40 disabled:opacity-50"
            onClick={() => void load()}
            disabled={loading || saving}
          >
            <RefreshCw
              className={`h-4 w-4 ${loading ? "animate-spin" : ""}`}
              aria-hidden
            />
            Refresh
          </button>
        </div>

        <div className="space-y-4 p-5">
          <div className="rounded-xl border border-fuchsia-500/25 bg-gradient-to-br from-fuchsia-950/35 via-slate-950/50 to-slate-950 p-4 shadow-[0_0_32px_-8px_rgba(217,70,239,0.18)]">
            <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
              <div
                className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl bg-fuchsia-500/20 text-fuchsia-200 ring-1 ring-fuchsia-400/30"
                aria-hidden
              >
                <Route className="h-5 w-5" strokeWidth={1.75} />
              </div>
              <div className="min-w-0 flex-1 space-y-4">
                <div>
                  <div className="flex flex-wrap items-center gap-2 gap-y-1">
                    <span className="text-base font-semibold text-fuchsia-100">
                      Router connection
                    </span>
                    <span
                      className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                        routerBaseMasked && routerKeyMasked
                          ? "bg-fuchsia-500/20 text-fuchsia-100 ring-1 ring-fuchsia-400/25"
                          : "bg-slate-800/80 text-slate-500 ring-1 ring-slate-600/40"
                      }`}
                    >
                      {routerBaseMasked && routerKeyMasked
                        ? "Configured"
                        : "Not configured"}
                    </span>
                  </div>
                  <p className="mt-1 text-sm text-slate-400">
                    {LLM_ROUTER_CONFIG.baseUrlHint}
                  </p>
                </div>

                <div>
                  <label className="block text-xs font-medium text-slate-400">
                    Endpoint URL
                    <span className="ml-2 font-mono text-[10px] text-slate-500">
                      {LLM_ROUTER_CONFIG.baseUrlKey}
                    </span>
                  </label>
                  {routerBaseMasked ? (
                    <p className="mt-1 text-xs text-slate-500">
                      Stored:{" "}
                      <span className="font-mono text-slate-300">
                        {routerBaseMasked}
                      </span>
                    </p>
                  ) : null}
                  <input
                    className={`${gits.input} mt-2 w-full max-w-xl font-mono text-sm ring-0 transition focus:border-fuchsia-400/60 focus:ring-fuchsia-500/30`}
                    type="text"
                    autoComplete="off"
                    placeholder={
                      routerBaseMasked
                        ? "Paste a new URL to replace"
                        : LLM_ROUTER_CONFIG.baseUrlPlaceholder
                    }
                    value={draft[LLM_ROUTER_CONFIG.baseUrlKey] ?? ""}
                    onChange={(e) =>
                      setDraft((d) => ({
                        ...d,
                        [LLM_ROUTER_CONFIG.baseUrlKey]: e.target.value,
                      }))
                    }
                  />
                </div>

                <div>
                  <label className="block text-xs font-medium text-slate-400">
                    API key
                    <span className="ml-2 font-mono text-[10px] text-slate-500">
                      {LLM_ROUTER_CONFIG.apiKeyKey}
                    </span>
                  </label>
                  <p className="mt-1 text-xs text-slate-500">
                    {LLM_ROUTER_CONFIG.apiKeyHint}
                  </p>
                  {routerKeyMasked ? (
                    <p className="mt-1 text-xs text-slate-500">
                      Stored:{" "}
                      <span className="font-mono text-slate-300">
                        {routerKeyMasked}
                      </span>
                    </p>
                  ) : null}
                  <input
                    className={`${gits.input} mt-2 w-full max-w-xl font-mono text-sm ring-0 transition focus:border-fuchsia-400/60 focus:ring-fuchsia-500/30`}
                    type="password"
                    autoComplete="off"
                    placeholder={
                      routerKeyMasked
                        ? "Paste a new key to replace"
                        : LLM_ROUTER_CONFIG.apiKeyPlaceholder
                    }
                    value={draft[LLM_ROUTER_CONFIG.apiKeyKey] ?? ""}
                    onChange={(e) =>
                      setDraft((d) => ({
                        ...d,
                        [LLM_ROUTER_CONFIG.apiKeyKey]: e.target.value,
                      }))
                    }
                  />
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>

      <div className={`${gits.card} overflow-hidden p-0`}>
        <div className="border-b border-cyan-500/20 bg-gradient-to-r from-slate-950/90 via-cyan-950/25 to-slate-950/90 px-5 py-4">
          <span className={gits.hudLabel}>Provider settings</span>
          <p className="mt-1 text-sm text-slate-400">
            Each card holds the API key and optional base URL for one provider.
            When a field is empty and the router above is configured, Ghost
            derives it from llm-router.
          </p>
        </div>

        <div className="space-y-4 p-5">
          {LLM_PROVIDER_CONFIG.map((cfg, i) => {
            const {
              apiKeyKey,
              baseUrlKey,
              label,
              blurb,
              baseUrlPlaceholder,
              baseUrlHint,
              docsHref,
              docsLabel,
              theme,
            } = cfg;
            const keyMasked = maskedFor(rows, apiKeyKey);
            const baseMasked = maskedFor(rows, baseUrlKey);
            const Icon = LLM_PROVIDER_ICONS[i]!;
            const fallsBackToRouter =
              routerConfigured && !keyMasked && !baseMasked;
            return (
              <div
                key={apiKeyKey}
                className={`rounded-xl border p-4 transition hover:brightness-[1.03] ${theme.card}`}
              >
                <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
                  <div
                    className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-xl ${theme.iconWrap}`}
                    aria-hidden
                  >
                    <Icon className="h-5 w-5" strokeWidth={1.75} />
                  </div>
                  <div className="min-w-0 flex-1 space-y-4">
                    <div>
                      <div className="flex flex-wrap items-center gap-2 gap-y-1">
                        <span
                          className={`text-base font-semibold ${theme.title}`}
                        >
                          {label}
                        </span>
                        <span
                          className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                            keyMasked ? theme.badgeOn : theme.badgeOff
                          }`}
                        >
                          {keyMasked ? "Key on file" : "No key"}
                        </span>
                        {baseMasked ? (
                          <span
                            className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${theme.badgeOn}`}
                          >
                            Custom base URL
                          </span>
                        ) : null}
                      </div>
                      <p className="mt-1 text-sm text-slate-400">{blurb}</p>
                      {fallsBackToRouter ? (
                        <p className="mt-2 text-xs text-fuchsia-300/90">
                          Falls back to llm-router for key and endpoint.
                        </p>
                      ) : null}
                      <p className="mt-1 text-xs text-slate-500">
                        <span className="text-slate-500">Get a key: </span>
                        <DocLink href={docsHref}>{docsLabel}</DocLink>
                      </p>
                    </div>

                    <div>
                      <label className="block text-xs font-medium text-slate-400">
                        API key
                        <span className="ml-2 font-mono text-[10px] text-slate-500">
                          {apiKeyKey}
                        </span>
                      </label>
                      {keyMasked ? (
                        <p className="mt-1 text-xs text-slate-500">
                          Stored:{" "}
                          <span className="font-mono text-slate-300">
                            {keyMasked}
                          </span>
                        </p>
                      ) : null}
                      <input
                        className={`${gits.input} mt-2 w-full max-w-xl font-mono text-sm ring-0 transition ${theme.inputRing}`}
                        type="password"
                        autoComplete="off"
                        placeholder={
                          keyMasked
                            ? "Paste a new key to replace"
                            : "Paste your API key here"
                        }
                        value={draft[apiKeyKey] ?? ""}
                        onChange={(e) =>
                          setDraft((d) => ({
                            ...d,
                            [apiKeyKey]: e.target.value,
                          }))
                        }
                      />
                    </div>

                    <div>
                      <label className="block text-xs font-medium text-slate-400">
                        Base URL
                        <span className="ml-2 font-mono text-[10px] text-slate-500">
                          {baseUrlKey}
                        </span>
                      </label>
                      <p className="mt-1 text-xs text-slate-500">
                        {baseUrlHint}
                      </p>
                      {baseMasked ? (
                        <p className="mt-1 text-xs text-slate-500">
                          Stored:{" "}
                          <span className="font-mono text-slate-300">
                            {baseMasked}
                          </span>
                        </p>
                      ) : null}
                      <input
                        className={`${gits.input} mt-2 w-full max-w-xl font-mono text-sm ring-0 transition ${theme.inputRing}`}
                        type="text"
                        autoComplete="off"
                        placeholder={
                          baseMasked
                            ? "Paste a new URL to replace"
                            : baseUrlPlaceholder
                        }
                        value={draft[baseUrlKey] ?? ""}
                        onChange={(e) =>
                          setDraft((d) => ({
                            ...d,
                            [baseUrlKey]: e.target.value,
                          }))
                        }
                      />
                    </div>
                  </div>
                </div>
              </div>
            );
          })}
        </div>

        <div className="border-t border-cyan-500/15 bg-slate-950/50 px-5 py-4">
          <button
            type="button"
            className="inline-flex items-center gap-2 rounded-lg border border-cyan-400/40 bg-gradient-to-r from-cyan-600/25 to-cyan-500/20 px-5 py-2.5 text-sm font-semibold text-cyan-50 shadow-[0_0_24px_-6px_rgba(34,211,238,0.45)] transition hover:border-cyan-300/50 hover:from-cyan-500/30 hover:to-cyan-400/25 disabled:opacity-50"
            onClick={() => void save()}
            disabled={loading || saving}
          >
            {saving ? (
              <>
                <Loader2 className="h-4 w-4 animate-spin" aria-hidden />
                Saving…
              </>
            ) : (
              <>
                <Sparkles className="h-4 w-4 text-cyan-200" aria-hidden />
                Save settings
              </>
            )}
          </button>
          <p className="mt-2 text-xs text-slate-500">
            Only non-empty fields are written; existing values stay until you
            replace them.
          </p>
        </div>
      </div>
    </div>
  );
}

function MultiModelConfigTab() {
  const [rows, setRows] = useState<DevtoolsSecretRow[]>([]);
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const sec = await listDevtoolsSecrets();
      setRows(sec);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const save = async () => {
    setError(null);
    setSaving(true);
    try {
      for (const { key } of MULTI_MODEL_TTS_CONFIG) {
        const v = (draft[key] ?? "").trim();
        if (v === "") continue;
        await upsertDevtoolsSecret({ scope: "global", key, value: v });
      }
      setDraft({});
      await load();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Save failed");
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="space-y-6">
      <div className="relative overflow-hidden rounded-2xl border border-teal-500/25 bg-gradient-to-br from-teal-950/45 via-slate-950/80 to-fuchsia-950/35 p-6 shadow-[0_0_40px_-12px_rgba(45,212,191,0.18)]">
        <div className="pointer-events-none absolute -right-16 -top-16 h-48 w-48 rounded-full bg-teal-500/10 blur-3xl" />
        <div className="pointer-events-none absolute -bottom-12 -left-12 h-40 w-40 rounded-full bg-fuchsia-500/10 blur-3xl" />
        <div className="relative">
          <div className="flex flex-wrap items-center gap-2">
            <span className="inline-flex items-center gap-1.5 rounded-full bg-teal-500/15 px-3 py-1 text-xs font-medium text-teal-200 ring-1 ring-teal-400/30">
              <Layers className="h-3.5 w-3.5" aria-hidden />
              Multi-model router
            </span>
          </div>
          <h2 className="mt-3 text-xl font-semibold tracking-tight text-slate-50">
            TTS router (dashboard voice output)
          </h2>
          <p className="mt-2 max-w-2xl text-sm leading-relaxed text-slate-300/90">
            Configure the LLM router endpoint used when the chat panel
            synthesizes assistant replies. When these fields are empty and
            llm-router is set on the LLM Provider tab, Ghost uses that
            router for TTS and STT automatically. Values here override the
            shared router.
          </p>
          <ul className="mt-4 grid gap-2 sm:grid-cols-2">
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <CheckCircle2
                className="mt-0.5 h-4 w-4 shrink-0 text-teal-400/90"
                aria-hidden
              />
              <span>
                Base URL is only the origin (e.g.{" "}
                <span className="font-mono text-teal-200/90">
                  https://router.example
                </span>
                ).
              </span>
            </li>
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <CheckCircle2
                className="mt-0.5 h-4 w-4 shrink-0 text-fuchsia-400/90"
                aria-hidden
              />
              <span>
                Optional if{" "}
                <span className="font-mono text-fuchsia-200/90">
                  LLM_ROUTER_*
                </span>{" "}
                is configured on the LLM Provider tab.
              </span>
            </li>
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <CheckCircle2
                className="mt-0.5 h-4 w-4 shrink-0 text-indigo-400/90"
                aria-hidden
              />
              <span>
                Requires PostgreSQL secrets + GIS admin API key (same as other
                config tabs).
              </span>
            </li>
          </ul>
        </div>
      </div>

      {error ? <div className={gits.configErrBanner}>{error}</div> : null}

      <div className={`${gits.card} overflow-hidden p-0`}>
        <div className="flex flex-col gap-4 border-b border-teal-500/20 bg-gradient-to-r from-slate-950/90 via-teal-950/20 to-slate-950/90 px-5 py-4 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <span className={gits.hudLabel}>Router connection</span>
            <p className="mt-1 text-sm text-slate-400">
              Optional overrides for TTS/STT. Leave blank to inherit from
              llm-router on the LLM Provider tab.
            </p>
          </div>
          <button
            type="button"
            className="inline-flex items-center gap-2 rounded-lg border border-teal-500/35 bg-slate-950/60 px-3 py-2 text-sm text-teal-100 shadow-sm transition hover:border-teal-400/55 hover:bg-teal-950/35 disabled:opacity-50"
            onClick={() => void load()}
            disabled={loading || saving}
          >
            <RefreshCw
              className={`h-4 w-4 ${loading ? "animate-spin" : ""}`}
              aria-hidden
            />
            Refresh
          </button>
        </div>

        <div className="space-y-4 p-5">
          {MULTI_MODEL_TTS_CONFIG.map((cfg, i) => {
            const {
              key,
              label,
              blurb,
              placeholder,
              password,
              docsHref,
              docsLabel,
              theme,
            } = cfg;
            const masked = maskedFor(rows, key);
            const Icon = MULTI_MODEL_TTS_ICONS[i]!;
            return (
              <label
                key={key}
                className={`block rounded-xl border p-4 transition hover:brightness-[1.03] ${theme.card}`}
              >
                <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
                  <div
                    className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-xl ${theme.iconWrap}`}
                    aria-hidden
                  >
                    <Icon className="h-5 w-5" strokeWidth={1.75} />
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2 gap-y-1">
                      <span
                        className={`text-base font-semibold ${theme.title}`}
                      >
                        {label}
                      </span>
                      <span
                        className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                          masked ? theme.badgeOn : theme.badgeOff
                        }`}
                      >
                        {masked ? "Value on file" : "Not configured"}
                      </span>
                    </div>
                    <p className="mt-1 text-sm text-slate-400">{blurb}</p>
                    <div className="mt-2 font-mono text-[10px] leading-relaxed text-slate-500">
                      {key}
                    </div>
                    {docsHref ? (
                      <p className="mt-1 text-xs text-slate-500">
                        <span className="text-slate-500">Reference: </span>
                        <DocLink href={docsHref}>{docsLabel}</DocLink>
                      </p>
                    ) : null}
                    {masked ? (
                      <p className="mt-2 text-xs text-slate-500">
                        Stored value:{" "}
                        <span className="font-mono text-slate-300">
                          {masked}
                        </span>
                      </p>
                    ) : null}
                    <input
                      className={`${gits.input} mt-3 w-full max-w-xl font-mono text-sm ring-0 transition ${theme.inputRing}`}
                      type={password ? "password" : "text"}
                      autoComplete="off"
                      placeholder={
                        masked
                          ? `Replace stored value (${placeholder})`
                          : placeholder
                      }
                      value={draft[key] ?? ""}
                      onChange={(e) =>
                        setDraft((d) => ({ ...d, [key]: e.target.value }))
                      }
                    />
                  </div>
                </div>
              </label>
            );
          })}
        </div>

        <div className="border-t border-teal-500/15 bg-slate-950/50 px-5 py-4">
          <button
            type="button"
            className="inline-flex items-center gap-2 rounded-lg border border-teal-400/40 bg-gradient-to-r from-teal-600/25 to-teal-500/20 px-5 py-2.5 text-sm font-semibold text-teal-50 shadow-[0_0_24px_-6px_rgba(45,212,191,0.4)] transition hover:border-teal-300/50 hover:from-teal-500/30 hover:to-teal-400/25 disabled:opacity-50"
            onClick={() => void save()}
            disabled={loading || saving}
          >
            {saving ? (
              <>
                <Loader2 className="h-4 w-4 animate-spin" aria-hidden />
                Saving…
              </>
            ) : (
              <>
                <Sparkles className="h-4 w-4 text-teal-200" aria-hidden />
                Save router settings
              </>
            )}
          </button>
          <p className="mt-2 text-xs text-slate-500">
            Only non-empty fields are written. Clearing requires removing the
            row from the Secrets tab or rotating via replace.
          </p>
        </div>
      </div>
    </div>
  );
}

function ChannelTab() {
  const [rows, setRows] = useState<DevtoolsSecretRow[]>([]);
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const sec = await listDevtoolsSecrets();
      setRows(sec);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const save = async () => {
    setError(null);
    setSaving(true);
    try {
      for (const { key } of SLACK_CHANNEL_CONFIG) {
        const v = (draft[key] ?? "").trim();
        if (v === "") continue;
        await upsertDevtoolsSecret({ scope: "global", key, value: v });
      }
      setDraft({});
      await load();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Save failed");
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="space-y-6">
      <div className="relative overflow-hidden rounded-2xl border border-violet-500/25 bg-gradient-to-br from-violet-950/45 via-slate-950/80 to-indigo-950/40 p-6 shadow-[0_0_40px_-12px_rgba(139,92,246,0.22)]">
        <div className="pointer-events-none absolute -right-20 -top-20 h-52 w-52 rounded-full bg-violet-500/10 blur-3xl" />
        <div className="pointer-events-none absolute bottom-0 left-0 h-36 w-36 rounded-full bg-indigo-500/10 blur-3xl" />
        <div className="relative">
          <span className="inline-flex items-center gap-1.5 rounded-full bg-violet-500/15 px-3 py-1 text-xs font-medium text-violet-200 ring-1 ring-violet-400/30">
            <MessageSquare className="h-3.5 w-3.5" aria-hidden />
            Slack channel
          </span>
          <h2 className="mt-3 text-xl font-semibold tracking-tight text-slate-50">
            Wire Ghost to your Slack workspace
          </h2>
          <p className="mt-2 max-w-2xl text-sm leading-relaxed text-slate-300/90">
            Optional. Without these tokens, Slack stays disconnected—dashboard
            chat and other channels still work.
          </p>
          <ul className="mt-4 grid gap-2 sm:grid-cols-2">
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <CheckCircle2
                className="mt-0.5 h-4 w-4 shrink-0 text-violet-400/90"
                aria-hidden
              />
              <span>Tokens are saved as global secrets in the database.</span>
            </li>
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <CheckCircle2
                className="mt-0.5 h-4 w-4 shrink-0 text-indigo-400/90"
                aria-hidden
              />
              <span>
                After changing tokens,{" "}
                <strong className="font-medium text-slate-200">
                  restart Ghost
                </strong>{" "}
                so Socket Mode reconnects.
              </span>
            </li>
          </ul>
        </div>
      </div>

      {error ? <div className={gits.configErrBanner}>{error}</div> : null}

      <div className={`${gits.card} overflow-hidden p-0`}>
        <div className="flex flex-col gap-4 border-b border-violet-500/20 bg-gradient-to-r from-slate-950/90 via-violet-950/20 to-slate-950/90 px-5 py-4 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <span className={gits.hudLabel}>Workspace tokens</span>
            <p className="mt-1 text-sm text-slate-400">
              Bot OAuth token + app token for Socket Mode.
            </p>
          </div>
          <button
            type="button"
            className="inline-flex items-center gap-2 rounded-lg border border-violet-500/35 bg-slate-950/60 px-3 py-2 text-sm text-violet-100 shadow-sm transition hover:border-violet-400/55 hover:bg-violet-950/35 disabled:opacity-50"
            onClick={() => void load()}
            disabled={loading || saving}
          >
            <RefreshCw
              className={`h-4 w-4 ${loading ? "animate-spin" : ""}`}
              aria-hidden
            />
            Refresh
          </button>
        </div>

        <div className="space-y-4 p-5">
          {SLACK_CHANNEL_CONFIG.map((cfg, i) => {
            const {
              key,
              label,
              blurb,
              prefixHint,
              docsHref,
              docsLabel,
              theme,
            } = cfg;
            const masked = maskedFor(rows, key);
            const Icon = SLACK_CHANNEL_ICONS[i]!;
            return (
              <label
                key={key}
                className={`block rounded-xl border p-4 transition hover:brightness-[1.03] ${theme.card}`}
              >
                <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
                  <div
                    className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-xl ${theme.iconWrap}`}
                    aria-hidden
                  >
                    <Icon className="h-5 w-5" strokeWidth={1.75} />
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2 gap-y-1">
                      <span
                        className={`text-base font-semibold ${theme.title}`}
                      >
                        {label}
                      </span>
                      <span
                        className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                          masked ? theme.badgeOn : theme.badgeOff
                        }`}
                      >
                        {masked ? "Token on file" : "Not configured"}
                      </span>
                    </div>
                    <p className="mt-1 text-sm text-slate-400">{blurb}</p>
                    <div className="mt-2 font-mono text-[10px] text-slate-500">
                      {key}
                    </div>
                    <p className="mt-1 text-xs text-slate-500">
                      Where to get:{" "}
                      <DocLink href={docsHref}>{docsLabel}</DocLink>
                    </p>
                    <p className="mt-1 text-xs text-slate-500">
                      Usually starts with{" "}
                      <span className="font-mono text-slate-400">
                        {prefixHint}
                      </span>
                      …
                    </p>
                    {masked ? (
                      <p className="mt-2 text-xs text-slate-500">
                        Stored:{" "}
                        <span className="font-mono text-slate-300">
                          {masked}
                        </span>
                      </p>
                    ) : null}
                    <input
                      className={`${gits.input} mt-3 w-full max-w-xl font-mono text-sm ring-0 transition ${theme.inputRing}`}
                      type="password"
                      autoComplete="off"
                      placeholder={
                        masked ? "Paste a new token to replace" : "Paste token"
                      }
                      value={draft[key] ?? ""}
                      onChange={(e) =>
                        setDraft((d) => ({ ...d, [key]: e.target.value }))
                      }
                    />
                  </div>
                </div>
              </label>
            );
          })}
        </div>

        <div className="border-t border-violet-500/15 bg-slate-950/50 px-5 py-4">
          <button
            type="button"
            className="inline-flex items-center gap-2 rounded-lg border border-violet-400/40 bg-gradient-to-r from-violet-600/25 to-indigo-600/20 px-5 py-2.5 text-sm font-semibold text-violet-50 shadow-[0_0_24px_-6px_rgba(139,92,246,0.4)] transition hover:border-violet-300/50 disabled:opacity-50"
            onClick={() => void save()}
            disabled={loading || saving}
          >
            {saving ? (
              <>
                <Loader2 className="h-4 w-4 animate-spin" aria-hidden />
                Saving…
              </>
            ) : (
              <>
                <MessageSquare
                  className="h-4 w-4 text-violet-200"
                  aria-hidden
                />
                Save tokens
              </>
            )}
          </button>
          <p className="mt-2 text-xs text-slate-500">
            Only non-empty fields are written.
          </p>
        </div>
      </div>
    </div>
  );
}

function DevtoolsTab() {
  const [rows, setRows] = useState<DevtoolsSecretRow[]>([]);
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [githubPatDraft, setGithubPatDraft] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const sec = await listDevtoolsSecrets();
      setRows(sec);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const save = async () => {
    setError(null);
    setSaving(true);
    try {
      const cursorVal = (draft[CURSOR_DEVTOOLS_KEY.key] ?? "").trim();
      if (cursorVal !== "") {
        await upsertDevtoolsSecret({
          scope: "global",
          key: CURSOR_DEVTOOLS_KEY.key,
          value: cursorVal,
        });
      }
      const pat = githubPatDraft.trim();
      if (pat !== "") {
        for (const key of GITHUB_PAT_MIRROR_KEYS) {
          await upsertDevtoolsSecret({ scope: "global", key, value: pat });
        }
      }
      setDraft({});
      setGithubPatDraft("");
      await load();
    } catch (e) {
      setError(e instanceof Error ? e.message : "Save failed");
    } finally {
      setSaving(false);
    }
  };

  const cursorMasked = maskedFor(rows, CURSOR_DEVTOOLS_KEY.key);
  const githubMasked =
    maskedFor(rows, "GITHUB_TOKEN") ?? maskedFor(rows, "GH_TOKEN");

  const ghTheme = {
    card: "border-emerald-500/25 bg-gradient-to-br from-emerald-950/35 via-slate-950/50 to-slate-950 shadow-[0_0_32px_-8px_rgba(16,185,129,0.18)]",
    iconWrap: "bg-emerald-500/20 text-emerald-300 ring-1 ring-emerald-400/30",
    title: "text-emerald-100",
    badgeOn: "bg-emerald-500/20 text-emerald-200 ring-1 ring-emerald-400/25",
    badgeOff: "bg-slate-800/80 text-slate-500 ring-1 ring-slate-600/40",
    inputRing: "focus:border-emerald-400/60 focus:ring-emerald-500/30",
  };
  const cursorTheme = {
    card: "border-fuchsia-500/25 bg-gradient-to-br from-fuchsia-950/30 via-slate-950/50 to-slate-950 shadow-[0_0_32px_-8px_rgba(217,70,239,0.15)]",
    iconWrap: "bg-fuchsia-500/20 text-fuchsia-200 ring-1 ring-fuchsia-400/30",
    title: "text-fuchsia-100",
    badgeOn: "bg-fuchsia-500/20 text-fuchsia-100 ring-1 ring-fuchsia-400/25",
    badgeOff: "bg-slate-800/80 text-slate-500 ring-1 ring-slate-600/40",
    inputRing: "focus:border-fuchsia-400/60 focus:ring-fuchsia-500/30",
  };

  return (
    <div className="space-y-6">
      <div className="relative overflow-hidden rounded-2xl border border-fuchsia-500/20 bg-gradient-to-br from-fuchsia-950/35 via-slate-950/80 to-cyan-950/25 p-6 shadow-[0_0_40px_-12px_rgba(217,70,239,0.18)]">
        <div className="pointer-events-none absolute -right-16 top-0 h-44 w-44 rounded-full bg-fuchsia-500/10 blur-3xl" />
        <div className="pointer-events-none absolute -bottom-8 -left-8 h-40 w-40 rounded-full bg-cyan-500/10 blur-3xl" />
        <div className="relative">
          <span className="inline-flex items-center gap-1.5 rounded-full bg-fuchsia-500/15 px-3 py-1 text-xs font-medium text-fuchsia-200 ring-1 ring-fuchsia-400/30">
            <Wrench className="h-3.5 w-3.5" aria-hidden />
            Devtools integrations
          </span>
          <h2 className="mt-3 text-xl font-semibold tracking-tight text-slate-50">
            Git + Cursor for agents and tools
          </h2>
          <p className="mt-2 max-w-2xl text-sm leading-relaxed text-slate-300/90">
            Optional global secrets—same overlay rules as LLM keys. Use a GitHub
            PAT for HTTPS git; add Cursor Cloud when you use Cursor-backed
            workflows.
          </p>
        </div>
      </div>

      {error ? <div className={gits.configErrBanner}>{error}</div> : null}

      <div className={`${gits.card} overflow-hidden p-0`}>
        <div className="flex flex-col gap-4 border-b border-fuchsia-500/20 bg-gradient-to-r from-slate-950/90 via-fuchsia-950/15 to-slate-950/90 px-5 py-4 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <span className={gits.hudLabel}>Integrations</span>
            <p className="mt-1 text-sm text-slate-400">
              GitHub PAT (mirrored) and Cursor API key.
            </p>
          </div>
          <button
            type="button"
            className="inline-flex items-center gap-2 rounded-lg border border-fuchsia-500/35 bg-slate-950/60 px-3 py-2 text-sm text-fuchsia-100 shadow-sm transition hover:border-fuchsia-400/50 hover:bg-fuchsia-950/30 disabled:opacity-50"
            onClick={() => void load()}
            disabled={loading || saving}
          >
            <RefreshCw
              className={`h-4 w-4 ${loading ? "animate-spin" : ""}`}
              aria-hidden
            />
            Refresh
          </button>
        </div>

        <div className="space-y-4 p-5">
          <section>
            <label
              className={`block rounded-xl border p-4 transition hover:brightness-[1.03] ${ghTheme.card}`}
            >
              <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
                <div
                  className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-xl ${ghTheme.iconWrap}`}
                  aria-hidden
                >
                  <GitBranch className="h-5 w-5" strokeWidth={1.75} />
                </div>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2 gap-y-1">
                    <span
                      className={`text-base font-semibold ${ghTheme.title}`}
                    >
                      GitHub personal access token
                    </span>
                    <span
                      className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                        githubMasked ? ghTheme.badgeOn : ghTheme.badgeOff
                      }`}
                    >
                      {githubMasked ? "Token on file" : "Not configured"}
                    </span>
                  </div>
                  <p className="mt-1 text-sm text-slate-400">
                    Authenticates git over HTTPS and GitHub API calls. One paste
                    is stored as both{" "}
                    <span className="font-mono text-slate-500">
                      GITHUB_TOKEN
                    </span>{" "}
                    and{" "}
                    <span className="font-mono text-slate-500">GH_TOKEN</span>.
                  </p>
                  <p className="mt-2 text-xs leading-relaxed text-slate-500">
                    Classic PATs often{" "}
                    <span className="font-mono text-slate-400">ghp_</span>;
                    fine-grained{" "}
                    <span className="font-mono text-slate-400">
                      github_pat_
                    </span>
                    .{" "}
                    <DocLink href={GITHUB_PAT_DOC.href}>
                      {GITHUB_PAT_DOC.label}
                    </DocLink>
                  </p>
                  {githubMasked ? (
                    <p className="mt-2 text-xs text-slate-500">
                      Stored:{" "}
                      <span className="font-mono text-slate-300">
                        {githubMasked}
                      </span>
                    </p>
                  ) : null}
                  <input
                    className={`${gits.input} mt-3 w-full max-w-xl font-mono text-sm ring-0 transition ${ghTheme.inputRing}`}
                    type="password"
                    autoComplete="off"
                    placeholder={
                      githubMasked ? "Paste a new PAT to replace" : "Paste PAT"
                    }
                    value={githubPatDraft}
                    onChange={(e) => setGithubPatDraft(e.target.value)}
                  />
                </div>
              </div>
            </label>
          </section>

          <section>
            <label
              className={`block rounded-xl border p-4 transition hover:brightness-[1.03] ${cursorTheme.card}`}
            >
              <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
                <div
                  className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-xl ${cursorTheme.iconWrap}`}
                  aria-hidden
                >
                  <Cpu className="h-5 w-5" strokeWidth={1.75} />
                </div>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2 gap-y-1">
                    <span
                      className={`text-base font-semibold ${cursorTheme.title}`}
                    >
                      {CURSOR_DEVTOOLS_KEY.label}
                    </span>
                    <span
                      className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                        cursorMasked
                          ? cursorTheme.badgeOn
                          : cursorTheme.badgeOff
                      }`}
                    >
                      {cursorMasked ? "Key on file" : "Not configured"}
                    </span>
                  </div>
                  <div className="mt-2 font-mono text-[10px] text-slate-500">
                    {CURSOR_DEVTOOLS_KEY.key}
                  </div>
                  <p className="mt-1 text-xs text-slate-500">
                    Where to get:{" "}
                    <DocLink href={CURSOR_DEVTOOLS_KEY.docsHref}>
                      {CURSOR_DEVTOOLS_KEY.docsLabel}
                    </DocLink>
                  </p>
                  <p className="mt-1 text-xs text-slate-500">
                    Often starts with{" "}
                    <span className="font-mono text-slate-400">
                      {CURSOR_DEVTOOLS_KEY.prefixHint}
                    </span>
                    …
                  </p>
                  {cursorMasked ? (
                    <p className="mt-2 text-xs text-slate-500">
                      Stored:{" "}
                      <span className="font-mono text-slate-300">
                        {cursorMasked}
                      </span>
                    </p>
                  ) : null}
                  <input
                    className={`${gits.input} mt-3 w-full max-w-xl font-mono text-sm ring-0 transition ${cursorTheme.inputRing}`}
                    type="password"
                    autoComplete="off"
                    placeholder={
                      cursorMasked
                        ? "Paste a new key to replace"
                        : "Paste API key"
                    }
                    value={draft[CURSOR_DEVTOOLS_KEY.key] ?? ""}
                    onChange={(e) =>
                      setDraft((d) => ({
                        ...d,
                        [CURSOR_DEVTOOLS_KEY.key]: e.target.value,
                      }))
                    }
                  />
                </div>
              </div>
            </label>
          </section>
        </div>

        <div className="border-t border-fuchsia-500/15 bg-slate-950/50 px-5 py-4">
          <button
            type="button"
            className="inline-flex items-center gap-2 rounded-lg border border-fuchsia-400/40 bg-gradient-to-r from-fuchsia-600/25 to-cyan-600/15 px-5 py-2.5 text-sm font-semibold text-fuchsia-50 shadow-[0_0_24px_-6px_rgba(217,70,239,0.4)] transition hover:border-fuchsia-300/50 disabled:opacity-50"
            onClick={() => void save()}
            disabled={loading || saving}
          >
            {saving ? (
              <>
                <Loader2 className="h-4 w-4 animate-spin" aria-hidden />
                Saving…
              </>
            ) : (
              <>
                <Wrench className="h-4 w-4 text-fuchsia-200" aria-hidden />
                Save integrations
              </>
            )}
          </button>
          <p className="mt-2 text-xs text-slate-500">
            Only non-empty fields are written.
          </p>
        </div>
      </div>
    </div>
  );
}

function SecretsTab() {
  const [rows, setRows] = useState<DevtoolsSecretRow[]>([]);
  const [agents, setAgents] = useState<Record<string, unknown>[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [modalOpen, setModalOpen] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [sec, agData] = await Promise.all([
        listDevtoolsSecrets(),
        apiGetJson<unknown>(ghostPaths.agents()),
      ]);
      setRows(sec);
      setAgents(unwrapAgentsList(agData));
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const teamOptions = useMemo(() => {
    const s = new Set<string>();
    for (const a of agents) {
      const tid = typeof a.team_id === "string" ? a.team_id.trim() : "";
      if (tid) s.add(tid);
    }
    return [...s].sort();
  }, [agents]);

  const agentOptions = useMemo(() => {
    return agents
      .map((a) => ({
        id: typeof a.id === "string" ? a.id : "",
        name: typeof a.name === "string" ? a.name : "",
      }))
      .filter((a) => a.id);
  }, [agents]);

  const scopeBadge = (scope: string) => {
    const base =
      "inline-flex rounded-full px-2 py-0.5 text-[11px] font-semibold uppercase tracking-wide ring-1";
    if (scope === "global")
      return `${base} bg-cyan-500/15 text-cyan-200 ring-cyan-400/30`;
    if (scope === "team")
      return `${base} bg-amber-500/15 text-amber-100 ring-amber-400/30`;
    if (scope === "agent")
      return `${base} bg-violet-500/15 text-violet-200 ring-violet-400/30`;
    return `${base} bg-slate-700/60 text-slate-400 ring-slate-600/40`;
  };

  return (
    <div className="space-y-6">
      <div className="relative overflow-hidden rounded-2xl border border-rose-500/20 bg-gradient-to-br from-rose-950/35 via-slate-950/85 to-violet-950/35 p-6 shadow-[0_0_40px_-12px_rgba(244,63,94,0.15)]">
        <div className="pointer-events-none absolute right-0 top-0 h-40 w-40 rounded-full bg-rose-500/10 blur-3xl" />
        <div className="pointer-events-none absolute bottom-0 left-0 h-36 w-36 rounded-full bg-violet-500/10 blur-3xl" />
        <div className="relative">
          <span className="inline-flex items-center gap-1.5 rounded-full bg-rose-500/15 px-3 py-1 text-xs font-medium text-rose-200 ring-1 ring-rose-400/25">
            <Lock className="h-3.5 w-3.5" aria-hidden />
            Secret vault
          </span>
          <h2 className="mt-3 text-xl font-semibold tracking-tight text-slate-50">
            All devtools secrets in one place
          </h2>
          <p className="mt-2 max-w-2xl text-sm leading-relaxed text-slate-300/90">
            Every scope—global, team, and agent—including keys from LLM,
            Multi-model config, Channel, and Devtools. Add custom rows here when
            you need a key that is not on those tabs.
          </p>
          <ul className="mt-4 grid gap-2 sm:grid-cols-2">
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <Database
                className="mt-0.5 h-4 w-4 shrink-0 text-rose-400/90"
                aria-hidden
              />
              <span>
                Keys must match{" "}
                <span className="font-mono text-rose-200/80">
                  [A-Z_][A-Z0-9_]*
                </span>
                . Values stay masked after save.
              </span>
            </li>
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <CheckCircle2
                className="mt-0.5 h-4 w-4 shrink-0 text-violet-400/90"
                aria-hidden
              />
              <span>
                Team IDs come from your agents; pick them when adding a
                team-scoped secret.
              </span>
            </li>
          </ul>
        </div>
      </div>

      {error ? <div className={gits.configErrBanner}>{error}</div> : null}

      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          className="inline-flex items-center gap-2 rounded-lg border border-rose-500/35 bg-slate-950/60 px-3 py-2 text-sm text-rose-100 shadow-sm transition hover:border-rose-400/50 hover:bg-rose-950/25 disabled:opacity-50"
          onClick={() => void load()}
          disabled={loading}
        >
          <RefreshCw
            className={`h-4 w-4 ${loading ? "animate-spin" : ""}`}
            aria-hidden
          />
          Refresh
        </button>
        <button
          type="button"
          className="inline-flex items-center gap-2 rounded-lg border border-violet-400/40 bg-gradient-to-r from-violet-600/30 to-rose-600/20 px-4 py-2 text-sm font-semibold text-violet-50 shadow-[0_0_22px_-6px_rgba(139,92,246,0.45)] transition hover:border-violet-300/55"
          onClick={() => setModalOpen(true)}
        >
          <Plus className="h-4 w-4" aria-hidden />
          Add secret
        </button>
      </div>

      <div className={`${gits.card} overflow-hidden p-0`}>
        <div className="border-b border-cyan-500/20 bg-gradient-to-r from-slate-950 via-cyan-950/20 to-slate-950 px-4 py-3">
          <span className={gits.hudLabel}>Registry</span>
          <p className="mt-0.5 text-xs text-slate-500">
            Sorted as returned by the server. Delete removes the row
            permanently.
          </p>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[720px] border-collapse text-sm text-slate-200">
            <thead>
              <tr className="bg-gradient-to-r from-slate-900/95 to-cyan-950/40 text-left text-xs font-semibold uppercase tracking-wider text-cyan-200/90">
                <th className="px-4 py-3">Scope</th>
                <th className="px-4 py-3">Key</th>
                <th className="px-4 py-3">Target</th>
                <th className="px-4 py-3">Masked</th>
                <th className="px-4 py-3">Updated</th>
                <th className="px-4 py-3 text-right">Actions</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/90">
              {loading ? (
                <tr>
                  <td
                    colSpan={6}
                    className="px-4 py-10 text-center text-slate-500"
                  >
                    <Loader2
                      className="mx-auto mb-2 h-6 w-6 animate-spin text-cyan-500/70"
                      aria-hidden
                    />
                    Loading secrets…
                  </td>
                </tr>
              ) : rows.length === 0 ? (
                <tr>
                  <td
                    colSpan={6}
                    className="px-4 py-10 text-center text-slate-500"
                  >
                    No rows yet. Add a secret or confirm PostgreSQL and the
                    admin API key.
                  </td>
                </tr>
              ) : (
                rows.map((r) => (
                  <tr
                    key={r.id}
                    className="transition-colors hover:bg-cyan-950/20"
                  >
                    <td className="px-4 py-3 align-middle">
                      <span className={scopeBadge(r.scope)}>{r.scope}</span>
                    </td>
                    <td className="px-4 py-3 font-mono text-xs text-slate-200">
                      {r.secret_key}
                    </td>
                    <td
                      className="max-w-[200px] truncate px-4 py-3 font-mono text-xs text-slate-400"
                      title={String(r.team_id || r.agent_id || "")}
                    >
                      {r.scope === "team"
                        ? r.team_id || "—"
                        : r.scope === "agent"
                          ? r.agent_id || "—"
                          : "—"}
                    </td>
                    <td className="px-4 py-3 font-mono text-xs text-slate-400">
                      {r.undecryptable ? (
                        <span
                          className="text-amber-300"
                          title={r.decrypt_error || "undecryptable"}
                        >
                          needs re-encrypt
                        </span>
                      ) : (
                        r.masked_value
                      )}
                    </td>
                    <td className="px-4 py-3 text-xs text-slate-500">
                      {formatTs(r.updated_at)}
                    </td>
                    <td className="px-4 py-3 text-right">
                      <button
                        type="button"
                        className="rounded-md border border-red-500/25 bg-red-950/30 px-2.5 py-1 text-xs font-medium text-red-300 transition hover:border-red-400/40 hover:bg-red-950/50"
                        onClick={() => {
                          if (
                            !confirm(
                              `Delete secret ${r.secret_key} (${r.scope})?`,
                            )
                          )
                            return;
                          void deleteDevtoolsSecret(r.id)
                            .then(() => load())
                            .catch((e) =>
                              setError(
                                e instanceof Error
                                  ? e.message
                                  : "Delete failed",
                              ),
                            );
                        }}
                      >
                        Delete
                      </button>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>
      <p className="text-xs leading-relaxed text-slate-500">
        Team IDs are opaque strings on agents. Values are never shown in full
        after save.
      </p>
      {modalOpen ? (
        <AddSecretModal
          teamOptions={teamOptions}
          agentOptions={agentOptions}
          onClose={() => setModalOpen(false)}
          onSaved={() => {
            setModalOpen(false);
            void load();
          }}
          onError={setError}
        />
      ) : null}
    </div>
  );
}

function ReposTab({ onGoToSecrets }: { onGoToSecrets: () => void }) {
  type AgentRepoRow = {
    id: string;
    name: string;
    repos: WorkspaceRepoEntry[];
    err: string | null;
  };
  const [rows, setRows] = useState<AgentRepoRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<{
    agentId: string;
    repo: string;
  } | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const agData = await apiGetJson<unknown>(ghostPaths.agents());
      const agents = unwrapAgentsList(agData);
      const settled = await Promise.all(
        agents.map(async (a) => {
          const id = typeof a.id === "string" ? a.id.trim() : "";
          const name = typeof a.name === "string" ? a.name : "";
          if (!id)
            return {
              id: "",
              name: "",
              repos: [] as WorkspaceRepoEntry[],
              err: null as string | null,
            };
          try {
            const repos = await fetchWorkspaceRepos(id);
            return { id, name, repos, err: null };
          } catch (e) {
            const msg = e instanceof Error ? e.message : String(e);
            return { id, name, repos: [] as WorkspaceRepoEntry[], err: msg };
          }
        }),
      );
      setRows(settled.filter((r) => r.id));
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const removeRepo = useCallback(
    async (agentId: string, repoName: string) => {
      if (
        !confirm(
          `Remove "${repoName}" from this agent's workspace? The local clone under repos/${repoName} will be deleted.`,
        )
      ) {
        return;
      }
      setDeleting({ agentId, repo: repoName });
      setError(null);
      try {
        await workspaceRepoAction(agentId, repoName, "remove");
        await load();
      } catch (e) {
        setError(e instanceof Error ? e.message : "Remove failed");
      } finally {
        setDeleting(null);
      }
    },
    [load],
  );

  return (
    <div className="space-y-6">
      <div className="relative overflow-hidden rounded-2xl border border-teal-500/25 bg-gradient-to-br from-teal-950/40 via-slate-950/85 to-emerald-950/30 p-6 shadow-[0_0_40px_-12px_rgba(45,212,191,0.18)]">
        <div className="pointer-events-none absolute -left-10 top-0 h-44 w-44 rounded-full bg-teal-500/10 blur-3xl" />
        <div className="pointer-events-none absolute -bottom-10 right-0 h-40 w-40 rounded-full bg-emerald-500/10 blur-3xl" />
        <div className="relative">
          <span className="inline-flex items-center gap-1.5 rounded-full bg-teal-500/15 px-3 py-1 text-xs font-medium text-teal-200 ring-1 ring-teal-400/30">
            <FolderGit2 className="h-3.5 w-3.5" aria-hidden />
            Workspace repos
          </span>
          <h2 className="mt-3 text-xl font-semibold tracking-tight text-slate-50">
            Cloned Git workspaces per agent
          </h2>
          <p className="mt-2 max-w-2xl text-sm leading-relaxed text-slate-300/90">
            Repos live under{" "}
            <span className="font-mono text-teal-200/80">
              repos/&lt;name&gt;/
            </span>{" "}
            in the agent workspace. HTTPS push needs tokens on{" "}
            <strong className="font-medium text-slate-200">
              toolbox-devtools
            </strong>
            , not only Ghost.
          </p>
          <p className="mt-3 text-sm text-slate-400">
            Per-agent secrets:{" "}
            <button
              type="button"
              className="font-medium text-cyan-400 underline decoration-dotted underline-offset-2 hover:text-cyan-300"
              onClick={onGoToSecrets}
            >
              Config → Secrets
            </button>
            . Clone and push from{" "}
            <Link
              to="/chat"
              className="font-medium text-cyan-400 underline decoration-dotted underline-offset-2 hover:text-cyan-300"
            >
              Chat
            </Link>
            .
          </p>
        </div>
      </div>

      {error ? <div className={gits.configErrBanner}>{error}</div> : null}

      <div className="flex flex-wrap gap-2">
        <button
          type="button"
          className="inline-flex items-center gap-2 rounded-lg border border-teal-500/35 bg-slate-950/60 px-3 py-2 text-sm text-teal-100 shadow-sm transition hover:border-teal-400/50 hover:bg-teal-950/30 disabled:opacity-50"
          onClick={() => void load()}
          disabled={loading}
        >
          <RefreshCw
            className={`h-4 w-4 ${loading ? "animate-spin" : ""}`}
            aria-hidden
          />
          Refresh
        </button>
      </div>

      <div className={`${gits.card} overflow-hidden p-0`}>
        <div className="border-b border-teal-500/20 bg-gradient-to-r from-slate-950 via-teal-950/25 to-slate-950 px-4 py-3">
          <span className={gits.hudLabel}>Agents &amp; clones</span>
          <p className="mt-0.5 text-xs text-slate-500">
            Remove deletes the local clone under that agent.
          </p>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full min-w-[640px] border-collapse text-sm text-slate-200">
            <thead>
              <tr className="bg-gradient-to-r from-slate-900/95 to-teal-950/35 text-left text-xs font-semibold uppercase tracking-wider text-teal-200/90">
                <th className="px-4 py-3">Agent</th>
                <th className="px-4 py-3">Repos</th>
                <th className="px-4 py-3 text-right">Action</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/90">
              {loading ? (
                <tr>
                  <td
                    colSpan={3}
                    className="px-4 py-10 text-center text-slate-500"
                  >
                    <Loader2
                      className="mx-auto mb-2 h-6 w-6 animate-spin text-teal-500/70"
                      aria-hidden
                    />
                    Loading workspaces…
                  </td>
                </tr>
              ) : rows.length === 0 ? (
                <tr>
                  <td
                    colSpan={3}
                    className="px-4 py-10 text-center text-slate-500"
                  >
                    No agents yet.
                  </td>
                </tr>
              ) : (
                rows.map((r) => (
                  <tr
                    key={r.id}
                    className="transition-colors hover:bg-teal-950/15"
                  >
                    <td className="px-4 py-3 align-top">
                      <div className="font-mono text-xs text-teal-200/90">
                        {r.id}
                      </div>
                      {r.name ? (
                        <div className="mt-0.5 text-xs text-slate-500">
                          {r.name}
                        </div>
                      ) : null}
                    </td>
                    <td className="max-w-xl px-4 py-3 align-top text-xs text-slate-400">
                      {r.err ? (
                        <span
                          className="rounded-md border border-amber-500/25 bg-amber-950/30 px-2 py-1 text-amber-200/90"
                          title={r.err}
                        >
                          {r.err.length > 160
                            ? `${r.err.slice(0, 160)}…`
                            : r.err}
                        </span>
                      ) : r.repos.length === 0 ? (
                        <span className="text-slate-500">None</span>
                      ) : (
                        <ul className="space-y-2">
                          {r.repos.map((repo) => {
                            const busy =
                              deleting?.agentId === r.id &&
                              deleting?.repo === repo.name;
                            return (
                              <li
                                key={repo.name}
                                className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 rounded-lg border border-slate-800/80 bg-slate-900/40 px-2 py-1.5 font-mono"
                              >
                                <span
                                  className="min-w-0 flex-1 truncate text-slate-300"
                                  title={repo.name}
                                >
                                  {repo.name}
                                  {repo.branch ? (
                                    <span className="text-slate-500">
                                      {" "}
                                      ({repo.branch})
                                    </span>
                                  ) : null}
                                </span>
                                <button
                                  type="button"
                                  disabled={deleting !== null}
                                  onClick={() =>
                                    void removeRepo(r.id, repo.name)
                                  }
                                  className="shrink-0 rounded border border-red-500/30 bg-red-950/40 px-2 py-0.5 text-[11px] font-medium text-red-300 hover:border-red-400/45 hover:bg-red-950/60 disabled:opacity-40"
                                >
                                  {busy ? (
                                    <Loader2
                                      className="inline h-3.5 w-3.5 animate-spin"
                                      aria-label="Deleting"
                                    />
                                  ) : (
                                    "Remove"
                                  )}
                                </button>
                              </li>
                            );
                          })}
                        </ul>
                      )}
                    </td>
                    <td className="px-4 py-3 text-right align-top">
                      <Link
                        to={`/chat?agent=${encodeURIComponent(r.id)}`}
                        className="inline-flex items-center gap-1 rounded-lg border border-cyan-500/30 bg-cyan-950/40 px-3 py-1.5 text-xs font-medium text-cyan-200 transition hover:border-cyan-400/50 hover:bg-cyan-950/60"
                      >
                        Open in Chat
                      </Link>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  );
}

function AddSecretModal(props: {
  teamOptions: string[];
  agentOptions: { id: string; name: string }[];
  onClose: () => void;
  onSaved: () => void;
  onError: (msg: string | null) => void;
}) {
  const [scope, setScope] = useState<"global" | "team" | "agent">("agent");
  const [teamId, setTeamId] = useState("");
  const [agentId, setAgentId] = useState("");
  const [key, setKey] = useState("");
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState(false);

  const submit = async () => {
    props.onError(null);
    setBusy(true);
    try {
      await upsertDevtoolsSecret({
        scope,
        team_id: scope === "team" ? teamId.trim() : undefined,
        agent_id: scope === "agent" ? agentId.trim() : undefined,
        key: key.trim(),
        value,
      });
      props.onSaved();
    } catch (e) {
      props.onError(e instanceof Error ? e.message : "Save failed");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4 backdrop-blur-sm">
      <div
        className={`${gits.card} max-h-[90vh] w-full max-w-lg overflow-hidden`}
      >
        <div className="border-b border-violet-500/20 bg-gradient-to-r from-violet-950/50 via-rose-950/30 to-slate-950 px-6 py-4">
          <h2 className="text-lg font-semibold text-slate-50">
            Add or update a secret
          </h2>
          <p className="mt-1 text-sm text-slate-400">
            Creates or overwrites a devtools secret for the scope you pick.
          </p>
        </div>
        <div className="space-y-4 overflow-y-auto p-6">
          <label className="block">
            <span className={gits.hudLabel}>Scope</span>
            <SearchableSelect
              className="mt-1 w-full"
              triggerClassName={`${gits.input} w-full`}
              value={scope}
              onChange={(v) => setScope(v as "global" | "team" | "agent")}
              items={[
                { value: "global", title: "global" },
                { value: "team", title: "team" },
                { value: "agent", title: "agent" },
              ]}
            />
          </label>
          {scope === "team" ? (
            <label className="block">
              <span className={gits.hudLabel}>Team ID</span>
              <input
                className={`${gits.input} mt-1 w-full font-mono text-sm`}
                list="config-team-ids"
                value={teamId}
                onChange={(e) => setTeamId(e.target.value)}
                placeholder="team id"
              />
              <datalist id="config-team-ids">
                {props.teamOptions.map((t) => (
                  <option key={t} value={t} />
                ))}
              </datalist>
            </label>
          ) : null}
          {scope === "agent" ? (
            <label className="block">
              <span className={gits.hudLabel}>Agent</span>
              <SearchableAgentSelect
                value={agentId}
                onChange={setAgentId}
                items={props.agentOptions.map((a) => ({
                  id: a.id,
                  name: a.name || undefined,
                }))}
                allowEmpty
                emptyLabel="Select agent…"
                className="mt-1 w-full"
                triggerClassName={`${gits.input} w-full font-mono text-sm`}
              />
            </label>
          ) : null}
          <label className="block">
            <span className={gits.hudLabel}>Key</span>
            <input
              className={`${gits.input} mt-1 w-full font-mono text-sm`}
              value={key}
              onChange={(e) => setKey(e.target.value)}
              placeholder="OPENAI_API_KEY"
            />
          </label>
          <label className="block">
            <span className={gits.hudLabel}>Value</span>
            <textarea
              className={`${gits.input} mt-1 min-h-[88px] w-full font-mono text-sm`}
              value={value}
              onChange={(e) => setValue(e.target.value)}
              placeholder="Secret value"
              autoComplete="off"
            />
          </label>
        </div>
        <div className="flex justify-end gap-2 border-t border-cyan-500/15 bg-slate-950/60 px-6 py-4">
          <button
            type="button"
            className={gits.btnGhostSm}
            onClick={props.onClose}
            disabled={busy}
          >
            Cancel
          </button>
          <button
            type="button"
            className="inline-flex items-center gap-2 rounded-lg border border-violet-400/40 bg-gradient-to-r from-violet-600/30 to-rose-600/20 px-4 py-2 text-sm font-semibold text-violet-50 shadow-[0_0_20px_-6px_rgba(139,92,246,0.45)] transition hover:border-violet-300/55 disabled:opacity-50"
            onClick={() => void submit()}
            disabled={busy}
          >
            {busy ? (
              <Loader2 className="h-4 w-4 animate-spin" aria-hidden />
            ) : (
              <Plus className="h-4 w-4" aria-hidden />
            )}
            Save secret
          </button>
        </div>
      </div>
    </div>
  );
}
