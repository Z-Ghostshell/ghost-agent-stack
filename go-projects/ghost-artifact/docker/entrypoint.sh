#!/bin/bash
set -e

log() { echo "[$(date '+%Y-%m-%d %H:%M:%S')] $1"; }

mount_gcs() {
    local bucket="$1" mount_path="$2" mount_opts="$3" key_file="${4:-$GCP_KEY_FILE}"
    mkdir -p "$mount_path"

    local cmd="gcsfuse --implicit-dirs --key-file $key_file"
    [[ -n "$mount_opts" ]] && cmd="$cmd $mount_opts"
    cmd="$cmd $bucket $mount_path"

    log "Mounting GCS bucket '$bucket' at '$mount_path'..."
    $cmd

    local timeout=30 elapsed=0
    while ! mountpoint -q "$mount_path"; do
        sleep 1; elapsed=$((elapsed + 1))
        if [[ $elapsed -ge $timeout ]]; then
            log "ERROR: gcsfuse mount timed out after ${timeout}s"
            exit 1
        fi
    done
    log "GCS mount ready at $mount_path"
}

# ── Mount GCS via gcsfuse ──────────────────────────────────────
if [[ -n "$GCS_BUCKET" && -n "$GCP_KEY_FILE" ]]; then
    mount_gcs "$GCS_BUCKET" "${GCS_BUCKET_MOUNT_PATH:-/mnt/$GCS_BUCKET}" "${GCSFUSE_OPTIONS}"
else
    log "No GCS_BUCKET configured, skipping gcsfuse mount"
fi

# ── Mount additional GCS buckets (GCS_BUCKET_2 .. GCS_BUCKET_9) ──
for i in $(seq 2 9); do
    eval bucket="\$GCS_BUCKET_${i}"
    eval mount_path="\$GCS_BUCKET_MOUNT_PATH_${i}"
    eval key_file="\${GCP_KEY_FILE_${i}:-\$GCP_KEY_FILE}"
    eval opts="\$GCSFUSE_OPTIONS_${i}"
    if [[ -n "$bucket" && -n "$mount_path" && -n "$key_file" ]]; then
        mount_gcs "$bucket" "$mount_path" "$opts" "$key_file"
    fi
done

# ── Wait for sidecar containers (K8s pod startup ordering) ────
if [[ -n "$WAIT_FOR_SIDECAR" ]]; then
    IFS=: read -r sidecar_host sidecar_port <<< "$WAIT_FOR_SIDECAR"
    log "Waiting for sidecar at $sidecar_host:$sidecar_port..."
    timeout=${WAIT_FOR_SIDECAR_TIMEOUT:-60}; elapsed=0
    until curl -sf "http://$sidecar_host:$sidecar_port/healthz" > /dev/null 2>&1; do
        sleep 1; elapsed=$((elapsed + 1))
        if [[ $elapsed -ge $timeout ]]; then
            log "ERROR: sidecar at $sidecar_host:$sidecar_port not ready after ${timeout}s"
            exit 1
        fi
    done
    log "Sidecar ready at $sidecar_host:$sidecar_port (${elapsed}s)"
fi

exec "$@"
