# Build context: fe-projects/ghostvault-dashboard.
# Edge stack: VITE_DASHBOARD_BASE=/dashboard/  VITE_API_BASE_URL=/api (nginx serves SPA; API on edge :8989).
# Shared multi-endpoint deployment: VITE_DASHBOARD_BASE=/dashboard/  VITE_API_BASE_URL empty;
#   VITE_GHOSTVAULT_DASHBOARD_ENDPOINTS from configs/dashboard/servers.yaml (runtime override via entrypoint).
# Node image tag matches repo root `.tool-versions`; npm matches `package.json` (`packageManager` / `engines`).
FROM node:24.13-bookworm-slim AS build
RUN npm install -g npm@11.12.1
WORKDIR /app

COPY package.json package-lock.json .npmrc ./
RUN npm ci

COPY . .

ARG VITE_DASHBOARD_BASE=/dashboard/
ARG VITE_API_BASE_URL=/api
ARG VITE_GHOSTVAULT_DASHBOARD_ENDPOINTS=
ARG VITE_GV_ADMIN_KEY=
ARG VITE_GV_TENANT_ID=
ENV VITE_DASHBOARD_BASE=$VITE_DASHBOARD_BASE
ENV VITE_API_BASE_URL=$VITE_API_BASE_URL
ENV VITE_GHOSTVAULT_DASHBOARD_ENDPOINTS=$VITE_GHOSTVAULT_DASHBOARD_ENDPOINTS
ENV VITE_GV_ADMIN_KEY=$VITE_GV_ADMIN_KEY
ENV VITE_GV_TENANT_ID=$VITE_GV_TENANT_ID

RUN npm run build

FROM nginx:1.30.1-alpine
RUN apk add --no-cache curl jq

ARG VITE_DASHBOARD_BASE=/dashboard/
ENV GHOSTVAULT_DASHBOARD_ASSET_BASE=$VITE_DASHBOARD_BASE

COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
RUN if [ -n "$VITE_DASHBOARD_BASE" ] && [ "$VITE_DASHBOARD_BASE" != "/" ]; then \
  BDIR=$(printf '%s' "$VITE_DASHBOARD_BASE" | sed 's|/$||' | tr -d '\r\n'); \
  mkdir -p "/usr/share/nginx/html${BDIR}" && \
  for f in index.html assets favicon.svg ghostvault-dashboard-config.js; do \
    if [ -e "/usr/share/nginx/html/$f" ]; then mv "/usr/share/nginx/html/$f" "/usr/share/nginx/html${BDIR}/"; fi; \
  done && \
  test -f "/usr/share/nginx/html${BDIR}/index.html" || (echo "ghostvault dashboard: missing index.html under html${BDIR}/" >&2; exit 1); \
fi

COPY docker-entrypoint-ghostvault-dashboard.sh /docker-entrypoint-ghostvault-dashboard.sh
RUN chmod +x /docker-entrypoint-ghostvault-dashboard.sh

ENTRYPOINT ["/docker-entrypoint-ghostvault-dashboard.sh"]
CMD ["nginx", "-g", "daemon off;"]

EXPOSE 80
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1/healthz >/dev/null || exit 1
