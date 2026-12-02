import { Coins, Wrench, type LucideIcon } from "lucide-react";
import { useTabParam } from "../hooks/useTabParam";
import { TokenUsageReport } from "../features/report/TokenUsageReport";
import { ToolUsageReport } from "../features/report/ToolUsageReport";
import { gits } from "../theme/gitsUi";

type ReportTab = "token_usage" | "tool_usage";

const tabs: { key: ReportTab; label: string; icon: LucideIcon }[] = [
  { key: "token_usage", label: "Agent Usage", icon: Coins },
  { key: "tool_usage", label: "Tool Usage", icon: Wrench },
];

export default function ReportPage() {
  const tabIds = tabs.map((t) => t.key) as readonly ReportTab[];
  const [activeTab, setActiveTab] = useTabParam(tabIds, "token_usage");

  return (
    <div>
      <div className="mb-6">
        <h1 className={gits.pageTitle}>Report</h1>
        <p className={gits.pageSub}>
          Operational reports from the GitS engine — token and tool usage by
          time window.
        </p>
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

      {activeTab === "token_usage" && <TokenUsageReport />}
      {activeTab === "tool_usage" && <ToolUsageReport />}
    </div>
  );
}
