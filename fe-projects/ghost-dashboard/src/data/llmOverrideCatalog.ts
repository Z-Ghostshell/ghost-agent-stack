/**
 * Curated provider + model IDs for the dashboard LLM Override UI.
 * Ghost registry keys are lowercase: gemini, openai, anthropic.
 */

export type LlmProviderId = "gemini" | "openai" | "anthropic";

export const LLM_PROVIDERS: { id: LlmProviderId; label: string }[] = [
  { id: "gemini", label: "Google Gemini" },
  { id: "openai", label: "OpenAI" },
  { id: "anthropic", label: "Anthropic" },
];

/** Default selection per provider (aligned with Ghost `config.DefaultModels` where applicable). */
export const DEFAULT_MODEL_BY_PROVIDER: Record<LlmProviderId, string> = {
  gemini: "gemini-3-flash-preview",
  openai: "gpt-5.4-mini",
  anthropic: "claude-sonnet-4-6",
};

/**
 * Common API-key-backed chat models (edit as the market moves).
 */
export const MODELS_BY_PROVIDER: Record<LlmProviderId, string[]> = {
  gemini: [
    "gemini-3.1-pro-preview",
    "gemini-3-flash-preview",
    "gemini-2.5-flash",
    "gemini-2.5-pro",
  ],
  openai: ["gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano"],
  anthropic: ["claude-sonnet-4-6", "claude-opus-4-6", "claude-haiku-4-5"],
};

export function normalizeProvider(p: string | undefined): LlmProviderId | "" {
  const s = (p ?? "").toLowerCase().trim();
  if (s === "gemini" || s === "openai" || s === "anthropic") return s;
  return "";
}
