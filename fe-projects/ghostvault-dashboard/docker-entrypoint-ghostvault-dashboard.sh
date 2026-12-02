#!/bin/sh
# Runtime endpoint catalog for the shared multi-endpoint GhostVault dashboard deployment.
# JSON array of `{id,label,apiBaseUrl,wsBaseUrl?}` merged with build-time
# `VITE_GHOSTVAULT_DASHBOARD_ENDPOINTS` (runtime wins per `id`).
ENDPOINTS_JSON="${GHOSTVAULT_DASHBOARD_ENDPOINTS_JSON:-[]}"
if ! echo "$ENDPOINTS_JSON" | jq -e 'type == "array"' >/dev/null 2>&1; then
  echo "FATAL: GHOSTVAULT_DASHBOARD_ENDPOINTS_JSON is not a valid JSON array: $ENDPOINTS_JSON" >&2
  exit 1
fi

BASE="${GHOSTVAULT_DASHBOARD_ASSET_BASE:-/dashboard/}"
if [ "$BASE" = "/" ] || [ -z "$BASE" ]; then
  CONFIG="/usr/share/nginx/html/ghostvault-dashboard-config.js"
else
  B=$(echo "$BASE" | sed 's|/$||')
  mkdir -p "/usr/share/nginx/html${B}"
  CONFIG="/usr/share/nginx/html${B}/ghostvault-dashboard-config.js"
fi
echo "window.__GHOSTVAULT_DASHBOARD__ = $(jq -cn \
  --argjson eps "$ENDPOINTS_JSON" \
  '{endpoints: $eps}');" >"$CONFIG"

URL="${GHOSTVAULT_DASHBOARD_PUBLIC_URL:-http://localhost:5177/dashboard/}"
echo ""
echo "================================================================"
echo "  GhostVault Dashboard — open in your browser:"
echo "  ${URL}"
echo "================================================================"
echo ""
exec /docker-entrypoint.sh "$@"
