import { useCallback, useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { gits } from "../../theme/gitsUi";
import {
  listDevtoolsSecrets,
  type DevtoolsSecretRow,
} from "../config/secretsApi";

// A configured LLM router key acts as a fallback credential for every
// provider, so its presence alone satisfies the "engine can run models" check
// even when none of the per-provider keys are set.
const LLM_GLOBAL_KEYS = [
  "OPENAI_API_KEY",
  "ANTHROPIC_API_KEY",
  "GOOGLE_API_KEY",
  "LLM_ROUTER_API_KEY",
] as const;

const DISMISS_SESSION_KEY = "gis.llmSetupPromptDismissed";

function hasAnyGlobalLlmKey(rows: DevtoolsSecretRow[]): boolean {
  const globals = new Set(
    rows.filter((r) => r.scope === "global").map((r) => r.secret_key),
  );
  return LLM_GLOBAL_KEYS.some((k) => globals.has(k));
}

/**
 * On dashboard load, if no global LLM API keys are stored in devtools secrets, prompt to open Config → LLM Provider.
 */
export default function LlmSetupPromptModal() {
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);

  const check = useCallback(async () => {
    if (
      typeof sessionStorage !== "undefined" &&
      sessionStorage.getItem(DISMISS_SESSION_KEY) === "1"
    ) {
      return;
    }
    try {
      const rows = await listDevtoolsSecrets();
      if (hasAnyGlobalLlmKey(rows)) {
        return;
      }
      setOpen(true);
    } catch {
      // Missing admin key, network error, etc. — do not block the UI.
    }
  }, []);

  useEffect(() => {
    void check();
  }, [check]);

  const goToLlm = () => {
    setOpen(false);
    navigate("/config?tab=llm");
  };

  const dismiss = () => {
    setOpen(false);
    try {
      sessionStorage.setItem(DISMISS_SESSION_KEY, "1");
    } catch {
      /* ignore */
    }
  };

  if (!open) {
    return null;
  }

  return (
    <div className="fixed inset-0 z-[100] flex items-center justify-center bg-black/60 p-4 backdrop-blur-sm">
      <div
        className={`${gits.card} max-w-md p-6 shadow-2xl`}
        role="dialog"
        aria-modal="true"
        aria-labelledby="llm-setup-title"
      >
        <h2
          id="llm-setup-title"
          className="text-lg font-semibold text-slate-100"
        >
          LLM keys not configured
        </h2>
        <p className="mt-3 text-sm leading-relaxed text-slate-400">
          You haven&apos;t stored any LLM provider credential (
          <span className="font-mono text-slate-300">OPENAI_API_KEY</span>,{" "}
          <span className="font-mono text-slate-300">ANTHROPIC_API_KEY</span>,{" "}
          <span className="font-mono text-slate-300">GOOGLE_API_KEY</span>, or a{" "}
          <span className="font-mono text-slate-300">
            LLM_ROUTER_API_KEY
          </span>
          ) in global secrets yet. The engine needs at least one to run models —
          an LLM router key alone is enough, since it works as a fallback for
          every provider. You can also rely on container environment variables
          if you deploy that way.
        </p>
        <p className="mt-3 text-sm text-slate-500">
          Open Config → LLM Provider to add keys in the dashboard?
        </p>
        <div className="mt-6 flex flex-wrap justify-end gap-2">
          <button type="button" className={gits.btnGhostSm} onClick={dismiss}>
            Not now
          </button>
          <button type="button" className={gits.btnGhost} onClick={goToLlm}>
            Go to LLM Provider
          </button>
        </div>
      </div>
    </div>
  );
}
