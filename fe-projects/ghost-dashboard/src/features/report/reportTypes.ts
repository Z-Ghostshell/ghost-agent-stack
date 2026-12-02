/** Shapes returned by Ghost `/api/report/token_usage` and `/api/report/tool_usage`. */

export interface TokenUsageEntry {
  agent_id: string;
  provider: string;
  model: string;
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  action_points: number;
  calls: number;
  llm_failures: number;
}

export interface TokenUsageTotals {
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  action_points: number;
  calls: number;
  llm_failures: number;
}

export interface TokenUsageWindow {
  agents: TokenUsageEntry[];
  totals: TokenUsageTotals;
}

export type WindowKey =
  "since_reboot" | "today" | "last_7_days" | "last_30_days" | "since_reset";

export type TokenUsageData = Record<WindowKey, TokenUsageWindow>;

export const WINDOW_OPTIONS: { key: WindowKey; label: string }[] = [
  { key: "since_reboot", label: "Since Reboot" },
  { key: "today", label: "Today" },
  { key: "last_7_days", label: "Last 7 Days" },
  { key: "last_30_days", label: "Last 30 Days" },
  { key: "since_reset", label: "All (Since Reset)" },
];

export interface ToolUsageEntry {
  tool_name: string;
  calls: number;
  output_bytes: number;
}

export interface ToolUsageTotals {
  calls: number;
  output_bytes: number;
  llm_failures: number;
}

export interface ToolUsageWindow {
  tools: ToolUsageEntry[];
  totals: ToolUsageTotals;
}

export type ToolUsageData = Record<WindowKey, ToolUsageWindow>;

export function emptyTokenTotals(): TokenUsageTotals {
  return {
    input_tokens: 0,
    output_tokens: 0,
    total_tokens: 0,
    action_points: 0,
    calls: 0,
    llm_failures: 0,
  };
}

export function fmt(n: number): string {
  return n.toLocaleString();
}

export function fmtBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}
