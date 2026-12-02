import { useSearchParams } from "react-router-dom";
import { gits } from "../theme/gitsUi";
import { ActionEnvDebugTab } from "../features/debug/ActionEnvDebugTab";
import { PromptDebugTab } from "../features/debug/PromptDebugTab";
import { CursorCliDebugTab } from "../features/debug/CursorCliDebugTab";

export default function DebugPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const tabRaw = searchParams.get("tab");
  const tab: "llm" | "cursor-cli" | "action-env" =
    tabRaw === "cursor-cli"
      ? "cursor-cli"
      : tabRaw === "action-env"
        ? "action-env"
        : "llm";

  const setTab = (next: "llm" | "cursor-cli" | "action-env") => {
    const nextParams = new URLSearchParams(searchParams);
    if (next === "llm") {
      nextParams.delete("tab");
    } else {
      nextParams.set("tab", next);
    }
    setSearchParams(nextParams, { replace: true });
  };

  return (
    <div>
      <div className="mb-6">
        <h1 className={gits.pageTitle}>Debug</h1>
        <p className={gits.pageSub}>
          Prompt debug files — LLM traces under{" "}
          <code className="text-slate-400">llm/</code>, cursor-agent runs under{" "}
          <code className="text-slate-400">cursor-cli/</code>, and optional{" "}
          <strong className="text-amber-200/90">action-env</strong> on-disk
          bundles (DB slice + workspace capture).
        </p>
      </div>

      <div className="mb-6 inline-flex rounded-lg border border-slate-700/80 bg-slate-900/50 p-0.5">
        <button
          type="button"
          onClick={() => setTab("llm")}
          className={`rounded-md px-4 py-2 text-sm font-medium transition-colors ${
            tab === "llm"
              ? "bg-fuchsia-950/60 text-fuchsia-200"
              : "text-slate-400 hover:text-slate-200"
          }`}
        >
          LLM
        </button>
        <button
          type="button"
          onClick={() => setTab("cursor-cli")}
          className={`rounded-md px-4 py-2 text-sm font-medium transition-colors ${
            tab === "cursor-cli"
              ? "bg-cyan-950/60 text-cyan-200"
              : "text-slate-400 hover:text-slate-200"
          }`}
        >
          Cursor CLI
        </button>
        <button
          type="button"
          onClick={() => setTab("action-env")}
          className={`rounded-md px-4 py-2 text-sm font-medium transition-colors ${
            tab === "action-env"
              ? "bg-amber-950/50 text-amber-200"
              : "text-slate-400 hover:text-slate-200"
          }`}
        >
          Action-env
        </button>
      </div>

      {tab === "llm" && <PromptDebugTab />}
      {tab === "cursor-cli" && <CursorCliDebugTab />}
      {tab === "action-env" && <ActionEnvDebugTab />}
    </div>
  );
}
