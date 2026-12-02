#!/bin/sh
# Same key resolution as Ghost (cmd/ghost/main.go) — must match docker/.env.ghost.
# Legacy single-endpoint deployments (e.g. a dashboard sidecar baked into the Ghost pod) still set
# this and rely on it as the only admin key. The multi-endpoint shared deployment leaves it
# empty and stores per-endpoint keys in browser localStorage via the picker UI.
KEY="${LOCAL_GHOST_SERVER_ADMIN_KEY:-}"
[ -z "$KEY" ] && KEY="${GIS_ADMIN_API_KEY:-}"
[ -z "$KEY" ] && KEY="${VITE_GIS_ADMIN_KEY:-}"

# Endpoint catalog: JSON array of `{id,label,apiBaseUrl,wsBaseUrl?}` merged with the build-time
# `VITE_GIS_DASHBOARD_ENDPOINTS` defaults (runtime wins per `id`). Deployed images bake an empty
# build-time default, so this env is the authoritative catalog for the picker — each deployment
# owns its own list. Leaving it empty yields an empty catalog (empty picker), so always set it.
ENDPOINTS_JSON="${GIS_DASHBOARD_ENDPOINTS_JSON:-[]}"
# Validate up front so a malformed env var fails loud at boot instead of silently in the browser.
if ! echo "$ENDPOINTS_JSON" | jq -e 'type == "array"' >/dev/null 2>&1; then
  echo "FATAL: GIS_DASHBOARD_ENDPOINTS_JSON is not a valid JSON array: $ENDPOINTS_JSON" >&2
  exit 1
fi

BASE="${GIS_DASHBOARD_ASSET_BASE:-/}"
if [ "$BASE" = "/" ] || [ -z "$BASE" ]; then
  CONFIG="/usr/share/nginx/html/gis-dashboard-config.js"
else
  B=$(echo "$BASE" | sed 's|/$||')
  mkdir -p "/usr/share/nginx/html${B}"
  CONFIG="/usr/share/nginx/html${B}/gis-dashboard-config.js"
fi
echo "window.__GIS_DASHBOARD__ = $(jq -cn \
  --arg k "$KEY" \
  --argjson eps "$ENDPOINTS_JSON" \
  '{adminKey: $k, endpoints: $eps}');" >"$CONFIG"

# Print a visible URL before nginx starts (docker logs).
URL="${GIS_DASHBOARD_PUBLIC_URL:-http://localhost:5173}"
echo ""
echo "================================================================"
echo "  GIS Dashboard — open in your browser:"
echo "  ${URL}"
echo "================================================================"
echo ""
exec /docker-entrypoint.sh "$@"
