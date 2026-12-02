import { ClipboardList } from "lucide-react";
import { TasksDebugTab } from "../features/gis/TasksDebugTab";
import { gits } from "../theme/gitsUi";

export default function TasksPage() {
  return (
    <div>
      <div className="relative mb-6 overflow-hidden rounded-2xl border border-cyan-500/25 bg-gradient-to-br from-cyan-950/45 via-slate-950/90 to-violet-950/40 p-6 shadow-[0_0_40px_-12px_rgba(34,211,238,0.2)]">
        <div className="pointer-events-none absolute -right-12 -top-12 h-44 w-44 rounded-full bg-cyan-500/10 blur-3xl" />
        <div className="pointer-events-none absolute bottom-0 left-0 h-36 w-36 rounded-full bg-violet-500/10 blur-3xl" />
        <div className="relative flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
          <div>
            <span className="inline-flex items-center gap-1.5 rounded-full bg-cyan-500/15 px-3 py-1 text-xs font-medium text-cyan-200 ring-1 ring-cyan-400/30">
              <ClipboardList className="h-3.5 w-3.5" aria-hidden />
              Task queue
            </span>
            <h1 className={`mt-3 ${gits.pageTitle}`}>Tasks</h1>
            <p className="mt-1 max-w-2xl text-sm leading-relaxed text-slate-300">
              Inspect and filter tasks across the engine—status, owner,
              template, and full detail on demand.
            </p>
          </div>
        </div>
      </div>

      <TasksDebugTab />
    </div>
  );
}
