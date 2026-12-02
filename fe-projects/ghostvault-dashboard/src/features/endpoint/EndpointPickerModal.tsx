/**
 * Blocking modal that runs the first-load endpoint selection.
 *
 * Admin API key auth is configured separately; this modal only gates the API base URL.
 *
 * Reopens automatically when the store transitions back to "no selection" (e.g. user clicks
 * "Change" in the sidebar switcher).
 */

import { useEffect, useMemo, useState } from "react";
import type { EndpointDef } from "./endpointConfig";
import { useEndpoint } from "./EndpointContext";
import { gits } from "../../theme/gvUi";

export default function EndpointPickerModal() {
  const { endpoints, selected, ready, selectEndpoint } = useEndpoint();

  // No catalog at all → no picker (legacy single-endpoint deploys still work via env defaults).
  const hasCatalog = endpoints.length > 0;

  const [draftId, setDraftId] = useState<string>(
    selected?.id ?? endpoints[0]?.id ?? "",
  );

  useEffect(() => {
    if (!ready) {
      setDraftId(selected?.id ?? endpoints[0]?.id ?? "");
    }
  }, [ready, selected?.id, endpoints]);

  const draftEndpoint = useMemo<EndpointDef | null>(
    () => endpoints.find((e) => e.id === draftId) ?? null,
    [endpoints, draftId],
  );

  if (!hasCatalog || ready) return null;

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!draftEndpoint) return;
    selectEndpoint(draftEndpoint.id);
  };

  return (
    <div className="fixed inset-0 z-[150] flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm">
      <form
        onSubmit={submit}
        className={`${gits.card} w-full max-w-md space-y-4 p-6 shadow-2xl`}
        role="dialog"
        aria-modal="true"
        aria-labelledby="ghostvault-endpoint-picker-title"
      >
        <div>
          <div className={gits.hudLabel}>Connect</div>
          <h2
            id="ghostvault-endpoint-picker-title"
            className="mt-1 text-lg font-semibold text-slate-100"
          >
            Choose Ghost Vault endpoint
          </h2>
          <p className="mt-2 text-sm leading-relaxed text-slate-400">
            Pick which gvsvd this dashboard should talk to. Admin API key (
            <code className="text-slate-500">GV_ADMIN_KEY</code>) is configured
            in settings or via env. Selection is saved in this browser.
          </p>
        </div>

        <label className="block">
          <span className={gits.hudLabel}>Endpoint</span>
          <select
            className={`${gits.input} mt-1.5 w-full`}
            value={draftId}
            onChange={(e) => setDraftId(e.target.value)}
          >
            {endpoints.map((ep) => (
              <option key={ep.id} value={ep.id}>
                {ep.label}
              </option>
            ))}
          </select>
          {draftEndpoint && (
            <span className="mt-1 block break-all font-mono text-[11px] text-cyan-600/80">
              {draftEndpoint.apiBaseUrl || "(same-origin)"}
            </span>
          )}
        </label>

        <div className="flex items-center justify-end gap-2 pt-2">
          <button
            type="submit"
            className={gits.btnGhost}
            disabled={!draftEndpoint}
          >
            Connect
          </button>
        </div>
      </form>
    </div>
  );
}
