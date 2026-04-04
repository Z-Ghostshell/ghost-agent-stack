import { Network, Sparkles, type LucideIcon } from 'lucide-react'
import { gits } from '../theme/gitsUi'
import { useTabParam } from '../hooks/useTabParam'
import { AgentInsightsTab } from '../features/gis/AgentInsightsTab'
import { SkillsTab } from '../features/gis/SkillsTab'

type InsightsTab = 'agent-insights' | 'skills'

const tabs: { key: InsightsTab; label: string; icon: LucideIcon }[] = [
  { key: 'agent-insights', label: 'Agent Insights', icon: Network },
  { key: 'skills', label: 'Skills', icon: Sparkles },
]

export default function InsightsPage() {
  const tabIds = tabs.map((t) => t.key) as readonly InsightsTab[]
  const [activeTab, setActiveTab] = useTabParam(tabIds, 'agent-insights')

  return (
    <div>
      <div className="mb-6">
        <h1 className={gits.pageTitle}>Insights</h1>
        <p className={gits.pageSub}>Agent briefings and skills catalog — deeper views into the engine.</p>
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

      {activeTab === 'agent-insights' && <AgentInsightsTab />}
      {activeTab === 'skills' && <SkillsTab />}
    </div>
  )
}
