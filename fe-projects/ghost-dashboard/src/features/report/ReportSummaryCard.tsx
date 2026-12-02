import { gits } from "../../theme/gitsUi";

export function ReportSummaryCard({
  label,
  value,
}: {
  label: string;
  value: string;
}) {
  return (
    <div className={`${gits.card} p-4`}>
      <p className={`mb-1 ${gits.hudLabel}`}>{label}</p>
      <p className="text-xl font-bold tabular-nums text-slate-100">{value}</p>
    </div>
  );
}
