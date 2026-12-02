import { Building2, Check, Loader2, Pencil, Trash2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import {
  createAdminTenant,
  deleteAdminTenant,
  patchAdminTenant,
} from "../api/ghostvault";
import type { Tenant } from "../api/types";
import { useTenant } from "../context/tenantContext";
import { gits } from "../theme/gvUi";

const DEFAULT_QUOTA_GIB = 5;
const DEFAULT_RETENTION = 10;
const DEFAULT_ADMIN_HANDLE = "admin";

function gibToBytes(gib: number): number {
  return Math.round(gib * 1024 ** 3);
}

function bytesToGib(bytes: number): string {
  return (bytes / 1024 ** 3).toFixed(2);
}

export default function TenantsPage() {
  const {
    tenants,
    tenantId,
    setTenantId,
    loading,
    error: loadError,
    hasAdminKey,
    reloadTenants,
  } = useTenant();

  const [newName, setNewName] = useState("");
  const [newQuotaGib, setNewQuotaGib] = useState(String(DEFAULT_QUOTA_GIB));
  const [newRetention, setNewRetention] = useState(String(DEFAULT_RETENTION));
  const [newAdminHandle, setNewAdminHandle] = useState(DEFAULT_ADMIN_HANDLE);

  const [editId, setEditId] = useState<string | null>(null);
  const [editQuotaGib, setEditQuotaGib] = useState("");
  const [editRetention, setEditRetention] = useState("");

  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [msg, setMsg] = useState<string | null>(null);
  const [mintedKey, setMintedKey] = useState<string | null>(null);

  const clearFeedback = () => {
    setErr(null);
    setMsg(null);
    setMintedKey(null);
  };

  const create = async () => {
    const name = newName.trim();
    if (!name) {
      setErr("Tenant name is required.");
      return;
    }
    const quotaGib = Number(newQuotaGib);
    const retention = Number(newRetention);
    if (!Number.isFinite(quotaGib) || quotaGib <= 0) {
      setErr("Quota must be a positive number (GiB).");
      return;
    }
    if (!Number.isFinite(retention) || retention < 1) {
      setErr("Retention keep-last-n must be at least 1.");
      return;
    }
    setBusy(true);
    clearFeedback();
    try {
      const res = await createAdminTenant({
        name,
        quota_bytes: gibToBytes(quotaGib),
        retention_keep_last_n: Math.floor(retention),
        admin_user_handle: newAdminHandle.trim() || DEFAULT_ADMIN_HANDLE,
      });
      setNewName("");
      setTenantId(res.tenant.ID);
      setMintedKey(res.admin_api_key);
      setMsg(
        `Created tenant “${res.tenant.Name}” with admin user “${res.admin_user.Handle}”.`,
      );
      await reloadTenants();
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Create failed");
    } finally {
      setBusy(false);
    }
  };

  const startEdit = (t: Tenant) => {
    clearFeedback();
    setEditId(t.ID);
    setEditQuotaGib(bytesToGib(t.QuotaBytes));
    setEditRetention(String(t.RetentionKeepLastN));
  };

  const saveEdit = async () => {
    if (!editId) return;
    const quotaGib = Number(editQuotaGib);
    const retention = Number(editRetention);
    if (!Number.isFinite(quotaGib) || quotaGib <= 0) {
      setErr("Quota must be a positive number (GiB).");
      return;
    }
    if (!Number.isFinite(retention) || retention < 1) {
      setErr("Retention keep-last-n must be at least 1.");
      return;
    }
    setBusy(true);
    clearFeedback();
    try {
      await patchAdminTenant(editId, {
        quota_bytes: gibToBytes(quotaGib),
        retention_keep_last_n: Math.floor(retention),
      });
      setMsg("Tenant updated.");
      setEditId(null);
      await reloadTenants();
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Update failed");
    } finally {
      setBusy(false);
    }
  };

  const remove = async (t: Tenant) => {
    if (
      !window.confirm(
        `Soft-delete tenant “${t.Name}”? Documents and users remain until purged by ops.`,
      )
    ) {
      return;
    }
    setBusy(true);
    clearFeedback();
    try {
      await deleteAdminTenant(t.ID);
      if (tenantId === t.ID) setTenantId(null);
      setMsg(`Deleted tenant “${t.Name}”.`);
      if (editId === t.ID) setEditId(null);
      await reloadTenants();
    } catch (e) {
      setErr(e instanceof Error ? e.message : "Delete failed");
    } finally {
      setBusy(false);
    }
  };

  const activateTenant = useCallback(
    (id: string) => {
      setTenantId(id);
      setMsg("Active tenant updated for Inject and Collections.");
    },
    [setTenantId],
  );

  useEffect(() => {
    if (!msg?.includes("Active tenant")) return;
    const t = window.setTimeout(() => setMsg(null), 4000);
    return () => window.clearTimeout(t);
  }, [msg]);

  return (
    <div>
      <h1 className={gits.pageTitle}>Tenants</h1>
      <p className={`mt-1 ${gits.pageSub}`}>
        Create and configure gvsvd tenants (quota, retention). Requires cluster{" "}
        <code className="text-slate-500">GV_ADMIN_KEY</code>.
      </p>

      {!hasAdminKey ? (
        <div className={`mt-6 ${gits.configErrBanner}`}>
          Set the admin API key in the header (GV_ADMIN_KEY) to manage tenants.
        </div>
      ) : null}

      <div className={`${gits.card} mt-6 space-y-4 p-6`}>
        <h2 className="text-sm font-semibold text-cyan-200/90">
          Create tenant
        </h2>
        <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-4">
          <label className="md:col-span-2">
            <span className={gits.hudLabel}>Name</span>
            <input
              type="text"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              placeholder="my-project"
              className={`mt-2 w-full ${gits.input}`}
            />
          </label>
          <label>
            <span className={gits.hudLabel}>Quota (GiB)</span>
            <input
              type="number"
              min={0.1}
              step={0.1}
              value={newQuotaGib}
              onChange={(e) => setNewQuotaGib(e.target.value)}
              className={`mt-2 w-full ${gits.input}`}
            />
          </label>
          <label>
            <span className={gits.hudLabel}>Retention (versions)</span>
            <input
              type="number"
              min={1}
              step={1}
              value={newRetention}
              onChange={(e) => setNewRetention(e.target.value)}
              className={`mt-2 w-full ${gits.input}`}
            />
          </label>
          <label className="md:col-span-2">
            <span className={gits.hudLabel}>First admin user handle</span>
            <input
              type="text"
              value={newAdminHandle}
              onChange={(e) => setNewAdminHandle(e.target.value)}
              placeholder={DEFAULT_ADMIN_HANDLE}
              className={`mt-2 w-full ${gits.input}`}
            />
          </label>
        </div>
        <button
          type="button"
          disabled={busy || !hasAdminKey || !newName.trim()}
          onClick={() => void create()}
          className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/40 bg-cyan-950/50 px-4 py-2 text-sm text-cyan-100 hover:bg-cyan-950/70 disabled:opacity-50"
        >
          {busy ? (
            <Loader2 className="h-4 w-4 animate-spin" />
          ) : (
            <Building2 className="h-4 w-4" />
          )}
          Create tenant
        </button>
      </div>

      {(loadError || err || msg) && (
        <div
          className={`mt-4 ${
            loadError || err
              ? gits.configErrBanner
              : "rounded-lg border border-emerald-500/30 bg-emerald-950/30 px-4 py-3 text-sm text-emerald-100"
          }`}
        >
          {loadError || err || msg}
        </div>
      )}

      {mintedKey ? (
        <div className={`mt-4 ${gits.configErrBanner} border-amber-400/40`}>
          <p className="font-medium text-amber-100">
            Admin API key (shown once — copy now)
          </p>
          <code className="mt-2 block break-all font-mono text-xs text-amber-50/90">
            {mintedKey}
          </code>
        </div>
      ) : null}

      {editId ? (
        <div className={`${gits.card} mt-6 space-y-4 p-6`}>
          <h2 className="text-sm font-semibold text-cyan-200/90">
            Edit tenant
          </h2>
          <div className="flex flex-wrap items-end gap-4">
            <label className="min-w-[8rem]">
              <span className={gits.hudLabel}>Quota (GiB)</span>
              <input
                type="number"
                min={0.1}
                step={0.1}
                value={editQuotaGib}
                onChange={(e) => setEditQuotaGib(e.target.value)}
                className={`mt-2 w-full ${gits.input}`}
              />
            </label>
            <label className="min-w-[8rem]">
              <span className={gits.hudLabel}>Retention (versions)</span>
              <input
                type="number"
                min={1}
                step={1}
                value={editRetention}
                onChange={(e) => setEditRetention(e.target.value)}
                className={`mt-2 w-full ${gits.input}`}
              />
            </label>
            <button
              type="button"
              disabled={busy}
              onClick={() => void saveEdit()}
              className="inline-flex items-center gap-2 rounded-lg border border-cyan-500/40 bg-cyan-950/50 px-4 py-2 text-sm text-cyan-100 hover:bg-cyan-950/70 disabled:opacity-50"
            >
              {busy ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Check className="h-4 w-4" />
              )}
              Save
            </button>
            <button
              type="button"
              disabled={busy}
              onClick={() => setEditId(null)}
              className={gits.btnGhostSm}
            >
              Cancel
            </button>
          </div>
        </div>
      ) : null}

      <div className={`${gits.card} mt-6 overflow-x-auto p-0`}>
        {loading ? (
          <p className="p-6 text-sm text-slate-500">Loading tenants…</p>
        ) : (
          <table className="w-full min-w-[40rem] text-left text-sm">
            <thead className={gits.tableHead}>
              <tr>
                <th className="px-3 py-2">Name</th>
                <th className="px-3 py-2">ID</th>
                <th className="px-3 py-2">Quota</th>
                <th className="px-3 py-2">Retention</th>
                <th className="px-3 py-2">Created</th>
                <th className="px-3 py-2" />
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/80">
              {tenants.map((t) => {
                const active = t.ID === tenantId;
                return (
                  <tr key={t.ID} className={gits.tableRow}>
                    <td className="px-3 py-2 font-medium text-slate-200">
                      {t.Name}
                      {active ? (
                        <span className="ml-2 rounded border border-cyan-500/35 bg-cyan-950/50 px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-cyan-300/90">
                          active
                        </span>
                      ) : null}
                    </td>
                    <td className="px-3 py-2 font-mono text-xs text-slate-500">
                      {t.ID}
                    </td>
                    <td className="px-3 py-2 text-slate-300">
                      {bytesToGib(t.QuotaBytes)} GiB
                    </td>
                    <td className="px-3 py-2 text-slate-300">
                      {t.RetentionKeepLastN}
                    </td>
                    <td className="px-3 py-2 text-slate-400">
                      {new Date(t.CreatedAt).toLocaleString()}
                    </td>
                    <td className="px-3 py-2">
                      <div className="flex flex-wrap justify-end gap-2">
                        {!active ? (
                          <button
                            type="button"
                            disabled={busy}
                            onClick={() => activateTenant(t.ID)}
                            className="text-xs text-cyan-400/90 hover:text-cyan-300"
                          >
                            Use
                          </button>
                        ) : null}
                        <button
                          type="button"
                          disabled={busy}
                          onClick={() => startEdit(t)}
                          className="inline-flex items-center gap-1 text-xs text-slate-400 hover:text-slate-200"
                        >
                          <Pencil className="h-3.5 w-3.5" />
                          Edit
                        </button>
                        <button
                          type="button"
                          disabled={busy}
                          onClick={() => void remove(t)}
                          className="inline-flex items-center gap-1 text-xs text-rose-400/90 hover:text-rose-300"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                          Delete
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              })}
              {tenants.length === 0 ? (
                <tr>
                  <td
                    colSpan={6}
                    className="px-3 py-8 text-center text-slate-500"
                  >
                    No tenants yet. Create one above.
                  </td>
                </tr>
              ) : null}
            </tbody>
          </table>
        )}
      </div>
    </div>
  );
}
