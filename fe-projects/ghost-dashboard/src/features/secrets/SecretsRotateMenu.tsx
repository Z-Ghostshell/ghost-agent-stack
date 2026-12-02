import { useCallback, useState } from "react";
import { KeyRound } from "lucide-react";
import { api } from "../../api/client";
import { ghostPaths } from "../../api/ghostPaths";

type ReencryptResult = {
  reencrypted: number;
  skipped: number;
  undecryptable: {
    id?: string;
    scope?: string;
    secret_key?: string;
    agent_id?: string;
    team_id?: string;
    error: string;
  }[];
};

export function SecretsRotateMenu({ compact }: { compact?: boolean }) {
  const [busy, setBusy] = useState(false);

  const run = useCallback(async () => {
    if (
      !confirm(
        "Re-encrypt all devtools secrets with the current SESSION_SECRET?\n\nRows encrypted under SESSION_SECRET_PREVIOUS will be rewritten. Undecryptable rows are reported but not deleted.",
      )
    ) {
      return;
    }
    setBusy(true);
    const res = await api.post<ReencryptResult>(
      ghostPaths.adminSecretsReencrypt(),
    );
    setBusy(false);
    if (!res.success) {
      window.alert(res.error || "Request failed");
      return;
    }
    const data = res.data;
    const n = data?.reencrypted ?? 0;
    const skipped = data?.skipped ?? 0;
    const bad = data?.undecryptable?.length ?? 0;
    let msg = `Done. Re-encrypted ${n} row(s), skipped ${skipped}.`;
    if (bad > 0) {
      const lines = (data?.undecryptable ?? [])
        .slice(0, 5)
        .map((r) => `- ${r.secret_key || r.id || "?"}: ${r.error}`)
        .join("\n");
      msg += `\n\n${bad} row(s) still undecryptable:\n${lines}`;
      if (bad > 5) msg += `\n…and ${bad - 5} more`;
    }
    window.alert(msg);
  }, []);

  return (
    <button
      type="button"
      disabled={busy}
      className={
        compact
          ? `flex h-9 w-9 items-center justify-center rounded-lg border text-amber-200/90 transition-colors ${
              busy
                ? "border-amber-500/20 bg-amber-950/20 opacity-60"
                : "border-amber-500/25 bg-amber-950/30 hover:border-amber-400/40 hover:bg-amber-950/50"
            }`
          : `w-full rounded-lg border px-3 py-2 text-left text-xs font-medium transition-colors ${
              busy
                ? "border-amber-500/20 bg-amber-950/20 text-amber-200/70 opacity-60"
                : "border-amber-500/25 bg-amber-950/25 text-amber-100/95 hover:border-amber-400/35 hover:bg-amber-950/40"
            }`
      }
      onClick={() => void run()}
      title="Re-encrypt secrets after SESSION_SECRET rotation"
    >
      <span className={compact ? "" : "inline-flex items-center gap-2"}>
        <KeyRound className={compact ? "h-4 w-4" : "h-3.5 w-3.5 shrink-0"} />
        {!compact && (
          <span>{busy ? "Re-encrypting…" : "Rotate / re-encrypt secrets"}</span>
        )}
      </span>
    </button>
  );
}
