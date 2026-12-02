#!/usr/bin/env bash
# deploy.sh — build the quickdv image here and ship it to the remote host.
#
# The image embeds the TUI binary + every runtime dep, so the host only needs
# podman, the QSV render node, and the media path. Flow:
#
#   1. podman build here (layer-cached; fast when nothing changed).
#   2. podman save | ssh docker load — stream the image to the host.
#   3. scp the host launcher (quickdv) and chmod +x.
#
# Hash-gated: steps 2–3 run only when the podmanfile, the launcher, or the
# tui/ source changed (FORCE=1 to re-ship anyway). Standalone and idempotent.
#
# Requires a podman daemon on THIS machine (flow B builds locally, not on the
# host). See AGENTS.md for the no-remote-access-until-approved rule.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")" && pwd)"
source "$ROOT/deploy/config.sh" # HOST, REMOTE_DIR, IMAGE

if ! command -v podman >/dev/null 2>&1; then
  echo "Error: podman is not available on this machine — deploy.sh builds the" >&2
  echo "       image locally, so it needs a podman daemon." >&2
  exit 1
fi

remote_cmd() { ssh "$HOST" "$1"; }

# Content hash of everything the shipped image + launcher depend on
# (path-independent, so moving the checkout doesn't force a re-ship).
tui_hash="$(tar -C "$ROOT" --sort=name -cf - tui | sha256sum | cut -d' ' -f1)"
new_hash="$({
  cat "$ROOT/Dockerfile" "$ROOT/deploy/quickdv"
  echo "$tui_hash"
} | sha256sum | cut -d' ' -f1)"
old_hash="$(remote_cmd "cat '$REMOTE_DIR/.quickdv-deploy-hash' 2>/dev/null" || true)"

if [[ "$new_hash" == "$old_hash" && "${FORCE:-0}" != "1" ]]; then
  echo ">> Up to date (hash $new_hash); nothing to ship. (FORCE=1 to re-ship.)"
  exit 0
fi

echo ">> Building $IMAGE ..."
podman build -t "$IMAGE" "$ROOT"

echo ">> Shipping $IMAGE to $HOST (podman save | docker load) ..."
podman save "$IMAGE" | remote_cmd "docker load"

echo ">> Shipping launcher to $HOST:$REMOTE_DIR/quickdv ..."
scp "$ROOT/deploy/quickdv" "$HOST:$REMOTE_DIR/quickdv"
remote_cmd "chmod +x '$REMOTE_DIR/quickdv' && echo '$new_hash' > '$REMOTE_DIR/.quickdv-deploy-hash'"

echo ">> Deploy complete. On the host: quickdv <media-dir>"
