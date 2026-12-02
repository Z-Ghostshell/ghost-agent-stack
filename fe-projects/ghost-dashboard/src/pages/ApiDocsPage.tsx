import {
  ghostHttpSpecIntro,
  ghostHttpSpecSections,
  type SpecRow,
} from "../data/ghostHttpSpec";
import { getApiDisplayLabel } from "../config";
import { gits } from "../theme/gitsUi";

function methodClass(method: SpecRow["method"]): string {
  switch (method) {
    case "GET":
      return "bg-emerald-950/80 text-emerald-300 ring-1 ring-emerald-500/35";
    case "POST":
      return "bg-sky-950/80 text-sky-300 ring-1 ring-sky-500/35";
    case "PUT":
      return "bg-amber-950/80 text-amber-300 ring-1 ring-amber-500/35";
    case "DELETE":
      return "bg-rose-950/80 text-rose-300 ring-1 ring-rose-500/35";
    case "WS":
      return "bg-violet-950/80 text-violet-300 ring-1 ring-violet-500/35";
    case "SSE":
      return "bg-indigo-950/80 text-indigo-300 ring-1 ring-indigo-500/35";
    default:
      return "bg-slate-800/80 text-slate-300 ring-1 ring-slate-600/50";
  }
}

export default function ApiDocsPage() {
  const baseLabel = getApiDisplayLabel();

  return (
    <div>
      <div className="mb-6">
        <h1 className={gits.pageTitle}>Ghost API</h1>
        <p className={gits.pageSub}>
          HTTP (and WebSocket) reference for the GitS engine. Paths below are
          relative to the configured API base:{" "}
          <span className="font-mono text-cyan-500/90">{baseLabel}</span>.
        </p>
      </div>

      <section className={`${gits.card} mb-8 p-5`}>
        <h2 className="text-lg font-semibold text-slate-100">
          {ghostHttpSpecIntro.title}
        </h2>
        <ul className="mt-3 list-disc space-y-2 pl-5 text-sm text-slate-400">
          {ghostHttpSpecIntro.body.map((p) => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      </section>

      <div className="space-y-10">
        {ghostHttpSpecSections.map((section) => (
          <section key={section.title}>
            <h2 className="mb-1 text-lg font-semibold text-slate-100">
              {section.title}
            </h2>
            {section.description ? (
              <p className="mb-3 text-sm text-slate-500">
                {section.description}
              </p>
            ) : null}
            <div className={`${gits.card} overflow-x-auto`}>
              <table className="w-full min-w-[32rem] text-left text-sm">
                <thead>
                  <tr className={gits.tableHead}>
                    <th className="whitespace-nowrap px-4 py-3">Method</th>
                    <th className="px-4 py-3">Path</th>
                    <th className="px-4 py-3">Notes</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-800/90">
                  {section.rows.map((row) => (
                    <tr
                      key={`${row.method} ${row.path}`}
                      className="align-top hover:bg-cyan-950/20"
                    >
                      <td className="whitespace-nowrap px-4 py-2.5">
                        <span
                          className={`inline-flex rounded-md px-2 py-0.5 font-mono text-xs font-semibold ${methodClass(row.method)}`}
                        >
                          {row.method}
                        </span>
                      </td>
                      <td className="px-4 py-2.5 font-mono text-cyan-200/90">
                        {row.path}
                      </td>
                      <td className="px-4 py-2.5 text-slate-400">
                        {row.note ?? "—"}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>
        ))}
      </div>
    </div>
  );
}
