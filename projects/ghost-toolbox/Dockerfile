# syntax=docker/dockerfile:1
# Build from repository root:
#   docker build -f projects/ghost-toolbox/Dockerfile .
# Buildkit reads projects/ghost-toolbox/Dockerfile.dockerignore (symlink to
# go-projects/ghost/docker/ghost-build.dockerignore) automatically.
#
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

# Stage 2: Build toolbox-server binary
FROM golang:1.25-bookworm AS builder

WORKDIR /src/go-projects/ghost
COPY go-libs/cloudlog /src/go-libs/cloudlog
COPY go-libs/vaultcrypto /src/go-libs/vaultcrypto
COPY go-projects/ghost/go.mod go-projects/ghost/go.sum ./
RUN go mod download
COPY go-projects/ghost/ .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" -o /toolbox-server ./cmd/toolbox-server

# Stage 3: Final image — devtools toolbox (multi-agent sandbox)
FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    bash \
    ca-certificates \
    chromium \
    curl \
    git \
    fuse \
    python3 \
    util-linux \
    build-essential \
    libssl-dev \
    zlib1g-dev \
    libbz2-dev \
    libreadline-dev \
    libsqlite3-dev \
    libffi-dev \
    liblzma-dev \
    && rm -rf /var/lib/apt/lists/*

COPY --from=builder /toolbox-server /usr/local/bin/toolbox-server
COPY --from=gcsfuse-installer /usr/bin/gcsfuse /usr/bin/gcsfuse
COPY go-projects/ghost/docker/entrypoint.sh /usr/local/bin/entrypoint.sh
COPY go-projects/ghost/docker/devtools-entrypoint.sh /usr/local/bin/devtools-entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh /usr/local/bin/devtools-entrypoint.sh

# Create the 'agents' group with a fixed GID so it matches across containers
# (artifact-system uses the same GID for group-writable bare repos).
RUN groupadd --gid 1500 agents \
    && mkdir -p /workspace /opt/toolchain

# Allow gcsfuse mounts to be accessed by per-agent users.
RUN echo "user_allow_other" >> /etc/fuse.conf

# Bare repos at /mnt/repos are owned by root but agent sandbox runs under
# per-agent UIDs.  safe.directory MUST be in system config — git ignores it
# from env vars and -c flags for security.
RUN git config --system --add safe.directory '*'

# Install mise globally to /opt/toolchain.
ENV MISE_DATA_DIR="/opt/toolchain/mise"
ENV MISE_CACHE_DIR="/opt/toolchain/mise/cache"
ENV MISE_CONFIG_DIR="/opt/toolchain/mise"
ENV PATH="/opt/toolchain/mise/shims:${PATH}"

RUN for attempt in 1 2 3; do \
      curl -fsSL https://mise.jdx.dev/install.sh | MISE_INSTALL_PATH="/usr/local/bin/mise" bash \
      && break || { echo "mise install attempt $attempt failed, retrying in 10s..."; sleep 10; }; \
    done && mise --version

COPY go-projects/ghost/toolbox/devtools/mise.toml /opt/toolchain/mise/config.toml
# Drop mise/aube download caches after install — they are not needed at runtime
# and were contributing hundreds of MB to the published image.
RUN mise install && mise reshim \
    && rm -rf \
      /opt/toolchain/mise/cache \
      /root/.cache/aube \
      /root/.local/share/aube \
      /tmp/*

# GitHub CLI — official .deb so `gh` is always at /usr/bin/gh (reliable for sandbox PATH:
# /opt/toolchain/mise/shims:…:/usr/local/bin:/usr/bin:/bin). Version kept in sync with
# former mise "github-cli" pin when possible.
ARG GH_CLI_VERSION=2.87.3
RUN set -eux; \
    ARCH="$(dpkg --print-architecture)"; \
    case "$ARCH" in \
      amd64) DL_ARCH=amd64 ;; \
      arm64) DL_ARCH=arm64 ;; \
      *) echo "unsupported arch for gh: $ARCH" >&2; exit 1 ;; \
    esac; \
    curl -fsSL -o /tmp/gh.deb \
      "https://github.com/cli/cli/releases/download/v${GH_CLI_VERSION}/gh_${GH_CLI_VERSION}_linux_${DL_ARCH}.deb"; \
    apt-get update; \
    apt-get install -y --no-install-recommends /tmp/gh.deb; \
    rm -f /tmp/gh.deb; \
    rm -rf /var/lib/apt/lists/*; \
    gh --version

# Cursor Agent CLI install mode (build-args):
#   CURSOR_AGENT_INSTALL=pinned  — direct lab tarball (default, reproducible; set CURSOR_AGENT_VERSION)
#   CURSOR_AGENT_INSTALL=official — curl https://cursor.com/install | bash (tracks latest; may 403)
ARG CURSOR_AGENT_INSTALL=pinned
ARG CURSOR_AGENT_VERSION=2026.03.20-44cb435
RUN set -eux; \
    if [ "${CURSOR_AGENT_INSTALL}" = "official" ]; then \
      curl https://cursor.com/install -fsS | bash; \
      CURSOR_SRC="$(find /root/.local/share/cursor-agent/versions -maxdepth 1 -mindepth 1 -type d 2>/dev/null | head -1)"; \
      if [ -n "${CURSOR_SRC}" ]; then \
        mv "${CURSOR_SRC}" /opt/toolchain/cursor-agent; \
        ln -sf /opt/toolchain/cursor-agent/cursor-agent /usr/local/bin/agent; \
        echo "Cursor agent (official installer) -> /opt/toolchain/cursor-agent"; \
      else \
        echo "ERROR: cursor agent not found after official install" >&2; \
        exit 1; \
      fi; \
      rm -rf /root/.local/share/cursor-agent /root/.local/bin/agent /root/.local/bin/cursor-agent; \
    elif [ "${CURSOR_AGENT_INSTALL}" = "pinned" ]; then \
      ARCH="$(uname -m)"; \
      case "$ARCH" in \
        x86_64|amd64) CURSOR_ARCH=x64 ;; \
        aarch64|arm64) CURSOR_ARCH=arm64 ;; \
        *) echo "Unsupported architecture for Cursor agent: $ARCH" >&2; exit 1 ;; \
      esac; \
      URL="https://downloads.cursor.com/lab/${CURSOR_AGENT_VERSION}/linux/${CURSOR_ARCH}/agent-cli-package.tar.gz"; \
      mkdir -p /opt/toolchain/cursor-agent; \
      curl -fSL "$URL" | tar --strip-components=1 -xzf - -C /opt/toolchain/cursor-agent; \
      ln -sf /opt/toolchain/cursor-agent/cursor-agent /usr/local/bin/agent; \
      echo "Cursor agent ${CURSOR_AGENT_VERSION} (${CURSOR_ARCH}) -> /opt/toolchain/cursor-agent"; \
    else \
      echo "CURSOR_AGENT_INSTALL must be 'official' or 'pinned', got: ${CURSOR_AGENT_INSTALL}" >&2; \
      exit 1; \
    fi

COPY go-projects/ghost/toolbox/devtools/bin/ /usr/local/bin/

# PATH passed to per-agent sandbox processes by toolbox-server (see
# sandboxEnv in cmd/toolbox-server/sandbox.go). Mise shims include python3,
# pnpm, claude-code, and other toolchain tools.
ENV TOOLCHAIN_PATH="/opt/toolchain/mise/shims"

WORKDIR /toolbox

ENTRYPOINT ["/usr/local/bin/devtools-entrypoint.sh"]
EXPOSE 9090
HEALTHCHECK --interval=5s --timeout=3s --retries=3 \
    CMD curl -f http://localhost:9090/healthz || exit 1
