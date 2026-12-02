import { BookOpen, Bot, Bug, Cpu, type LucideIcon } from "lucide-react";
import { Navigate, useSearchParams } from "react-router-dom";
import { gits } from "../theme/gitsUi";
import { useTabParam } from "../hooks/useTabParam";
import { AgentRuntimeSettingsTab } from "../features/gis/AgentRuntimeSettingsTab";
import { AgentsTab } from "../features/gis/AgentsTab";
import { KnowledgeTab } from "../features/gis/KnowledgeTab";
import { LlmOverrideTab } from "../features/gis/LlmOverrideTab";

type GisTab = "knowledge" | "agents" | "llm-override" | "agent-debug";

const tabs: { key: GisTab; label: string; sub?: string; icon: LucideIcon }[] = [
  { key: "agents", label: "Agents", icon: Bot },
  { key: "knowledge", label: "Knowledge", icon: BookOpen },
  { key: "llm-override", label: "LLM Override", icon: Cpu },
  {
    key: "agent-debug",
    label: "Agent setting",
    sub: "Create & enable one agent at one setting",
    icon: Bug,
  },
];

export default function GisPage() {
  const [searchParams] = useSearchParams();
  const tabIds = tabs.map((t) => t.key) as readonly GisTab[];
  const [activeTab, setActiveTab] = useTabParam(tabIds, "agents");

  if (searchParams.get("tab") === "tasks") {
    return <Navigate to="/tasks" replace />;
  }

  return (
    <div>
      <div className="mb-6">
        <h1 className={gits.pageTitle}>Agents</h1>
        <p className={gits.pageSub}>Control plane HUD — agents & knowledge.</p>
      </div>

      <div className={gits.tabBar}>
        {tabs.map(({ key, label, sub, icon: Icon }) => (
          <button
            key={key}
            type="button"
            onClick={() => setActiveTab(key)}
            className={`${gits.tabBtn} ${sub ? "items-start pt-2" : "items-center"} ${activeTab === key ? gits.tabActive : gits.tabIdle}`}
          >
            <Icon className={`h-4 w-4 shrink-0 ${sub ? "mt-0.5" : ""}`} />
            {sub ? (
              <span className="flex min-w-0 flex-col items-start gap-0.5 text-left">
                <span>{label}</span>
                <span className="max-w-[11rem] text-[10px] font-normal leading-snug text-slate-500">
                  {sub}
                </span>
              </span>
            ) : (
              label
            )}
          </button>
        ))}
      </div>

      {activeTab === "agents" && <AgentsTab />}
      {activeTab === "knowledge" && <KnowledgeTab />}
      {activeTab === "llm-override" && <LlmOverrideTab />}
      {activeTab === "agent-debug" && <AgentRuntimeSettingsTab />}
    </div>
  );
}
