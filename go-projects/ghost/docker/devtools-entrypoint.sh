#!/usr/bin/env bash
# Starts toolbox-server with a fixed workspace volume root (--workdir /mnt/workspace).
# Per-world and per-agent paths come from Ghost on each /exec and /workspace/* request
# (composite agent key world_id/agent_id and absolute AGENT_WORKSPACE / workdir).
set -euo pipefail

export WORKSPACE_ROOT="${WORKSPACE_ROOT:-/mnt/workspace}"

exec /usr/local/bin/entrypoint.sh toolbox-server \
  --port 9090 \
  --workdir /mnt/workspace \
  --multi-agent \
  --shared-readonly /mnt/shared-readonly
