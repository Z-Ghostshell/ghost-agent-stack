import { Eraser } from "lucide-react";
import { NavLink } from "react-router-dom";

const base =
  "flex items-center gap-2 rounded-lg border px-3 py-2 text-left text-xs font-medium transition-colors";

export function ResetMenu({ compact }: { compact?: boolean }) {
  return (
    <NavLink
      to="/danger"
      className={({ isActive }) =>
        compact
          ? `flex h-9 w-9 items-center justify-center rounded-lg border text-red-300/90 transition-colors ${
              isActive
                ? "border-red-400/50 bg-red-950/50 text-red-200"
                : "border-red-500/25 bg-red-950/30 hover:border-red-400/40 hover:bg-red-950/50"
            }`
          : `w-full ${base} ${
              isActive
                ? "border-red-400/40 bg-red-950/45 text-red-100"
                : "border-red-500/20 bg-red-950/20 text-red-200/90 hover:border-red-400/35 hover:bg-red-950/35"
            }`
      }
    >
      <Eraser className={compact ? "h-4 w-4" : "h-3.5 w-3.5 shrink-0"} />
      {!compact && <span>Reset data</span>}
    </NavLink>
  );
}
