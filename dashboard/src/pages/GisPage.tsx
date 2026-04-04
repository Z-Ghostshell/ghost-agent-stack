import { BookOpen, Bot, ClipboardList, type LucideIcon } from 'lucide-react'
import { gits } from '../theme/gitsUi'
import { useTabParam } from '../hooks/useTabParam'
import { AgentsTab } from '../features/gis/AgentsTab'
import { KnowledgeTab } from '../features/gis/KnowledgeTab'
import { TasksDebugTab } from '../features/gis/TasksDebugTab'

type GisTab = 'tasks' | 'knowledge' | 'agents'

const tabs: { key: GisTab; label: string; sub?: string; icon: LucideIcon }[] = [
  { key: 'agents', label: 'GitS', sub: 'Ghost in the Shell', icon: Bot },
  { key: 'tasks', label: 'Tasks', icon: ClipboardList },
  { key: 'knowledge', label: 'Knowledge', icon: BookOpen },
]

export default function GisPage() {
  const tabIds = tabs.map((t) => t.key) as readonly GisTab[]
  const [activeTab, setActiveTab] = useTabParam(tabIds, 'agents')

  return (
    <div>
      <div className="mb-6">
        <h1 className={gits.pageTitle}>GitS</h1>
        <p className={gits.pageSub}>Control plane HUD — agents, tasks & knowledge.</p>
      </div>

      <div className={gits.tabBar}>
        {tabs.map(({ key, label, sub, icon: Icon }) => (
          <button
            key={key}
            type="button"
            onClick={() => setActiveTab(key)}
            className={`${gits.tabBtn} ${sub ? 'items-start pt-2' : 'items-center'} ${activeTab === key ? gits.tabActive : gits.tabIdle}`}
          >
            <Icon className={`h-4 w-4 shrink-0 ${sub ? 'mt-0.5' : ''}`} />
            {sub ? (
              <span className="flex min-w-0 flex-col items-start gap-0.5 text-left">
                <span>{label}</span>
                <span className="max-w-[11rem] text-[10px] font-normal leading-snug text-slate-500">{sub}</span>
              </span>
            ) : (
              label
            )}
          </button>
        ))}
      </div>

      {activeTab === 'agents' && <AgentsTab />}
      {activeTab === 'tasks' && <TasksDebugTab />}
      {activeTab === 'knowledge' && <KnowledgeTab />}
    </div>
  )
}
