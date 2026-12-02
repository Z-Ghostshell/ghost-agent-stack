# Build context: fe-projects/ghost-dashboard. Edge stack: VITE_DASHBOARD_BASE=/ghost/dashboard/ VITE_API_BASE_URL=/ghost
# Node image tag matches repo root `.tool-versions`; npm matches `package.json` (`packageManager` / `engines`).
FROM node:24.13-bookworm-slim AS build
RUN npm install -g npm@11.12.1
WORKDIR /app

COPY package.json package-lock.json .npmrc ./
RUN npm ci

COPY . .

# Standalone: VITE_DASHBOARD_BASE=/  VITE_API_BASE_URL empty (nginx proxies /api and /ws → ghost).
# Edge stack: VITE_DASHBOARD_BASE=/ghost/dashboard/  VITE_API_BASE_URL=/ghost
# Shared multi-endpoint deployment: leave VITE_API_BASE_URL empty and pass
#   VITE_GIS_DASHBOARD_ENDPOINTS='[{"id":"staging","label":"Staging","apiBaseUrl":"https://app.example.com/ghost"}, ...]'
# so the in-UI picker has defaults. Runtime `GIS_DASHBOARD_ENDPOINTS_JSON` on the deployment
# overrides per id (see docker-entrypoint-dashboard.sh).
ARG VITE_DASHBOARD_BASE=/
ARG VITE_API_BASE_URL=
ARG VITE_GIS_DASHBOARD_ENDPOINTS=
ENV VITE_DASHBOARD_BASE=$VITE_DASHBOARD_BASE
ENV VITE_API_BASE_URL=$VITE_API_BASE_URL
ENV VITE_GIS_DASHBOARD_ENDPOINTS=$VITE_GIS_DASHBOARD_ENDPOINTS

RUN npm run build

FROM nginx:1.30.1-alpine
RUN apk add --no-cache curl jq

ARG VITE_DASHBOARD_BASE=/
ENV GIS_DASHBOARD_ASSET_BASE=$VITE_DASHBOARD_BASE

COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
# BDIR must be a single path segment chain (no newlines). Bad Docker build-args once produced a
# literal "\\nVITE_API_BASE_URL=" directory under ghost/dashboard/.
RUN if [ -n "$VITE_DASHBOARD_BASE" ] && [ "$VITE_DASHBOARD_BASE" != "/" ]; then \
  BDIR=$(printf '%s' "$VITE_DASHBOARD_BASE" | sed 's|/$||' | tr -d '\r\n'); \
  mkdir -p "/usr/share/nginx/html${BDIR}" && \
  for f in index.html assets favicon.svg icons.svg gis-dashboard-config.js vad-web onnxruntime-web; do \
    if [ -e "/usr/share/nginx/html/$f" ]; then mv "/usr/share/nginx/html/$f" "/usr/share/nginx/html${BDIR}/"; fi; \
  done && \
  test -f "/usr/share/nginx/html${BDIR}/index.html" || (echo "gis dashboard: missing index.html under html${BDIR}/ (check build-args)" >&2; ls -la "/usr/share/nginx/html${BDIR}" 2>&1; exit 1); \
fi

COPY docker-entrypoint-dashboard.sh /docker-entrypoint-dashboard.sh
RUN chmod +x /docker-entrypoint-dashboard.sh

ENTRYPOINT ["/docker-entrypoint-dashboard.sh"]
CMD ["nginx", "-g", "daemon off;"]

EXPOSE 80
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD curl -sf http://127.0.0.1/healthz || exit 1
