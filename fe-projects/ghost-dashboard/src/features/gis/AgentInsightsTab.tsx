import { useCallback, useEffect, useState } from "react";
import {
  BookMarked,
  Check,
  CheckCircle2,
  ChevronDown,
  Copy,
  Cpu,
  Database,
  Layers,
  Loader2,
  Network,
  RefreshCw,
  Sparkles,
  Wrench,
} from "lucide-react";
import { apiGetText, apiGet } from "../../api/client";
import { ghostPaths, unwrapAgentsList } from "../../api/ghostPaths";
import { SearchableAgentSelect } from "../../components/SearchableAgentSelect";
import { gits } from "../../theme/gitsUi";

const SECTIONS: { key: string; label: string; path: (id: string) => string }[] =
  [
    {
      key: "briefing",
      label: "Briefing",
      path: (id) => ghostPaths.agentBriefing(id),
    },
    { key: "tools", label: "Tools", path: (id) => ghostPaths.toolsBrief(id) },
    {
      key: "skills",
      label: "Skills",
      path: (id) => ghostPaths.skillsBrief(id),
    },
    {
      key: "knowledge",
      label: "Knowledge",
      path: (id) => ghostPaths.knowledgeBrief(id),
    },
    { key: "tasks", label: "Tasks", path: (id) => ghostPaths.tasksBrief(id) },
    {
      key: "memory",
      label: "Memory",
      path: (id) => ghostPaths.memoryBrief(id),
    },
  ];

const SECTION_ICONS = [
  BookMarked,
  Wrench,
  Sparkles,
  Database,
  Layers,
  Cpu,
] as const;

const SECTION_STYLES = [
  {
    border: "border-cyan-500/25",
    head: "bg-gradient-to-r from-cyan-950/55 via-slate-950 to-slate-950",
    label: "text-cyan-200",
    glow: "shadow-[0_0_28px_-10px_rgba(34,211,238,0.2)]",
  },
  {
    border: "border-emerald-500/25",
    head: "bg-gradient-to-r from-emerald-950/50 via-slate-950 to-slate-950",
    label: "text-emerald-200",
    glow: "shadow-[0_0_28px_-10px_rgba(16,185,129,0.18)]",
  },
  {
    border: "border-violet-500/25",
    head: "bg-gradient-to-r from-violet-950/50 via-slate-950 to-slate-950",
    label: "text-violet-200",
    glow: "shadow-[0_0_28px_-10px_rgba(139,92,246,0.2)]",
  },
  {
    border: "border-amber-500/25",
    head: "bg-gradient-to-r from-amber-950/45 via-slate-950 to-slate-950",
    label: "text-amber-200",
    glow: "shadow-[0_0_28px_-10px_rgba(245,158,11,0.15)]",
  },
  {
    border: "border-rose-500/25",
    head: "bg-gradient-to-r from-rose-950/45 via-slate-950 to-slate-950",
    label: "text-rose-200",
    glow: "shadow-[0_0_28px_-10px_rgba(244,63,94,0.15)]",
  },
  {
    border: "border-fuchsia-500/25",
    head: "bg-gradient-to-r from-fuchsia-950/45 via-slate-950 to-slate-950",
    label: "text-fuchsia-200",
    glow: "shadow-[0_0_28px_-10px_rgba(217,70,239,0.18)]",
  },
] as const;

interface AgentOption {
  id: string;
  name?: string;
  status?: string;
}

