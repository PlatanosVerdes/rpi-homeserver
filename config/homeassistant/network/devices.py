"""Lists who is on the LAN and which of them are phones that do not belong to the house.

Prints {"count", "connected": [{"name", "mac", "ip", "since", "last", "status", "known", "guest"}],
"disconnected": [{"name", "mac", "last", "known"}], "guests": [name]}; status is "connected" or "idle".
Names come from KNOWN, {"<mac>": "<name>"} or {"<mac>": {"name": ..., "guest": true}}; a phone
missing there is a guest.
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
IDLE_AFTER_S = 180
# On the SD card, so it is only written when a device leaves.
LAST_SEEN = "/config/network_last_seen.json"
FORGET_UNKNOWN_AFTER_S = 30 * 86400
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


def describe(mac, vendor, known):
    """The device's name and whether it is a guest."""
    entry = known.get(mac, {"guest": is_phone(mac, vendor)})
    if isinstance(entry, str):
        entry = {"name": entry}
    return entry.get("name") or f"{vendor or 'Móvil'} ({mac[-5:]})", bool(entry.get("guest"))


def remember(last_seen, before, state, known, now):
    """last_seen, {mac: {"vendor", "last"}}, with the devices that have just left."""
    kept = {mac: seen for mac, seen in last_seen.items()
            if mac in known or now - seen["last"] < FORGET_UNKNOWN_AFTER_S}
    for mac in before.keys() - state.keys():
        kept[mac] = {"vendor": before[mac]["vendor"], "last": int(before[mac]["last"])}
    return kept


def report(state, known, last_seen, now):
    connected = []
    for mac, seen in state.items():
        name, guest = describe(mac, seen["vendor"], known)
        connected.append({"name": name, "mac": mac, "ip": seen["ip"], "since": int(seen["since"]),
                          "last": int(seen["last"]),
                          "status": "connected" if now - seen["last"] < IDLE_AFTER_S else "idle",
                          "known": mac in known, "guest": guest})
    connected.sort(key=lambda d: (not d["guest"], d["name"].lower()))
    disconnected = [{"name": describe(mac, seen["vendor"], known)[0], "mac": mac, "last": seen["last"],
                     "known": mac in known}
                    for mac, seen in last_seen.items() if mac not in state]
    disconnected.sort(key=lambda d: -d["last"])
    return {"count": len(connected), "connected": connected, "disconnected": disconnected,
            "guests": [d["name"] for d in connected if d["guest"]]}


def load(path, default):
    try:
        with open(path) as f:
            return json.load(f)
    except (FileNotFoundError, ValueError):
        return default


def save(path, value):
    with open(path + ".tmp", "w") as f:
        json.dump(value, f)
    os.replace(path + ".tmp", path)


def main(network):
    # A missing or broken list must fail: with an empty one every phone would be a guest.
    with open(KNOWN) as f:
        known = {mac.lower(): entry for mac, entry in json.load(f).items()}
    scan = subprocess.run(["nmap", "-sn", "-PR", "-n", "-T4", "--host-timeout", "5s", network],
                          capture_output=True, text=True, timeout=40, check=True)
    now = time.time()
    before = load(STATE, {})
    state = merge(before, parse(scan.stdout), now)
    save(STATE, state)
    remembered = load(LAST_SEEN, {})
    last_seen = remember(remembered, before, state, known, now)
    if last_seen != remembered:
        save(LAST_SEEN, last_seen)
    print(json.dumps(report(state, known, last_seen, now), ensure_ascii=False))


if __name__ == "__main__":
    main(sys.argv[1])
