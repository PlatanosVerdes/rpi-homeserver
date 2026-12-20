#!/bin/bash
# Keep USB_STORAGE_QUIRKS from .env in the kernel command line, as usb-storage.quirks=<value>.
#
# usb-storage is built into the Raspberry Pi kernel, so a modprobe.d option is never read: the
# command line is the only place for it, and it is lost with the SD card like anything in /boot.
# Unset, nothing is touched. Only that one parameter is managed, the rest of the line is left as it
# is. Never reboots: the change applies on the next boot. Called from scripts/deploy/apply.sh.

set -euo pipefail

PROJECT_DIR="${PROJECT_DIR:-$HOME/rpi-homeserver}"
ENV_FILE="$PROJECT_DIR/.env"

quirks=""
[[ -f "$ENV_FILE" ]] && quirks=$(grep -E '^USB_STORAGE_QUIRKS=' "$ENV_FILE" | tail -1 | cut -d= -f2- | tr -d '"'"'"' ' || true)
if [[ -z "$quirks" ]]; then
    echo "USB_STORAGE_QUIRKS not set, skipping"
    exit 0
fi
if [[ ! "$quirks" =~ ^[0-9a-fA-F]{4}:[0-9a-fA-F]{4}:[a-z]+(,[0-9a-fA-F]{4}:[0-9a-fA-F]{4}:[a-z]+)*$ ]]; then
    echo "USB_STORAGE_QUIRKS=$quirks is not vid:pid:flags[,...], skipping"
    exit 1
fi

cmdline=/boot/firmware/cmdline.txt
[[ -f "$cmdline" ]] || cmdline=/boot/cmdline.txt
if [[ ! -f "$cmdline" ]]; then
    echo "no cmdline.txt found, skipping"
    exit 0
fi

current=$(head -n 1 "$cmdline")
wanted="usb-storage.quirks=$quirks"
if [[ " $current " == *" $wanted "* ]]; then
    echo "$wanted already in $cmdline"
    exit 0
fi

new=$(sed -E 's/(^| )usb-storage\.quirks=[^ ]*//g; s/ +$//' <<< "$current")
new="$new $wanted"
# The firmware reads exactly one line and a broken root= leaves the Pi unbootable, so check before writing.
if [[ "$new" != *"root="* ]]; then
    echo "refusing to write $cmdline: the result has no root= parameter"
    exit 1
fi

sudo cp "$cmdline" "$cmdline.bak"
printf '%s\n' "$new" | sudo tee "$cmdline.new" >/dev/null
sudo mv "$cmdline.new" "$cmdline"
sync
echo "set $wanted in $cmdline (backup in $cmdline.bak); applies on the next reboot"
