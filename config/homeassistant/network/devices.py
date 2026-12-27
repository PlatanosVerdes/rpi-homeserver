"""Lists who is on the LAN and which of them are phones that do not belong to the house.

Prints {"count", "connected": [{"name", "ip", "since", "known", "guest"}], "guests": [name]}. Names
come from KNOWN, {"<mac>": "<name>"} or {"<mac>": {"name": ..., "guest": true}}; a phone missing
there is a guest.
"""

import json
import os
import re
import subprocess
import sys
import time

KNOWN = "/config/network_devices.json"
# In memory: it is rewritten on every scan and appdata is on the SD card.
STATE = "/dev/shm/network_devices.json"
# A sleeping phone skips scans, so it counts as connected until it has been silent this long.
AWAY_AFTER_S = 900
PHONE_MAKERS = ("apple", "samsung", "xiaomi", "huawei", "honor", "oppo", "oneplus", "vivo", "realme",
                "motorola", "google", "nothing", "sony", "zte", "tcl")

HOST = re.compile(r"Nmap scan report for (\S+)")
MAC = re.compile(r"MAC Address: (\S+) \((.*)\)")


def parse(output):
    """nmap's text output as {mac: (ip, vendor)}; the scanning host has no MAC and is left out."""
    found, ip = {}, None
    for line in output.splitlines():
        if match := HOST.search(line):
            ip = match[1]
        elif match := MAC.search(line):
            found[match[1].lower()] = (ip, "" if match[2] == "Unknown" else match[2])
    return found


def merge(state, found, now):
    merged = {mac: seen for mac, seen in state.items() if now - seen["last"] < AWAY_AFTER_S}
    for mac, (ip, vendor) in found.items():
        since = merged.get(mac, {}).get("since", now)
        merged[mac] = {"ip": ip, "vendor": vendor, "since": since, "last": now}
    return merged


def is_phone(mac, vendor):
    # Phones join with a random address, which has the "locally administered" bit set.
    random_address = bool(int(mac[:2], 16) & 2)
    return random_address or vendor.lower().startswith(PHONE_MAKERS)


def report(state, known):
    connected = []
    for mac, seen in state.items():
        entry = known.get(mac, {"guest": is_phone(mac, seen["vendor"])})
        if isinstance(entry, str):
            entry = {"name": entry}
        name = entry.get("name") or f"{seen['vendor'] or 'Móvil'} ({mac[-5:]})"
        connected.append({"name": name, "ip": seen["ip"], "since": int(seen["since"]),
                          "known": mac in known,
                          "guest": bool(entry.get("guest"))})
    connected.sort(key=lambda d: (not d["guest"], d["name"].lower()))
    return {"count": len(connected), "connected": connected,
            "guests": [d["name"] for d in connected if d["guest"]]}


def load(path, default):
    try:
        with open(path) as f:
            return json.load(f)
    except (FileNotFoundError, ValueError):
        return default


def main(network):
    # A missing or broken list must fail: with an empty one every phone would be a guest.
    with open(KNOWN) as f:
        known = {mac.lower(): entry for mac, entry in json.load(f).items()}
    scan = subprocess.run(["nmap", "-sn", "-PR", "-n", "-T4", "--host-timeout", "5s", network],
                          capture_output=True, text=True, timeout=40, check=True)
    state = merge(load(STATE, {}), parse(scan.stdout), time.time())
    with open(STATE + ".tmp", "w") as f:
        json.dump(state, f)
    os.replace(STATE + ".tmp", STATE)
    print(json.dumps(report(state, known), ensure_ascii=False))


if __name__ == "__main__":
    main(sys.argv[1])
