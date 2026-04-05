# Build context: this directory (gis/dashboard). Compose uses context ../dashboard from docker/.
# Node 24 + npm 11 (see package.json packageManager) so Docker matches local dev / .nvmrc.
FROM node:24-bookworm-slim AS build
RUN npm install -g npm@11.12.1
WORKDIR /app

COPY package.json package-lock.json ./
RUN npm ci

COPY . .
# Same name as ghostctl / gis/.env; Vite embeds the public API origin via VITE_API_BASE_URL.
ARG LOCAL_GHOST_SERVER_URL=
ENV VITE_API_BASE_URL=$LOCAL_GHOST_SERVER_URL

RUN npm run build

FROM nginx:1.27-alpine
RUN apk add --no-cache curl jq

COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
COPY docker-entrypoint-dashboard.sh /docker-entrypoint-dashboard.sh
RUN chmod +x /docker-entrypoint-dashboard.sh

ENTRYPOINT ["/docker-entrypoint-dashboard.sh"]
CMD ["nginx", "-g", "daemon off;"]

EXPOSE 80
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD curl -sf http://127.0.0.1/healthz || exit 1
