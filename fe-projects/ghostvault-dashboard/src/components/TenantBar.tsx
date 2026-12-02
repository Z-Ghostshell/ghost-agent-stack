import { useTenant } from "../context/tenantContext";
import { gits } from "../theme/gvUi";

type Props = {
  showTenant?: boolean;
  /** When false, hide the active-user picker (rare; default true). */
  showUser?: boolean;
};

export default function TenantBar({
  showTenant = true,
  showUser = true,
}: Props) {
  const {
    tenants,
    tenantId,
    setTenantId,
    loading,
    error,
    tenant,
    users,
    userId,
    setUserId,
    user,
    usersLoading,
    usersError,
  } = useTenant();

  if (!showTenant && !showUser) return null;

  return (
    <div className={`${gits.card} mb-6 flex flex-wrap items-end gap-4 p-4`}>
      {showTenant ? (
        <label className="min-w-[12rem] flex-1">
          <span className={gits.hudLabel}>Tenant</span>
          <select
            value={tenantId ?? ""}
            onChange={(e) => setTenantId(e.target.value || null)}
            disabled={loading || tenants.length === 0}
            className={`mt-2 w-full ${gits.input}`}
          >
            <option value="">Select tenant…</option>
            {tenants.map((t) => (
              <option key={t.ID} value={t.ID}>
                {t.Name} ({t.ID.slice(0, 8)}…)
              </option>
            ))}
          </select>
        </label>
      ) : null}

      {showUser ? (
        <label className="min-w-[12rem] flex-1">
          <span className={gits.hudLabel}>Active user</span>
          <select
            value={userId ?? ""}
            onChange={(e) => setUserId(e.target.value || null)}
            disabled={!tenantId || usersLoading || users.length === 0}
            className={`mt-2 w-full ${gits.input}`}
          >
            <option value="">
              {!tenantId
                ? "Select a tenant first…"
                : usersLoading
                  ? "Loading users…"
                  : "Select user…"}
            </option>
            {users.map(({ user: u, grants }) => (
              <option key={u.ID} value={u.ID}>
                {u.Handle}
                {grants.length ? ` [${grants.join(", ")}]` : ""}
              </option>
            ))}
          </select>
        </label>
      ) : null}

      {tenant ? (
        <p className="text-xs text-slate-500">
          Quota {(tenant.QuotaBytes / 1024 ** 3).toFixed(1)} GiB
          {user ? (
            <span className="ml-2 text-cyan-500/80">
              acting as {user.user.Handle}
            </span>
          ) : null}
        </p>
      ) : null}
      {error ? (
        <p className="w-full text-sm text-amber-400/90">{error}</p>
      ) : null}
      {usersError ? (
        <p className="w-full text-sm text-amber-400/90">{usersError}</p>
      ) : null}
    </div>
  );
}
