import { Building2, FileUp, FolderOpen, Search, Settings2 } from "lucide-react";
import { useEffect, useState } from "react";
import { NavLink, Outlet } from "react-router-dom";
import AdminSettingsModal from "../components/AdminSettingsModal";
import { getStoredBearer } from "../api/client";
import { useTenant } from "../context/tenantContext";
import { useEndpoint } from "../features/endpoint/EndpointContext";
import EndpointPickerModal from "../features/endpoint/EndpointPickerModal";
import { EndpointSwitcher } from "../features/endpoint/EndpointSwitcher";

const navLinkClass = ({ isActive }: { isActive: boolean }) =>
  `flex w-full items-center gap-2 rounded-lg px-3 py-2 text-left text-sm font-medium transition-all ${
    isActive
      ? "border border-cyan-400/35 bg-cyan-950/50 text-cyan-200 shadow-[0_0_20px_-6px_rgba(34,211,238,0.45)]"
      : "border border-transparent text-slate-400 hover:border-slate-600 hover:bg-slate-900/60 hover:text-slate-200"
  }`;

function maskKey(raw: string): string {
  const t = raw.trim();
  if (t.length <= 12) return "••••••••";
  return `${t.slice(0, 8)}…${t.slice(-4)}`;
}

export default function AppShell() {
  const [adminKey, setAdminKey] = useState<string | null>(() =>
    getStoredBearer(),
  );
  const [settingsOpen, setSettingsOpen] = useState(false);
  const { ready: endpointReady, endpoints } = useEndpoint();
  const { hasAdminKey } = useTenant();
  const endpointGated = endpoints.length > 0 && !endpointReady;

  useEffect(() => {
    const sync = () => setAdminKey(getStoredBearer());
    sync();
    window.addEventListener("ghostvault-bearer-changed", sync);
    return () => window.removeEventListener("ghostvault-bearer-changed", sync);
  }, []);

  useEffect(() => {
    if (!endpointGated && !hasAdminKey) {
      setSettingsOpen(true);
    }
  }, [endpointGated, hasAdminKey]);

  return (
    <div className="gits-app-bg flex h-screen min-h-0 w-full overflow-hidden">
      <EndpointPickerModal />
      <aside className="hidden h-full min-h-0 w-64 shrink-0 flex-col overflow-y-auto overflow-x-hidden border-r border-cyan-500/15 bg-slate-950/70 backdrop-blur-sm md:flex">
        <div className="border-b border-cyan-500/10 p-4">
          <div className="font-mono text-[10px] font-semibold uppercase tracking-[0.35em] text-cyan-500/90">
            Ghost Vault
          </div>
          <div className="mt-1 text-lg font-semibold tracking-wide text-slate-100">
            Dashboard
          </div>
          <div className="mt-2 font-mono text-[10px] uppercase tracking-widest text-fuchsia-400/70">
            Admin · gvsvd v2
          </div>
        </div>
        <nav className="flex flex-col gap-0.5 p-3">
          <NavLink to="/tenants" className={navLinkClass}>
            <Building2 className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Tenants
          </NavLink>
          <NavLink to="/" className={navLinkClass} end>
            <FileUp className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Inject
          </NavLink>
          <NavLink to="/collections" className={navLinkClass}>
            <FolderOpen className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Collections
          </NavLink>
          <NavLink to="/retrieval" className={navLinkClass}>
            <Search className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Retrieval
          </NavLink>
          <NavLink to="/config" className={navLinkClass}>
            <Settings2 className="h-4 w-4 shrink-0 text-cyan-400/90" />
            Config
          </NavLink>
        </nav>
        <div className="mt-auto space-y-2 border-t border-cyan-500/10 p-3">
          <EndpointSwitcher />
          <p className="text-[11px] leading-snug text-slate-500">
            Uses <code className="text-slate-400">GV_ADMIN_KEY</code> for admin
            routes. Document uploads mint a per-user write key automatically.
          </p>
        </div>
      </aside>

      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        <header className="flex shrink-0 flex-wrap items-center gap-3 border-b border-cyan-500/15 bg-slate-950/80 px-3 py-2 backdrop-blur-sm md:px-4 md:py-3">
          <span className="text-xs font-medium uppercase tracking-wider text-cyan-500/80">
            Admin
          </span>
          {adminKey ? (
            <span className="font-mono text-[11px] text-slate-300">
              {maskKey(adminKey)}
            </span>
          ) : (
            <span className="text-xs text-amber-500/90">No admin key</span>
          )}
          <button
            type="button"
            onClick={() => setSettingsOpen(true)}
            className="inline-flex items-center gap-1 rounded-lg border border-cyan-500/30 bg-cyan-950/35 px-2.5 py-1 text-xs font-medium text-cyan-100 hover:bg-cyan-950/55"
          >
            <Settings2 className="h-3.5 w-3.5" />
            API key
          </button>
        </header>

        <main
          className="min-h-0 flex-1 overflow-y-auto p-4 md:p-8"
          inert={endpointGated ? true : undefined}
          aria-hidden={endpointGated ? true : undefined}
        >
          <div className="animate-fade-in mx-auto max-w-6xl">
            <Outlet />
          </div>
        </main>
      </div>

      <AdminSettingsModal
        open={settingsOpen}
        onClose={() => setSettingsOpen(false)}
      />
    </div>
  );
}
