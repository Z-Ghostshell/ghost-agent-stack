import {
  getSelectedApiBase,
  getSelectedEndpoint,
} from "./features/endpoint/endpointStore";

/**
 * API path prefix without trailing slash. Empty = same-origin `/v1` (Vite proxy to gvsvd).
 *
 * The base comes from the user-selected endpoint stored in `endpointStore`. Build-time
 * `VITE_API_BASE_URL` is still honoured as a fallback so legacy single-endpoint deploys
 * (where the dashboard ships embedded next to gvsvd) keep working without a picker.
 */
export function getApiBase(): string {
  const selected = getSelectedApiBase();
  if (selected !== "") return selected;
  // Selected endpoint is same-origin OR nothing selected yet → fall back to the build-time hint.
  const raw = import.meta.env.VITE_API_BASE_URL as string | undefined;
  if (raw == null || raw === "") return "";
  return raw.replace(/\/$/, "");
}

export function getApiDisplayLabel(): string {
  const ep = getSelectedEndpoint();
  if (ep) return ep.label;
  const b = getApiBase();
  return b === "" ? "same-origin (/v1 → proxy)" : b;
}
