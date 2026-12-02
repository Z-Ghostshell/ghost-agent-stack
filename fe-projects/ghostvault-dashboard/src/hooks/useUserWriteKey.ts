import { useCallback, useState } from "react";
import { getCachedUserWriteKey, setCachedUserWriteKey } from "../api/client";
import { ensureUserWriteGrant, mintUserApiKey } from "../api/ghostvault";

/**
 * Document writes require a per-user API key (root admin key has no acting user).
 * Mint once per user per browser session and cache in localStorage.
 */
export function useUserWriteKey(tenantId: string | null) {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  const resolveWriteKey = useCallback(
    async (userId: string, grants: string[] = []): Promise<string> => {
      const cached = getCachedUserWriteKey(userId);
      if (cached) return cached;
      if (!tenantId) throw new Error("Select a tenant first");
      setBusy(true);
      setErr(null);
      try {
        await ensureUserWriteGrant(tenantId, userId, grants);
        const { api_key } = await mintUserApiKey(tenantId, userId);
        setCachedUserWriteKey(userId, api_key);
        return api_key;
      } catch (e) {
        const msg =
          e instanceof Error ? e.message : "Failed to mint user API key";
        setErr(msg);
        throw e;
      } finally {
        setBusy(false);
      }
    },
    [tenantId],
  );

  return { resolveWriteKey, busy, err };
}
