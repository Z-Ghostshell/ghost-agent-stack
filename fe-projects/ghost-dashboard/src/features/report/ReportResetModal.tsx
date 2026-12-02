import { AlertTriangle } from "lucide-react";
import { gits } from "../../theme/gitsUi";

type ReportResetModalProps = {
  title: string;
  description: string;
  onCancel: () => void;
  onConfirm: () => void;
};

export function ReportResetModal({
  title,
  description,
  onCancel,
  onConfirm,
}: ReportResetModalProps) {
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center">
      <button
        type="button"
        className="absolute inset-0 bg-black/60"
        onClick={onCancel}
        aria-label="Dismiss"
      />
      <div
        className={`animate-fade-in relative mx-4 w-full max-w-sm p-6 ${gits.card}`}
        role="dialog"
        aria-labelledby="report-reset-title"
      >
        <div className="mb-3 flex items-center gap-3">
          <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-red-950/80 ring-1 ring-red-500/40">
            <AlertTriangle className="h-5 w-5 text-red-400" />
          </div>
          <h3
            id="report-reset-title"
            className="text-lg font-semibold text-slate-100"
          >
            {title}
          </h3>
        </div>
        <p className="mb-6 text-sm leading-relaxed text-slate-400">
          {description}
        </p>
        <div className="flex justify-end gap-3">
          <button
            type="button"
            onClick={onCancel}
            className="rounded-lg bg-slate-800/90 px-4 py-2 text-sm font-medium text-slate-200 transition-colors hover:bg-slate-700"
          >
            Cancel
          </button>
          <button
            type="button"
            onClick={onConfirm}
            className="rounded-lg bg-red-600 px-4 py-2 text-sm font-medium text-white transition-colors hover:bg-red-500"
          >
            Reset All Data
          </button>
        </div>
      </div>
    </div>
  );
}
