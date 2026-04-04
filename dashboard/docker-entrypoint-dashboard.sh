#!/bin/sh
# Same key resolution as Ghost (cmd/ghost/main.go) — must match docker/.env.ghost.
KEY="${LOCAL_GHOST_SERVER_ADMIN_KEY:-}"
[ -z "$KEY" ] && KEY="${GIS_ADMIN_API_KEY:-}"
[ -z "$KEY" ] && KEY="${VITE_GIS_ADMIN_KEY:-}"
CONFIG="/usr/share/nginx/html/gis-dashboard-config.js"
echo "window.__GIS_DASHBOARD__ = $(jq -cn --arg k "$KEY" '{adminKey: $k}');" >"$CONFIG"

# Print a visible URL before nginx starts (docker logs).
URL="${GIS_DASHBOARD_PUBLIC_URL:-http://localhost:5173}"
echo ""
echo "================================================================"
echo "  GIS Dashboard — open in your browser:"
echo "  ${URL}"
echo "================================================================"
echo ""
exec /docker-entrypoint.sh "$@"
