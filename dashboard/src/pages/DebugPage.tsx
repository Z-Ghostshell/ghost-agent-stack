import { gits } from '../theme/gitsUi'
import { PromptDebugTab } from '../features/debug/PromptDebugTab'

export default function DebugPage() {
  return (
    <div>
      <div className="mb-6">
        <h1 className={gits.pageTitle}>Debug</h1>
        <p className={gits.pageSub}>Prompt debug files — LLM traces, raw JSON, and structured LLM-V view.</p>
      </div>
      <PromptDebugTab />
    </div>
  )
}
