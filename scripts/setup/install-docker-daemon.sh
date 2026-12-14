#!/bin/bash
# Install /etc/docker/daemon.json from config/docker/daemon.json; called from apply.sh.
# Only reloads: a restart stops every container, so keys that need one are reported, not applied.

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

needs_restart=$(sudo cat "$DST" 2>/dev/null | python3 -c '
import json, sys
reloadable = {"debug", "labels", "live-restore", "max-concurrent-downloads",
              "max-concurrent-uploads", "max-download-attempts", "default-runtime",
              "runtimes", "authorization-plugins", "insecure-registries",
              "registry-mirrors", "shutdown-timeout"}
try:
    old = json.load(sys.stdin)
except ValueError:
    old = {}
new = json.load(open(sys.argv[1]))
print(" ".join(sorted(k for k in old.keys() | new.keys()
                      if old.get(k) != new.get(k) and k not in reloadable)))
' "$SRC")

sudo install -o root -g root -m 644 "$SRC" "$DST"
sudo systemctl reload docker
echo "daemon.json installed and reloaded"
if [[ -n "$needs_restart" ]]; then
    echo "WARNING: $needs_restart only apply after 'sudo systemctl restart docker', which stops every container" >&2
fi
