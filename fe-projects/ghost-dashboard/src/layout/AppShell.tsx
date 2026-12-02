import {
  Activity,
  BarChart3,
  Bug,
  ClipboardList,
  FileCode2,
  Lightbulb,
  MapPin,
  MessageCircle,
  SlidersHorizontal,
} from "lucide-react";
import { NavLink, Outlet, useLocation } from "react-router-dom";
import EndpointPickerModal from "../features/endpoint/EndpointPickerModal";
import { useEndpoint } from "../features/endpoint/EndpointContext";
import LlmSetupPromptModal from "../features/onboarding/LlmSetupPromptModal";
import { ResetMenu } from "../features/reset/ResetMenu";
import { SecretsRotateMenu } from "../features/secrets/SecretsRotateMenu";
import { EndpointSwitcher } from "./EndpointSwitcher";
import { WorldControl } from "./WorldControl";

const navLinkClass = ({ isActive }: { isActive: boolean }) =>
  `flex items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium transition-all ${
    isActive
      ? "border border-cyan-400/35 bg-cyan-950/50 text-cyan-200 shadow-[0_0_20px_-6px_rgba(34,211,238,0.45)]"
      : "border border-transparent text-slate-400 hover:border-slate-600 hover:bg-slate-900/60 hover:text-slate-200"
  }`;

export default function AppShell() {
  const location = useLocation();
  const { pathname } = location;
  const insightsMainActive = pathname === "/insights";
  const tasksPageActive = pathname === "/tasks";
  const isChat = pathname === "/chat";
  const { ready, endpoints } = useEndpoint();
  // When the catalog is empty (legacy single-endpoint deploy with only window.adminKey),
  // there is nothing for the picker to do — render the shell normally.
  const gated = endpoints.length > 0 && !ready;

  return (
    <div className="gits-app-bg flex h-screen min-h-0 w-full overflow-hidden">
      <EndpointPickerModal />
      {!gated && <LlmSetupPromptModal />}
      <aside className="hidden h-full min-h-0 w-64 shrink-0 flex-col overflow-y-auto overflow-x-hidden border-r border-cyan-500/15 bg-slate-950/70 backdrop-blur-sm md:flex">
        <div className="border-b border-cyan-500/10 p-4">
          <div className="font-mono text-[10px] font-semibold uppercase tracking-[0.35em] text-cyan-500/90">
            Ghost In the Shell
          </div>
          <div className="mt-1 text-lg font-semibold tracking-wide text-slate-100">
            Dashboard
          </div>
          <div className="mt-2 font-mono text-[10px] uppercase tracking-widest text-fuchsia-400/70">
            Soul Whispering
          </div>
          {!gated && (
            <div className="mt-3">
              <WorldControl />
            </div>
          )}
        </div>
        <nav className="flex flex-col gap-0.5 p-3">
          <NavLink to="/agents" className={navLinkClass} end>
            <MapPin className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Agents
          </NavLink>
          <NavLink to="/insights" className={navLinkClass}>
            <Lightbulb className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Insights
          </NavLink>
          <NavLink
            to="/tasks"
            className={() => navLinkClass({ isActive: tasksPageActive })}
            aria-current={tasksPageActive ? "page" : undefined}
          >
            <ClipboardList className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Tasks
          </NavLink>
          <NavLink to="/report" className={navLinkClass}>
            <BarChart3 className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Report
          </NavLink>
          <NavLink to="/events" className={navLinkClass}>
            <Activity className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Events
          </NavLink>
          <NavLink to="/chat" className={navLinkClass}>
            <MessageCircle className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Chat
          </NavLink>
          <NavLink to="/debug" className={navLinkClass}>
            <Bug className="h-4 w-4 shrink-0 text-fuchsia-400/80" />
            Debug
          </NavLink>
          <NavLink to="/config" className={navLinkClass}>
            <SlidersHorizontal className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Config
          </NavLink>
          <NavLink to="/api-docs" className={navLinkClass}>
            <FileCode2 className="h-4 w-4 shrink-0 text-cyan-400/90" />
            API
          </NavLink>
        </nav>
        <div className="mt-auto space-y-2 border-t border-cyan-500/10 p-3">
          {!gated && (
            <div>
              <div className="mb-1.5 font-mono text-[10px] font-medium uppercase tracking-wider text-red-400/60">
                Danger
              </div>
              <ResetMenu />
              <div className="mt-2">
                <SecretsRotateMenu />
              </div>
            </div>
          )}
          <EndpointSwitcher />
        </div>
      </aside>

      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        <header className="flex shrink-0 items-center gap-2 border-b border-cyan-500/15 bg-slate-950/80 px-4 py-3 backdrop-blur-sm md:hidden">
          <span className="font-mono text-xs font-semibold uppercase tracking-widest text-cyan-400/90">
            Agents
          </span>
          <div className="ml-auto flex items-center gap-2">
            {!gated && <ResetMenu compact />}
            {!gated && <SecretsRotateMenu compact />}
            <nav className="flex gap-3 text-sm">
              <NavLink
                to="/agents"
                className="text-cyan-400/90 hover:text-cyan-300"
              >
                Agents
              </NavLink>
              <NavLink
                to="/insights"
                className={
                  insightsMainActive
                    ? "font-semibold text-cyan-200"
                    : "text-cyan-400/90 hover:text-cyan-300"
                }
              >
                Insights
              </NavLink>
              <NavLink
                to="/tasks"
                className={
                  tasksPageActive
                    ? "font-semibold text-cyan-200"
                    : "text-cyan-400/90 hover:text-cyan-300"
                }
              >
                Tasks
              </NavLink>
              <NavLink
                to="/report"
                className="text-cyan-400/90 hover:text-cyan-300"
              >
                Report
              </NavLink>
              <NavLink
                to="/events"
                className="text-cyan-400/90 hover:text-cyan-300"
              >
                Events
              </NavLink>
              <NavLink
                to="/chat"
                className="text-cyan-400/90 hover:text-cyan-300"
              >
                Chat
              </NavLink>
              <NavLink
                to="/debug"
                className="text-fuchsia-400/90 hover:text-fuchsia-300"
              >
                Debug
              </NavLink>
              <NavLink
                to="/config"
                className="text-cyan-400/90 hover:text-cyan-300"
              >
                Config
              </NavLink>
              <NavLink
                to="/api-docs"
                className="text-cyan-400/90 hover:text-cyan-300"
              >
                API
              </NavLink>
            </nav>
          </div>
        </header>
        <main
          className={`min-h-0 flex-1 p-4 md:p-8 ${isChat ? "flex flex-col overflow-hidden" : "overflow-y-auto"}`}
        >
          <div
            className={`animate-fade-in ${isChat ? "flex min-h-0 w-full max-w-none flex-1 flex-col" : "mx-auto max-w-6xl"}`}
          >
            {gated ? null : <Outlet />}
          </div>
        </main>
      </div>
    </div>
  );
}
