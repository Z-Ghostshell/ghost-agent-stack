import { BookOpen, Network, Sparkles, type LucideIcon } from "lucide-react";
import { Navigate, useSearchParams } from "react-router-dom";
import { gits } from "../theme/gitsUi";
import { useTabParam } from "../hooks/useTabParam";
import { AgentInsightsTab } from "../features/gis/AgentInsightsTab";
import { SkillsTab } from "../features/gis/SkillsTab";

type InsightsTab = "agents" | "skills";

const tabs: { key: InsightsTab; label: string; icon: LucideIcon }[] = [
  { key: "agents", label: "Agent Insights", icon: Network },
  { key: "skills", label: "Skills", icon: Sparkles },
];

export default function InsightsPage() {
  const [searchParams] = useSearchParams();
  const tabIds = tabs.map((t) => t.key) as readonly InsightsTab[];
  const [activeTab, setActiveTab] = useTabParam(tabIds, "agents");

  if (searchParams.get("tab") === "tasks") {
    return <Navigate to="/tasks" replace />;
  }

  return (
    <div>
      <div className="relative mb-6 overflow-hidden rounded-2xl border border-cyan-500/25 bg-gradient-to-br from-cyan-950/45 via-slate-950/90 to-violet-950/40 p-6 shadow-[0_0_40px_-12px_rgba(34,211,238,0.2)]">
        <div className="pointer-events-none absolute -right-12 -top-12 h-44 w-44 rounded-full bg-cyan-500/10 blur-3xl" />
        <div className="pointer-events-none absolute bottom-0 left-0 h-36 w-36 rounded-full bg-violet-500/10 blur-3xl" />
        <div className="relative flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
          <div>
            <span className="inline-flex items-center gap-1.5 rounded-full bg-cyan-500/15 px-3 py-1 text-xs font-medium text-cyan-200 ring-1 ring-cyan-400/30">
              <BookOpen className="h-3.5 w-3.5" aria-hidden />
              Engine intelligence
            </span>
            <h1 className={`mt-3 ${gits.pageTitle}`}>Insights</h1>
            <p className="mt-1 max-w-2xl text-sm leading-relaxed text-slate-300">
              Read plain-text briefings per agent or browse the global skills
              catalog. Same HUD style as Config—built for quick scans.
            </p>
          </div>
        </div>
      </div>

      <div className={gits.tabBar}>
        {tabs.map(({ key, label, icon: Icon }) => (
          <button
            key={key}
            type="button"
            onClick={() => setActiveTab(key)}
            className={`${gits.tabBtn} ${activeTab === key ? gits.tabActive : gits.tabIdle}`}
          >
            <Icon className="h-4 w-4" />
            {label}
          </button>
        ))}
      </div>

      {activeTab === "agents" && <AgentInsightsTab />}
      {activeTab === "skills" && <SkillsTab />}
    </div>
  );
}
