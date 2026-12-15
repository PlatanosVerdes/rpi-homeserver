#!/bin/bash
# Install /etc/docker/daemon.json from config/docker/daemon.json; called from apply.sh.
# Never reloads or restarts Docker: on 29.x a reload leaves host-gateway unresolved for every container
# created after it, and a restart stops every container. The file takes effect on the next restart.

set -euo pipefail

PROJECT_DIR="${PROJECT_DIR:-$HOME/rpi-homeserver}"
SRC="$PROJECT_DIR/config/docker/daemon.json"
DST="/etc/docker/daemon.json"

[[ -f "$SRC" ]] || { echo "no config at $SRC, skipping"; exit 0; }
command -v dockerd >/dev/null || { echo "no dockerd on this host, skipping"; exit 0; }

if sudo cmp -s "$SRC" "$DST" 2>/dev/null; then
    echo "daemon.json already up to date"
    exit 0
fi

python3 -c 'import json, sys; json.load(open(sys.argv[1]))' "$SRC" ||
    { echo "WARNING: $SRC is not valid JSON, not installed" >&2; exit 1; }

sudo install -o root -g root -m 644 "$SRC" "$DST"
echo "WARNING: daemon.json installed; it applies after 'sudo systemctl restart docker', which stops every container" >&2
