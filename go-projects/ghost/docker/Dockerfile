# Ghost HTTP API image — build from repository root (cloudlog / vaultcrypto replaces):
#   docker build -f go-projects/ghost/docker/Dockerfile .
# Buildkit reads go-projects/ghost/docker/Dockerfile.dockerignore automatically.
#
# EXPOSE 2368 — same port as local `ghost` and docker-compose `ghost` services so the
# dashboard (Vite dev server or static build) can use http://localhost:2368 without
# remapping. At runtime set GIS_ADMIN_CORS_ORIGINS for the dashboard origin; set
# LOCAL_GHOST_SERVER_ADMIN_KEY (or legacy GIS_ADMIN_API_KEY) from docker/.env.ghost
# so the dashboard can send X-Admin-Key for /api/* and /api/secrets.
#
# The repository root `Dockerfile` is a symlink to this file.

# Stage 1: Install gcsfuse (used when GCS_BUCKET env var is set at runtime)
FROM ubuntu:22.04 AS gcsfuse-installer
RUN apt-get update && apt-get install -y lsb-release curl gnupg fuse \
    && export GCSFUSE_REPO=gcsfuse-$(lsb_release -c -s) \
    && echo "deb [signed-by=/usr/share/keyrings/cloud.google.asc] https://packages.cloud.google.com/apt $GCSFUSE_REPO main" \
       | tee /etc/apt/sources.list.d/gcsfuse.list \
    && curl https://packages.cloud.google.com/apt/doc/apt-key.gpg \
       | tee /usr/share/keyrings/cloud.google.asc \
    && apt-get update && apt-get install -y gcsfuse \
    && apt-get clean && rm -rf /var/lib/apt/lists/*

# Stage 2: Build Ghost binaries
FROM golang:1.25-bookworm AS builder

WORKDIR /src/go-projects/ghost
COPY go-libs/cloudlog /src/go-libs/cloudlog
COPY go-libs/vaultcrypto /src/go-libs/vaultcrypto
COPY go-projects/ghost/go.mod go-projects/ghost/go.sum ./
RUN go mod download
COPY go-projects/ghost/ .
RUN CGO_ENABLED=1 GOOS=linux go build -trimpath -ldflags "-s -w" -o /ghost ./cmd/ghost \
    && CGO_ENABLED=1 GOOS=linux go build -trimpath -ldflags "-s -w" -o /ghostctl ./cmd/ghostctl

# Stage 3: Final image
FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    bash \
    curl \
    git \
    fuse \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY --from=builder /ghost /app/ghost
COPY --from=builder /ghostctl /app/ghostctl
COPY --from=builder /src/go-projects/ghost/toolbox/devtools/toolbox.yaml /app/toolbox/devtools/toolbox.yaml
COPY --from=gcsfuse-installer /usr/bin/gcsfuse /usr/bin/gcsfuse
COPY go-projects/ghost/docker/entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh

EXPOSE 2368

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
CMD ["/app/ghost"]
