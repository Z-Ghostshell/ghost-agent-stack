import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import {
  getStoredBearer,
  getStoredTenantId,
  getStoredUserId,
  setStoredTenantId,
  setStoredUserId,
} from "../api/client";
import { listAdminTenants, listUsers } from "../api/ghostvault";
import type { Tenant, UserWithGrants } from "../api/types";
import { TenantCtx } from "./tenantContext";

function pickUserId(
  list: UserWithGrants[],
  preferred: string | null,
): string | null {
  if (preferred && list.some((u) => u.user.ID === preferred)) return preferred;
  const stored = getStoredUserId();
  if (stored && list.some((u) => u.user.ID === stored)) return stored;
  if (list.length === 1) return list[0].user.ID;
  // Prefer an admin/write user when auto-picking among many.
  const writable =
    list.find((u) => u.grants.includes("admin")) ??
    list.find((u) => u.grants.includes("write")) ??
    list[0];
  return writable?.user.ID ?? null;
}

export function TenantProvider({ children }: { children: ReactNode }) {
  const [tenants, setTenants] = useState<Tenant[]>([]);
  const [tenantId, setTenantIdState] = useState<string | null>(() =>
    getStoredTenantId(),
  );
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [hasAdminKey, setHasAdminKey] = useState(() =>
    Boolean(getStoredBearer()?.trim()),
  );

  const [users, setUsers] = useState<UserWithGrants[]>([]);
  const [usersLoading, setUsersLoading] = useState(false);
  const [usersError, setUsersError] = useState<string | null>(null);
  const [userId, setUserIdState] = useState<string | null>(() =>
    getStoredUserId(),
  );

  const reloadTenants = useCallback(async () => {
    if (!getStoredBearer()?.trim()) {
      setTenants([]);
      setLoading(false);
      setError("Set GV_ADMIN_KEY (admin API token) in settings or .env");
      return;
    }
    setLoading(true);
    setError(null);
    try {
      const list = await listAdminTenants();
      setTenants(list);
      setTenantIdState((prev) => {
        if (prev && list.some((t) => t.ID === prev)) return prev;
        const stored = getStoredTenantId();
        if (stored && list.some((t) => t.ID === stored)) return stored;
        if (list.length === 1) {
          setStoredTenantId(list[0].ID);
          return list[0].ID;
        }
        // Stale id from another endpoint / deleted tenant — clear so the
        // picker shows "Select tenant…" instead of a silent empty table.
        if (prev || stored) setStoredTenantId(null);
        return null;
      });
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load tenants");
      setTenants([]);
    } finally {
      setLoading(false);
    }
  }, []);

  const reloadUsers = useCallback(async () => {
    if (!tenantId || !getStoredBearer()?.trim()) {
      setUsers([]);
      setUsersError(null);
      setUsersLoading(false);
      setUserIdState(null);
      setStoredUserId(null);
      return;
    }
    setUsersLoading(true);
    setUsersError(null);
    try {
      const list = await listUsers(tenantId);
      setUsers(list);
      setUserIdState((prev) => {
        const next = pickUserId(list, prev);
        setStoredUserId(next);
        return next;
      });
    } catch (e) {
      setUsers([]);
      setUsersError(e instanceof Error ? e.message : "Failed to load users");
      setUserIdState(null);
      setStoredUserId(null);
    } finally {
      setUsersLoading(false);
    }
  }, [tenantId]);

  useEffect(() => {
    const syncKey = () => setHasAdminKey(Boolean(getStoredBearer()?.trim()));
    syncKey();
    window.addEventListener("ghostvault-bearer-changed", syncKey);
    return () =>
      window.removeEventListener("ghostvault-bearer-changed", syncKey);
  }, []);

  useEffect(() => {
    void reloadTenants();
  }, [reloadTenants, hasAdminKey]);

  useEffect(() => {
    void reloadUsers();
  }, [reloadUsers, hasAdminKey]);

  useEffect(() => {
    const onTenant = () => setTenantIdState(getStoredTenantId());
    window.addEventListener("ghostvault-tenant-changed", onTenant);
    return () =>
      window.removeEventListener("ghostvault-tenant-changed", onTenant);
  }, []);

  useEffect(() => {
    const onUser = () => setUserIdState(getStoredUserId());
    window.addEventListener("ghostvault-user-changed", onUser);
    return () => window.removeEventListener("ghostvault-user-changed", onUser);
  }, []);

  const setTenantId = useCallback((id: string | null) => {
    setStoredTenantId(id);
    setTenantIdState(id);
    // User list is tenant-scoped; clear until reloadUsers runs.
    setStoredUserId(null);
    setUserIdState(null);
    setUsers([]);
  }, []);

  const setUserId = useCallback((id: string | null) => {
    setStoredUserId(id);
    setUserIdState(id);
  }, []);

  const tenant = useMemo(
    () => tenants.find((t) => t.ID === tenantId) ?? null,
    [tenants, tenantId],
  );

  const user = useMemo(
    () => users.find((u) => u.user.ID === userId) ?? null,
    [users, userId],
  );

  const value = useMemo(
    () => ({
      tenants,
      tenantId,
      tenant,
      loading,
      error,
      setTenantId,
      reloadTenants,
      hasAdminKey,
      users,
      usersLoading,
      usersError,
      userId,
      user,
      setUserId,
      reloadUsers,
    }),
    [
      tenants,
      tenantId,
      tenant,
      loading,
      error,
      setTenantId,
      reloadTenants,
      hasAdminKey,
      users,
      usersLoading,
      usersError,
      userId,
      user,
      setUserId,
      reloadUsers,
    ],
  );

  return <TenantCtx.Provider value={value}>{children}</TenantCtx.Provider>;
}
