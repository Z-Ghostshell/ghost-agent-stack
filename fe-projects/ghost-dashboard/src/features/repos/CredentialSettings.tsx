import { useEffect, useState } from "react";
import { Loader2, X } from "lucide-react";
import { gits } from "../../theme/gitsUi";
import {
  getAgentSecretsMasked,
  patchAgentEnv,
  postAgentSecrets,
} from "./repoApi";

export function CredentialSettings({
  agentId,
  open,
  onClose,
}: {
  agentId: string;
  open: boolean;
  onClose: () => void;
}) {
  const [token, setToken] = useState("");
  const [masked, setMasked] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setError(null);
    setToken("");
    setLoading(true);
    void getAgentSecretsMasked(agentId)
      .then((m) => {
        const v = m.GITHUB_TOKEN || m.GH_TOKEN;
        setMasked(v && v.length > 0 ? v : null);
      })
      .catch((e) => {
        setError(e instanceof Error ? e.message : String(e));
        setMasked(null);
      })
      .finally(() => setLoading(false));
  }, [open, agentId]);

  if (!open) return null;

  const save = async () => {
    const t = token.trim();
    if (!t) {
      setError("Enter a GitHub token");
      return;
    }
    setSaving(true);
    setError(null);
    try {
      try {
        await postAgentSecrets(agentId, { GITHUB_TOKEN: t });
      } catch (e) {
        const msg = e instanceof Error ? e.message : String(e);
        if (
          msg.includes("503") ||
          msg.toLowerCase().includes("not configured")
        ) {
          await patchAgentEnv(agentId, { GITHUB_TOKEN: t, GH_TOKEN: t });
        } else {
          throw e;
        }
      }
      setToken("");
      const m = await getAgentSecretsMasked(agentId).catch(
        () => ({}) as Record<string, string>,
      );
      const v = m.GITHUB_TOKEN || m.GH_TOKEN;
      setMasked(v && v.length > 0 ? v : "saved");
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4"
      role="dialog"
    >
      <div
        className={`${gits.card} relative w-full max-w-md border-cyan-500/25 p-4 shadow-xl`}
      >
        <button
          type="button"
          onClick={onClose}
          className="absolute right-3 top-3 rounded-lg p-1 text-slate-500 hover:bg-slate-800 hover:text-slate-300"
        >
          <X className="h-4 w-4" />
        </button>
        <h3 className="mb-1 text-sm font-semibold text-slate-100">
          GitHub credentials
        </h3>
        <p className="mb-3 text-xs text-slate-500">
          Token is stored encrypted when Ghost has{" "}
          <code className="text-slate-400">SESSION_SECRET</code> set; otherwise
          it is applied only to the running agent environment.
        </p>
        {loading ? (
          <div className="flex items-center gap-2 py-4 text-slate-400">
            <Loader2 className="h-4 w-4 animate-spin" />
            Loading…
          </div>
        ) : (
          <>
            {masked && (
              <p className="mb-2 font-mono text-xs text-slate-400">
                Saved: <span className="text-cyan-400/80">{masked}</span>
              </p>
            )}
            <label className="block text-xs text-slate-500">
              <span className={gits.hudLabel}>GitHub token (ghp_…)</span>
              <input
                type="password"
                autoComplete="off"
                value={token}
                onChange={(e) => setToken(e.target.value)}
                className={`${gits.input} mt-1 w-full`}
                placeholder="New token"
              />
            </label>
            {error && <p className="mt-2 text-xs text-red-300">{error}</p>}
            <div className="mt-4 flex justify-end gap-2">
              <button
                type="button"
                onClick={onClose}
                className={gits.btnGhostSm}
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={saving}
                onClick={() => void save()}
                className={`${gits.btnGhostSm} border-cyan-500/45 text-cyan-200`}
              >
                {saving ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  "Save"
                )}
              </button>
            </div>
          </>
        )}
      </div>
    </div>
  );
}
