import {
  setStoredBearer,
  setStoredTenantId,
  setStoredUserId,
} from "../../api/client";
import { getApiDisplayLabel } from "../../config";
import { useEndpoint } from "./EndpointContext";

/**
 * Sidebar footer showing the active gvsvd endpoint with a quick action to switch.
 * Switching clears the stored Bearer + tenant + user (different endpoint = different vault), so the
 * SessionGateModal reopens against the new endpoint after the picker is dismissed.
 *
 * Degrades to a static label when no catalog is configured (legacy single-endpoint deploys).
 */
export function EndpointSwitcher() {
  const { selected, endpoints, selectEndpoint } = useEndpoint();
  const hasCatalog = endpoints.length > 0;
  const apiBase = selected?.apiBaseUrl || "(same-origin)";

  const change = () => {
    setStoredBearer(null);
    setStoredTenantId(null);
    setStoredUserId(null);
    selectEndpoint(null);
  };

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
      {hasCatalog && endpoints.length > 1 && (
        <div className="mt-2 flex flex-wrap gap-2">
          <button
            type="button"
            className="text-[11px] text-cyan-400/80 underline decoration-dotted hover:text-cyan-300"
            onClick={change}
          >
            Change
          </button>
        </div>
      )}
    </div>
  );
}
