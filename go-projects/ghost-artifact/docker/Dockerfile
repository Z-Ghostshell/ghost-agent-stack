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

# Stage 2: Build artifact-server binary
FROM golang:1.25-bookworm AS builder

WORKDIR /src/go-projects/ghost-artifact
COPY go-libs/cloudlog /src/go-libs/cloudlog
COPY go-projects/ghost-artifact/go.mod go-projects/ghost-artifact/go.sum ./
RUN go mod download
COPY go-projects/ghost-artifact/ .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /artifact-server ./cmd/artifact-server

# Stage 3: Final image
FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    git \
    fuse \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY --from=builder /artifact-server /app/artifact-server
COPY --from=gcsfuse-installer /usr/bin/gcsfuse /usr/bin/gcsfuse
COPY go-projects/ghost-artifact/docker/entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh

RUN groupadd --gid 1500 agents \
    && mkdir -p /mnt/repos

EXPOSE 2369

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
CMD ["/app/artifact-server"]