export function AgentInsightsTab() {
  const [agents, setAgents] = useState<AgentOption[]>([]);
  const [agentId, setAgentId] = useState("");
  const [loadingList, setLoadingList] = useState(true);
  const [sections, setSections] = useState<Record<string, string>>({});
  const [loadingBrief, setLoadingBrief] = useState(false);
  const [error, setError] = useState<string | null>(null);
  /** Section keys that are collapsed (hidden). Default: all expanded. */
  const [collapsed, setCollapsed] = useState<Set<string>>(() => new Set());
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const loadAgents = useCallback(async () => {
    setLoadingList(true);
    setError(null);
    const res = await apiGet<unknown>(ghostPaths.agents());
    if (res.success && res.data !== undefined) {
      const raw = unwrapAgentsList(res.data);
      const opts = raw.map((r) => ({
        id: String(r.id ?? ""),
        name: r.name != null ? String(r.name) : undefined,
        status: r.status != null ? String(r.status) : undefined,
      }));
      setAgents(opts);
      setAgentId((prev) => prev || opts[0]?.id || "");
    } else {
      setError(res.error || "Failed to load agents");
    }
    setLoadingList(false);
  }, []);

  useEffect(() => {
    void loadAgents();
  }, [loadAgents]);

  const fetchBriefs = useCallback(async (id: string) => {
    if (!id) return;
    setLoadingBrief(true);
    setError(null);
    const next: Record<string, string> = {};
    await Promise.all(
      SECTIONS.map(async ({ key, path }) => {
        const res = await apiGetText(path(id));
        next[key] =
          res.success && res.data !== undefined
            ? res.data
            : res.error || "(error)";
      }),
    );
    setSections(next);
    setLoadingBrief(false);
  }, []);

  useEffect(() => {
    if (agentId) void fetchBriefs(agentId);
  }, [agentId, fetchBriefs]);

  useEffect(() => {
    setCollapsed(new Set());
    setCopiedKey(null);
  }, [agentId]);

  const toggleSection = (key: string) => {
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const copySection = async (key: string, text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(key);
      window.setTimeout(() => setCopiedKey(null), 1500);
    } catch {
      /* ignore */
    }
  };

  if (loadingList) {
    return (
      <div
        className={`${gits.card} flex flex-col items-center justify-center gap-4 py-16`}
      >
        <Loader2
          className="h-8 w-8 animate-spin text-cyan-400/80"
          aria-hidden
        />
        <p className="text-sm text-slate-400">Loading agents…</p>
      </div>
    );
  }

  if (error && agents.length === 0) {
    return (
      <div className="space-y-4">
        <div className={gits.configErrBanner}>{error}</div>
        <button
          type="button"
          onClick={() => void loadAgents()}
          className={gits.btnGhost}
        >
          Retry
        </button>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <div className="relative overflow-hidden rounded-2xl border border-indigo-500/20 bg-gradient-to-br from-indigo-950/35 via-slate-950/85 to-cyan-950/25 p-6 shadow-[0_0_36px_-12px_rgba(99,102,241,0.2)]">
        <div className="pointer-events-none absolute -left-8 top-0 h-32 w-32 rounded-full bg-indigo-500/10 blur-3xl" />
        <div className="relative">
          <span className="inline-flex items-center gap-1.5 rounded-full bg-indigo-500/15 px-3 py-1 text-xs font-medium text-indigo-200 ring-1 ring-indigo-400/25">
            <Network className="h-3.5 w-3.5" aria-hidden />
            Per-agent briefings
          </span>
          <h2 className="mt-3 text-lg font-semibold text-slate-50">
            Plain-text snapshots from Ghost
          </h2>
          <p className="mt-2 max-w-2xl text-sm leading-relaxed text-slate-300">
            Each block is fetched from the API as readable text—tools, skills,
            knowledge, tasks, and memory summaries for the selected agent.
          </p>
          <ul className="mt-4 grid gap-2 sm:grid-cols-2">
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <CheckCircle2
                className="mt-0.5 h-4 w-4 shrink-0 text-cyan-400/90"
                aria-hidden
              />
              <span>
                Pick an agent, then use{" "}
                <strong className="font-medium text-slate-200">
                  Refresh briefs
                </strong>{" "}
                to reload all sections.
              </span>
            </li>
            <li className="flex items-start gap-2 text-sm text-slate-300">
              <CheckCircle2
                className="mt-0.5 h-4 w-4 shrink-0 text-violet-400/90"
                aria-hidden
              />
              <span>
                Click a section icon (or the chevron) to collapse or expand;
                scroll inside each panel when long.
              </span>
            </li>
          </ul>
        </div>
      </div>

      <div className={`${gits.card} overflow-hidden p-0`}>
        <div className="flex flex-col gap-4 border-b border-cyan-500/20 bg-gradient-to-r from-slate-950/90 via-cyan-950/20 to-slate-950/90 px-5 py-4 sm:flex-row sm:flex-wrap sm:items-end sm:justify-between">
          <div className="min-w-[220px] flex-1">
            <label
              htmlFor="insight-agent"
              className={`mb-1 block ${gits.hudLabel}`}
            >
              Select agent
            </label>
            <SearchableAgentSelect
              id="insight-agent"
              value={agentId}
              onChange={setAgentId}
              items={agents.map((a) => ({
                id: a.id,
                name: a.name,
                status: a.status,
              }))}
              emptyLabel="Select an agent…"
              disabled={loadingList || agents.length === 0}
              className="w-full max-w-xl"
              triggerClassName={gits.input}
            />
          </div>
          <button
            type="button"
            onClick={() => void fetchBriefs(agentId)}
            disabled={loadingBrief || !agentId}
            className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/35 bg-slate-950/60 px-4 py-2 text-sm font-medium text-cyan-100 shadow-sm transition hover:border-cyan-400/55 hover:bg-cyan-950/35 disabled:opacity-50"
          >
            {loadingBrief ? (
              <Loader2 className="h-4 w-4 animate-spin" aria-hidden />
            ) : (
              <RefreshCw className="h-4 w-4" aria-hidden />
            )}
            Refresh briefs
          </button>
        </div>
      </div>

      {error ? <div className={gits.configErrBanner}>{error}</div> : null}

      {agentId && (
        <div className="space-y-4">
          {SECTIONS.map(({ key, label }, i) => {
            const st = SECTION_STYLES[i] ?? SECTION_STYLES[0]!;
            const Icon = SECTION_ICONS[i] ?? Network;
            const text =
              loadingBrief && sections[key] === undefined
                ? "…"
                : (sections[key] ?? "—");
            const isCollapsed = collapsed.has(key);
            const canCopy = !(loadingBrief && sections[key] === undefined);
            return (
              <div
                key={key}
                className={`overflow-hidden rounded-xl border bg-slate-950/80 ${st.border} ${st.glow}`}
              >
                <div
                  className={`flex items-stretch border-b border-white/5 ${st.head}`}
                >
                  <button
                    type="button"
                    onClick={() => toggleSection(key)}
                    className="flex min-w-0 flex-1 items-center gap-3 px-4 py-3 text-left transition hover:bg-white/[0.04]"
                    aria-expanded={!isCollapsed}
                  >
                    <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-slate-950/50 ring-1 ring-white/10">
                      <Icon
                        className="h-4 w-4 text-slate-200"
                        strokeWidth={1.75}
                        aria-hidden
                      />
                    </div>
                    <ChevronDown
                      className={`h-4 w-4 shrink-0 text-slate-500 transition-transform ${isCollapsed ? "-rotate-90" : ""}`}
                      aria-hidden
                    />
                    <span
                      className={`text-xs font-bold uppercase tracking-[0.15em] ${st.label}`}
                    >
                      {label}
                    </span>
                  </button>
                  <button
                    type="button"
                    disabled={!canCopy}
                    title="Copy section text"
                    onClick={() => void copySection(key, text)}
                    className="inline-flex shrink-0 items-center gap-1.5 self-stretch border-l border-white/5 px-3 text-xs font-medium text-slate-400 transition hover:bg-white/[0.06] hover:text-slate-100 disabled:pointer-events-none disabled:opacity-40"
                  >
                    {copiedKey === key ? (
                      <>
                        <Check
                          className="h-3.5 w-3.5 text-emerald-400"
                          aria-hidden
                        />
                        <span className="hidden sm:inline">Copied</span>
                      </>
                    ) : (
                      <>
                        <Copy className="h-3.5 w-3.5" aria-hidden />
                        <span className="hidden sm:inline">Copy</span>
                      </>
                    )}
                  </button>
                </div>
                {!isCollapsed ? (
                  <pre className="max-h-80 overflow-auto whitespace-pre-wrap bg-slate-950/40 p-4 font-mono text-xs leading-relaxed text-slate-300">
                    {text}
                  </pre>
                ) : null}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
