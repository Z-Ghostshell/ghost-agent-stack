/**
 * Blocking modal that runs the first-load endpoint selection flow:
 *   1. choose endpoint from the dropdown,
 *   2. enter admin key for that endpoint,
 *   3. probe `GET /api/admin/worlds/status` with `X-Admin-Key` to validate,
 *   4. on 2xx persist `{selectedId, adminKey}` and close.
 *
 * Also re-opens itself whenever the store transitions to "no selection" or "no key for
 * current selection" — including after `apiFetch` clears the key on a 401/403.
 */

import { useEffect, useMemo, useState } from "react";
import { gits } from "../../theme/gitsUi";
import { ghostPaths } from "../../api/ghostPaths";
import { useEndpoint } from "./EndpointContext";
import type { EndpointDef } from "./endpointConfig";

const PROBE_TIMEOUT_MS = 8_000;

/** Stored map only — do not use `getAdminKey()` (legacy window key would pre-fill every row). */
function cachedKeyFor(adminKeys: Record<string, string>, id: string): string {
  return adminKeys[id] ?? "";
}

function probeUrl(base: string): string {
  const cleaned = base.replace(/\/$/, "");
  return `${cleaned}${ghostPaths.worldsStatus()}`;
}

async function probeEndpoint(
  endpoint: EndpointDef,
  key: string,
): Promise<{ ok: true } | { ok: false; error: string }> {
  const url = probeUrl(endpoint.apiBaseUrl);
  let signal: AbortSignal | undefined;
  if (
    typeof AbortSignal !== "undefined" &&
    typeof AbortSignal.timeout === "function"
  ) {
    signal = AbortSignal.timeout(PROBE_TIMEOUT_MS);
  }
  try {
    const res = await fetch(url, {
      method: "GET",
      headers: { "X-Admin-Key": key },
      signal,
    });
    if (res.ok) return { ok: true };
    if (res.status === 401 || res.status === 403) {
      return { ok: false, error: "Admin key rejected by this endpoint." };
    }
    const text = await res.text();
    return {
      ok: false,
      error: `${res.status} ${res.statusText}${text ? `: ${text.slice(0, 160)}` : ""}`,
    };
  } catch (err) {
    if (err instanceof Error && err.name === "AbortError") {
      return { ok: false, error: "Probe timed out — endpoint unreachable." };
    }
    // `TypeError: Failed to fetch` (Chrome) / `NetworkError when attempting to fetch resource.`
    // (Firefox) almost always means CORS preflight was rejected or DNS/TLS failed. Surface that
    // as a hint instead of the cryptic browser message — the engine's `GIS_ADMIN_CORS_ORIGINS`
    // must include this dashboard's exact origin (scheme + host + port).
    if (
      err instanceof TypeError ||
      (err instanceof Error &&
        /Failed to fetch|NetworkError/i.test(err.message))
    ) {
      const origin =
        typeof window !== "undefined" ? window.location.origin : "this origin";
      return {
        ok: false,
        error: `Network/CORS failure reaching ${endpoint.apiBaseUrl || "endpoint"}. The Ghost engine must allow ${origin} in GIS_ADMIN_CORS_ORIGINS (or pick the Local endpoint via the Vite proxy).`,
      };
    }
    const msg = err instanceof Error ? err.message : "Network error";
    return { ok: false, error: msg };
  }
}

export default function EndpointPickerModal() {
  const {
    endpoints,
    selected,
    ready,
    adminKeys,
    selectEndpoint,
    saveAdminKey,
  } = useEndpoint();

  // No catalog at all → no picker (legacy single-endpoint deployments still work via window.adminKey).
  const hasCatalog = endpoints.length > 0;

  // Local draft state for the form (independent of the store until user confirms).
  const [draftId, setDraftId] = useState<string>(
    selected?.id ?? endpoints[0]?.id ?? "",
  );
  const [draftKey, setDraftKey] = useState<string>("");
  const [probing, setProbing] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Keep draft in sync when the modal reopens against a new selection.
  useEffect(() => {
    if (!ready) {
      const id = selected?.id ?? endpoints[0]?.id ?? "";
      setDraftId(id);
      setDraftKey(cachedKeyFor(adminKeys, id));
      setError(null);
    }
  }, [ready, selected?.id, endpoints, adminKeys]);

  const draftEndpoint = useMemo<EndpointDef | null>(
    () => endpoints.find((e) => e.id === draftId) ?? null,
    [endpoints, draftId],
  );

  if (!hasCatalog || ready) return null;

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!draftEndpoint) {
      setError("Pick an endpoint first.");
      return;
    }
    const key = draftKey.trim();
    if (!key) {
      setError("Admin key required.");
      return;
    }
    setError(null);
    setProbing(true);
    try {
      const result = await probeEndpoint(draftEndpoint, key);
      if (!result.ok) {
        setError(result.error);
        return;
      }
      selectEndpoint(draftEndpoint.id);
      saveAdminKey(draftEndpoint.id, key);
    } finally {
      setProbing(false);
    }
  };

  return (
    <div className="fixed inset-0 z-[120] flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm">
      <form
        onSubmit={(e) => void submit(e)}
        className={`${gits.card} w-full max-w-md space-y-4 p-6 shadow-2xl`}
        role="dialog"
        aria-modal="true"
        aria-labelledby="endpoint-picker-title"
      >
        <div>
          <div className={gits.hudLabel}>Connect</div>
          <h2
            id="endpoint-picker-title"
            className="mt-1 text-lg font-semibold text-slate-100"
          >
            Choose Ghost endpoint
          </h2>
          <p className="mt-2 text-sm leading-relaxed text-slate-400">
            Pick which Ghost engine this dashboard should talk to, then enter
            its admin key. Keys are saved per endpoint in this browser.
          </p>
        </div>

        <label className="block">
          <span className={gits.hudLabel}>Endpoint</span>
          <select
            className={`${gits.input} mt-1.5 w-full`}
            value={draftId}
            onChange={(e) => {
              const id = e.target.value;
              setDraftId(id);
              setDraftKey(cachedKeyFor(adminKeys, id));
              setError(null);
            }}
            disabled={probing}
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

        <label className="block">
          <span className={gits.hudLabel}>Admin key</span>
          <input
            type="password"
            autoComplete="off"
            spellCheck={false}
            className={`${gits.input} mt-1.5 w-full font-mono`}
            value={draftKey}
            onChange={(e) => {
              setDraftKey(e.target.value);
              setError(null);
            }}
            placeholder="LOCAL_GHOST_SERVER_ADMIN_KEY"
            disabled={probing}
          />
        </label>

        {error && (
          <div className={gits.configErrBanner} role="alert">
            {error}
          </div>
        )}

        <div className="flex items-center justify-end gap-2 pt-2">
          <button
            type="submit"
            className={gits.btnGhost}
            disabled={probing || !draftEndpoint || draftKey.trim() === ""}
          >
            {probing ? "Connecting…" : "Connect"}
          </button>
        </div>
      </form>
    </div>
  );
}
