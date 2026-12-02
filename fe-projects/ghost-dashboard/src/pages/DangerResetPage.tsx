import { useCallback, useState } from "react";
import { api } from "../api/client";
import { ghostPaths } from "../api/ghostPaths";
import { DestructiveAckModal } from "../components/DestructiveAckModal";
import { gits } from "../theme/gitsUi";

type ResetKind = "knowledge" | "tasks" | "agents" | "memory" | null;

const ackLabel = "I understand this action cannot be undone.";

const copy: Record<
  Exclude<ResetKind, null>,
  {
    title: string;
    description: string;
    confirm: string;
    path: string;
    label: string;
  }
> = {
  knowledge: {
    label: "Wipe all knowledge",
    title: "Wipe all knowledge?",
    description:
      "This permanently deletes every knowledge row and all access grants in the database. Agents will lose shared context from knowledge until new entries are created.",
    confirm: "Wipe knowledge",
    path: ghostPaths.adminResetKnowledge(),
  },
  tasks: {
    label: "Wipe all tasks",
    title: "Wipe all tasks?",
    description:
      "This permanently removes every task row from the database (hard delete), including finished and cancelled tasks. This is not the same as cancelling tasks one by one.",
    confirm: "Wipe tasks",
    path: ghostPaths.adminResetTasks(),
  },
  agents: {
    label: "Remove dynamic agents",
    title: "Remove all dynamic agents?",
    description:
      "This deletes runtime-created agents and any agent not listed in your current world YAML (e.g. leftover roles after you changed the manifest). Agents whose ids still appear under agents: in the world config are kept.",
    confirm: "Remove dynamic agents",
    path: ghostPaths.adminResetAgents(),
  },
  memory: {
    label: "Wipe all agent memories",
    title: "Wipe all agent memories?",
    description:
      "This permanently deletes every memory row in the database for all agents. Agent records and learned skills are unchanged. Running agents may still hold in-process caches until restarted.",
    confirm: "Wipe all memories",
    path: ghostPaths.adminResetMemory(),
  },
};

export default function DangerResetPage() {
  const [modalKind, setModalKind] = useState<ResetKind>(null);
  const [busy, setBusy] = useState(false);

  const closeModal = useCallback(() => {
    if (!busy) setModalKind(null);
  }, [busy]);

  const runConfirm = useCallback(async () => {
    if (!modalKind) return;
    const cfg = copy[modalKind];
    setBusy(true);
    const res = await api.post<{ deleted?: number; agent_ids?: string[] }>(
      cfg.path,
    );
    setBusy(false);
    if (!res.success) {
      window.alert(res.error || "Request failed");
      return;
    }
    const d = res.data as { deleted?: number; agent_ids?: string[] } | null;
    const n = d && typeof d.deleted === "number" ? d.deleted : 0;
    window.alert(`Done. Removed ${n} record(s).`);
    setModalKind(null);
  }, [modalKind]);

  const modalCfg = modalKind ? copy[modalKind] : null;

  return (
    <div className="space-y-6">
      <div>
        <div className="font-mono text-[10px] font-semibold uppercase tracking-wider text-red-400/80">
          Danger
        </div>
        <h1 className="mt-1 text-2xl font-semibold tracking-tight text-slate-100">
          Data reset
        </h1>
        <p className="mt-2 max-w-2xl text-sm leading-relaxed text-slate-400">
          Irreversible database operations. Each action opens a confirmation
          dialog. Use only when you understand the impact.
        </p>
      </div>

      <div className={`${gits.card} max-w-xl border-red-500/15 p-5`}>
        <div className="flex flex-col gap-2">
          {(Object.keys(copy) as Exclude<ResetKind, null>[]).map((key) => (
            <button
              key={key}
              type="button"
              className="w-full rounded-lg border border-red-500/25 bg-red-950/35 px-3 py-2.5 text-left text-sm font-medium text-red-100/95 transition-colors hover:border-red-400/40 hover:bg-red-950/55"
              onClick={() => setModalKind(key)}
            >
              {copy[key].label}
            </button>
          ))}
        </div>
      </div>

      {modalCfg && (
        <DestructiveAckModal
          open={modalKind !== null}
          title={modalCfg.title}
          description={modalCfg.description}
          ackLabel={ackLabel}
          confirmLabel={modalCfg.confirm}
          busy={busy}
          onCancel={closeModal}
          onConfirm={() => void runConfirm()}
        />
      )}
    </div>
  );
}
