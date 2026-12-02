import { AlertTriangle } from "lucide-react";
import { useEffect, useState } from "react";
import { gits } from "../theme/gitsUi";

type DestructiveAckModalProps = {
  open: boolean;
  title: string;
  description: string;
  /** Checkbox label (e.g. "I understand this cannot be undone"). */
  ackLabel: string;
  confirmLabel: string;
  busy?: boolean;
  onCancel: () => void;
  onConfirm: () => void;
};

export function DestructiveAckModal({
  open,
  title,
  description,
  ackLabel,
  confirmLabel,
  busy = false,
  onCancel,
  onConfirm,
}: DestructiveAckModalProps) {
  const [ack, setAck] = useState(false);

  useEffect(() => {
    if (open) setAck(false);
  }, [open]);

  if (!open) return null;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center">
      <button
        type="button"
        className="absolute inset-0 bg-black/60"
        onClick={busy ? undefined : onCancel}
        aria-label="Dismiss"
        disabled={busy}
      />
      <div
        className={`animate-fade-in relative mx-4 w-full max-w-md p-6 ${gits.card}`}
        role="dialog"
        aria-labelledby="destructive-ack-title"
        aria-modal="true"
      >
        <div className="mb-3 flex items-center gap-3">
          <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-red-950/80 ring-1 ring-red-500/40">
            <AlertTriangle className="h-5 w-5 text-red-400" />
          </div>
          <h3
            id="destructive-ack-title"
            className="text-lg font-semibold text-slate-100"
          >
            {title}
          </h3>
        </div>
        <p className="mb-4 text-sm leading-relaxed text-slate-400">
          {description}
        </p>
        <label className="mb-6 flex cursor-pointer items-start gap-3 text-sm text-slate-300">
          <input
            type="checkbox"
            className="mt-0.5 h-4 w-4 shrink-0 rounded border-slate-600 bg-slate-900 text-red-600 focus:ring-red-500/40"
            checked={ack}
            onChange={(e) => setAck(e.target.checked)}
            disabled={busy}
          />
          <span>{ackLabel}</span>
        </label>
        <div className="flex justify-end gap-3">
          <button
            type="button"
            onClick={onCancel}
            disabled={busy}
            className="rounded-lg bg-slate-800/90 px-4 py-2 text-sm font-medium text-slate-200 transition-colors hover:bg-slate-700 disabled:opacity-50"
          >
            Cancel
          </button>
          <button
            type="button"
            onClick={onConfirm}
            disabled={!ack || busy}
            className="rounded-lg bg-red-600 px-4 py-2 text-sm font-medium text-white transition-colors hover:bg-red-500 disabled:cursor-not-allowed disabled:opacity-40"
          >
            {busy ? "Working…" : confirmLabel}
          </button>
        </div>
      </div>
    </div>
  );
}
