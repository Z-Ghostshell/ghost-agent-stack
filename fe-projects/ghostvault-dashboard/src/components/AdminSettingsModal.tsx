import { useEffect, useId, useRef, useState } from "react";
import { getStoredBearer, setStoredBearer } from "../api/client";
import { useTenant } from "../context/tenantContext";
import { gits } from "../theme/gvUi";

type Props = {
  open: boolean;
  onClose: () => void;
};

function maskKey(raw: string): string {
  const t = raw.trim();
  if (t.length <= 12) return "••••••••";
  return `${t.slice(0, 8)}…${t.slice(-4)}`;
}

export default function AdminSettingsModal({ open, onClose }: Props) {
  const titleId = useId();
  const dialogRef = useRef<HTMLDivElement>(null);
  const [keyDraft, setKeyDraft] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const { reloadTenants, hasAdminKey } = useTenant();

  useEffect(() => {
    if (!open) return;
    setKeyDraft(getStoredBearer() ?? "");
    setErr(null);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  useEffect(() => {
    if (open) dialogRef.current?.focus();
  }, [open]);

  if (!open) return null;

  const save = async () => {
    const v = keyDraft.trim();
    if (!v) {
      setErr("Admin API key is required (GV_ADMIN_KEY).");
      return;
    }
    setStoredBearer(v);
    setErr(null);
    await reloadTenants();
    onClose();
  };

  return (
    <div
      className="fixed inset-0 z-[200] flex items-center justify-center bg-black/75 p-4 backdrop-blur-md"
      role="presentation"
      onClick={() => onClose()}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        className={`${gits.card} w-full max-w-lg p-6`}
        onClick={(e) => e.stopPropagation()}
      >
        <h2 id={titleId} className="text-xl font-semibold text-slate-100">
          Admin API key
        </h2>
        <p className="mt-2 text-sm text-slate-400">
          Backend admin token for{" "}
          <code className="text-slate-500">/v1/admin</code> and tenant
          management. Same value as{" "}
          <code className="text-slate-500">GV_ADMIN_KEY</code> on gvsvd (e.g.{" "}
          <code className="text-slate-500">dev-vault-admin-key-change-me</code>
          ).
        </p>

        {hasAdminKey ? (
          <p className="mt-3 font-mono text-xs text-cyan-300/80">
            Current: {maskKey(getStoredBearer() ?? "")}
          </p>
        ) : null}

        {err ? (
          <div className={`mt-4 ${gits.configErrBanner}`}>{err}</div>
        ) : null}

        <label className="mt-4 block">
          <span className={gits.hudLabel}>GV_ADMIN_KEY</span>
          <input
            type="password"
            autoComplete="off"
            value={keyDraft}
            onChange={(e) => setKeyDraft(e.target.value)}
            placeholder="dev-vault-admin-key-change-me"
            className={`mt-2 w-full ${gits.input} font-mono text-xs`}
          />
        </label>

        <div className="mt-6 flex justify-end gap-2">
          <button type="button" onClick={onClose} className={gits.btnGhostSm}>
            Cancel
          </button>
          <button
            type="button"
            onClick={() => void save()}
            className={gits.btnGhost}
          >
            Save
          </button>
        </div>

        <details className="mt-6 border-t border-slate-800/80 pt-4">
          <summary className="cursor-pointer text-xs text-slate-500 hover:text-slate-400">
            Vault session login (legacy, hidden)
          </summary>
          <p className="mt-2 text-xs text-slate-600">
            Per-user vault unlock is not used in GhostVault v2. Document uploads
            use a minted per-user API key under the selected tenant user.
          </p>
        </details>
      </div>
    </div>
  );
}
