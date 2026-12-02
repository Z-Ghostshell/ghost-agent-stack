import { Loader2, Trash2, X } from "lucide-react";
import { useEffect, useId, useState } from "react";
import { gits } from "../theme/gvUi";

type Props = {
  open: boolean;
  title: string;
  message: string;
  /** Delete stays disabled until the user types this string exactly. */
  confirmPhrase: string;
  deleting?: boolean;
  error?: string | null;
  onConfirm: () => void;
  onCancel: () => void;
};

export default function ConfirmDeleteDialog({
  open,
  title,
  message,
  confirmPhrase,
  deleting = false,
  error = null,
  onConfirm,
  onCancel,
}: Props) {
  const titleId = useId();
  const [typedPhrase, setTypedPhrase] = useState("");
  const phraseMatches = typedPhrase === confirmPhrase;

  useEffect(() => {
    if (open) setTypedPhrase("");
  }, [open, confirmPhrase]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !deleting) onCancel();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, deleting, onCancel]);

  if (!open) return null;

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/80 p-4 backdrop-blur-sm"
      role="presentation"
      onClick={() => {
        if (!deleting) onCancel();
      }}
    >
      <div
        className={`${gits.card} w-full max-w-md`}
        role="alertdialog"
        aria-modal="true"
        aria-labelledby={titleId}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between border-b border-cyan-500/15 px-4 py-3">
          <h2 id={titleId} className="text-sm font-medium text-slate-100">
            {title}
          </h2>
          <button
            type="button"
            className="rounded p-1 text-slate-400 hover:bg-slate-900/60 hover:text-cyan-300"
            onClick={onCancel}
            disabled={deleting}
            aria-label="Close"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="space-y-3 p-4">
          <p className="text-sm text-slate-300">{message}</p>
          <label className="block space-y-1.5">
            <span className="text-xs text-slate-400">
              Type{" "}
              <span className="font-mono text-slate-200">{confirmPhrase}</span>{" "}
              to confirm
            </span>
            <input
              type="text"
              className={`${gits.input} w-full font-mono`}
              value={typedPhrase}
              onChange={(e) => setTypedPhrase(e.target.value)}
              disabled={deleting}
              autoComplete="off"
              spellCheck={false}
              autoFocus
              aria-label={`Type ${confirmPhrase} to confirm delete`}
              onKeyDown={(e) => {
                if (e.key === "Enter" && phraseMatches && !deleting) {
                  e.preventDefault();
                  onConfirm();
                }
              }}
            />
          </label>
          {error ? (
            <p className="rounded-lg border border-amber-500/30 bg-amber-950/30 px-3 py-2 text-xs text-amber-100">
              {error}
            </p>
          ) : null}
        </div>

        <div className="flex justify-end gap-2 border-t border-cyan-500/15 px-4 py-3">
          <button
            type="button"
            className={gits.btnGhost}
            onClick={onCancel}
            disabled={deleting}
          >
            Cancel
          </button>
          <button
            type="button"
            className="rounded-lg border border-red-500/40 bg-red-950/50 px-4 py-2 text-sm font-medium text-red-100 hover:bg-red-900/50 disabled:opacity-50"
            onClick={onConfirm}
            disabled={deleting || !phraseMatches}
          >
            {deleting ? (
              <>
                <Loader2 className="mr-2 inline h-4 w-4 animate-spin" />
                Deleting…
              </>
            ) : (
              <>
                <Trash2 className="mr-2 inline h-4 w-4" />
                Delete
              </>
            )}
          </button>
        </div>
      </div>
    </div>
  );
}
