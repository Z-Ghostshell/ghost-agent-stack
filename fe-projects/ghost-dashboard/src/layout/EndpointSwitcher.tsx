import { useEndpoint } from "../features/endpoint/EndpointContext";
import { getApiDisplayLabel } from "../config";

/**
 * Sidebar footer showing the active Ghost endpoint with quick actions to switch endpoint
 * or sign out the stored admin key (which forces the picker to reopen). When no catalog
 * is configured (legacy single-endpoint deploy) the switcher degrades to just the link label.
 */
export function EndpointSwitcher() {
  const { selected, endpoints, selectEndpoint, clearAdminKey } = useEndpoint();
  const hasCatalog = endpoints.length > 0;
  const apiBase = selected?.apiBaseUrl || "(same-origin)";

  return (
    <div>
      <div className="font-mono text-[10px] font-medium uppercase tracking-wider text-slate-500">
        Endpoint
      </div>
      <div className="mt-1 break-all text-[12px] text-slate-200">
        {selected?.label ?? getApiDisplayLabel()}
      </div>
      <div className="mt-0.5 break-all font-mono text-[11px] text-cyan-600/80">
        {selected ? apiBase : ""}
      </div>
      {hasCatalog && (
        <div className="mt-2 flex flex-wrap gap-2">
          <button
            type="button"
            className="text-[11px] text-cyan-400/80 underline decoration-dotted hover:text-cyan-300"
            // Clearing the selection reopens the picker (ready=false → modal renders).
            onClick={() => selectEndpoint(null)}
          >
            Change
          </button>
          {selected && (
            <button
              type="button"
              className="text-[11px] text-amber-400/80 underline decoration-dotted hover:text-amber-300"
              onClick={clearAdminKey}
            >
              Sign out
            </button>
          )}
        </div>
      )}
    </div>
  );
}
