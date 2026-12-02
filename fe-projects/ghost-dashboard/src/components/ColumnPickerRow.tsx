import { Columns3 } from "lucide-react";
import type { ColumnDef } from "../hooks/useColumnVisibility";

interface ColumnPickerRowProps {
  columns: readonly ColumnDef[];
  visibility: Record<string, boolean>;
  onToggle: (id: string) => void;
}

export function ColumnPickerRow({
  columns,
  visibility,
  onToggle,
}: ColumnPickerRowProps) {
  const visibleCount = columns.filter((c) => visibility[c.id] !== false).length;
  return (
    <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-cyan-500/10 pt-3">
      <div className="flex items-center gap-1.5 text-xs font-medium uppercase tracking-wider text-slate-500">
        <Columns3 className="h-3.5 w-3.5 text-cyan-500/70" aria-hidden />
        <span>Columns</span>
      </div>
      {columns.map((col) => {
        const checked = visibility[col.id] !== false;
        const onlyOneLeft = checked && visibleCount === 1;
        return (
          <label
            key={col.id}
            className="inline-flex cursor-pointer select-none items-center gap-1.5 text-xs text-slate-400 transition-colors hover:text-slate-200"
          >
            <input
              type="checkbox"
              className="rounded border-slate-600 bg-slate-950 text-cyan-500 focus:ring-cyan-500/40"
              checked={checked}
              disabled={onlyOneLeft}
              onChange={() => onToggle(col.id)}
              aria-label={`Show ${col.label} column`}
            />
            <span>{col.label}</span>
          </label>
        );
      })}
    </div>
  );
}
