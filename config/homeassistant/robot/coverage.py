"""Finds the parts of the rooms a dreame_vacuum pass left out that the robot usually cleans.

--since <epoch>: compares the newest history map, per room and per mode (vacuum or mop), with the
passes before it and prints {"ready", "mode", "zones": [[x0, y0, x1, y1]], "rooms", "m2"}; ready is
false until the history map can be downloaded. --bootstrap: learns from the history the robot keeps.
"""

import argparse
import gzip
import json
import os
import sys
import urllib.request

import numpy as np
from scipy import ndimage

HA = "http://127.0.0.1:8123"
SECRETS = "/config/secrets.yaml"
STATE = "/config/robot_coverage/reference.npz"
VACUUM = ""

GRID_MM = 50
ORIGIN_MM = (-10000, -10000)
SHAPE = (400, 400)
ROBOT_RADIUS_MM = 175
# Each pass weighs a fifth, so the reference follows the last five or so passes.
REFERENCE_WEIGHT = 0.2
USUALLY_COVERED = 0.5
MIN_MISSED_M2 = 0.3
ZONE_MARGIN_MM = 250
START_MARGIN_S = 120


def token():
    with open(SECRETS) as f:
        for line in f:
            key, _, value = line.partition(":")
            if key.strip() == "robot_coverage_token":
                return value.strip().strip("'\"")
    sys.exit("robot_coverage_token missing from secrets.yaml")


def get(path, auth):
    request = urllib.request.Request(HA + path, headers={"Authorization": f"Bearer {auth}"})
    with urllib.request.urlopen(request, timeout=20) as response:
        body = response.read()
        if response.headers.get("Content-Encoding") == "gzip":
            body = gzip.decompress(body)
        return json.loads(body)


def history(auth):
    """Passes, newest first; the position + 1 is the index of the history map."""
    attributes = get(f"/api/states/sensor.{VACUUM}_cleaning_history", auth)["attributes"]
    return [v for v in attributes.values() if isinstance(v, dict) and "timestamp" in v]


def history_map(index, auth):
    try:
        return get(f"/api/camera_history_map_proxy/camera.{VACUUM}_map?index={index}&data=1", auth)
    except OSError:
        return None


def mode_of(entry):
    return "mop" if entry.get("mop_pad") == "Installed" else "sweep"


def rooms_and_coverage(data):
    left, top, _, _, width, height, grid = data["size"][:7]
    if grid != GRID_MM:
        raise ValueError(f"unexpected grid {grid}")
    ox, oy = (left - ORIGIN_MM[0]) // GRID_MM, (top - ORIGIN_MM[1]) // GRID_MM
    rooms = {}
    for room, runs in data["data"].items():
        mask = np.zeros(SHAPE, bool)
        for x, y, n in zip(runs[0::3], runs[1::3], runs[2::3]):
            mask[oy + y, ox + x:ox + x + n] = True
        rooms[int(room)] = mask

    trail = np.zeros(SHAPE, bool)
    for part in data.get("path") or []:
        points = np.array(part[1:], float).reshape(-1, 2)
        for (x0, y0), (x1, y1) in zip(points[:-1], points[1:]):
            steps = max(int(np.hypot(x1 - x0, y1 - y0) / (GRID_MM / 2)), 1)
            xs = ((np.linspace(x0, x1, steps + 1) - ORIGIN_MM[0]) / GRID_MM).astype(int)
            ys = ((np.linspace(y0, y1, steps + 1) - ORIGIN_MM[1]) / GRID_MM).astype(int)
            inside = (xs >= 0) & (xs < SHAPE[1]) & (ys >= 0) & (ys < SHAPE[0])
            trail[ys[inside], xs[inside]] = True
    r = ROBOT_RADIUS_MM // GRID_MM + 1
    yy, xx = np.ogrid[-r:r + 1, -r:r + 1]
    disc = (xx * xx + yy * yy) * GRID_MM * GRID_MM <= ROBOT_RADIUS_MM * ROBOT_RADIUS_MM
    return rooms, ndimage.binary_dilation(trail, structure=disc)


def load_reference():
    if not os.path.exists(STATE):
        return {}
    with np.load(STATE) as stored:
        return {key: stored[key].astype(np.float32) for key in stored.files}


def save_reference(reference):
    os.makedirs(os.path.dirname(STATE), exist_ok=True)
    tmp = STATE + ".tmp.npz"
    np.savez_compressed(tmp, **{key: value.astype(np.float16) for key, value in reference.items()})
    os.replace(tmp, STATE)


def learn(reference, key, room_mask, covered):
    seen = covered & room_mask
    if key not in reference:
        reference[key] = seen.astype(np.float32)
    else:
        reference[key] = reference[key] * (1 - REFERENCE_WEIGHT) + seen * REFERENCE_WEIGHT


def missed_zones(reference, key, room_mask, covered):
    if key not in reference:
        return [], 0.0
    missed = (reference[key] >= USUALLY_COVERED) & room_mask & ~covered
    labels, _ = ndimage.label(missed)
    cell_m2 = (GRID_MM / 1000) ** 2
    ys_room, xs_room = np.nonzero(room_mask)
    zones, total = [], 0.0
    for i, (ys, xs) in enumerate(ndimage.find_objects(labels), 1):
        area = float((labels[ys, xs] == i).sum()) * cell_m2
        if area < MIN_MISSED_M2:
            continue
        total += area
        margin = ZONE_MARGIN_MM // GRID_MM
        x0, x1 = max(xs.start - margin, xs_room.min()), min(xs.stop + margin, xs_room.max() + 1)
        y0, y1 = max(ys.start - margin, ys_room.min()), min(ys.stop + margin, ys_room.max() + 1)
        zones.append([ORIGIN_MM[0] + x0 * GRID_MM, ORIGIN_MM[1] + y0 * GRID_MM,
                      ORIGIN_MM[0] + x1 * GRID_MM, ORIGIN_MM[1] + y1 * GRID_MM])
    return zones, round(total, 2)


def usable(entry, data):
    return (data and data.get("path") and entry.get("completed")
            and not data.get("zone_cleaning") and data.get("active_segments"))


def bootstrap(auth):
    reference = {}
    entries = history(auth)
    for index in range(len(entries), 0, -1):
        entry, data = entries[index - 1], history_map(index, auth)
        if not usable(entry, data):
            continue
        rooms, covered = rooms_and_coverage(data)
        for room in data["active_segments"]:
            if room in rooms:
                learn(reference, f"{room}_{mode_of(entry)}", rooms[room], covered)
    save_reference(reference)
    print(json.dumps({"keys": sorted(reference)}))


def check(since, auth):
    entries = history(auth)
    if not entries or entries[0]["timestamp"] < since - START_MARGIN_S:
        return {"ready": False}
    entry, data = entries[0], history_map(1, auth)
    if not data or not data.get("path"):
        return {"ready": False}
    mode = mode_of(entry)
    result = {"ready": True, "mode": mode, "zones": [], "rooms": [], "m2": 0.0}
    if not usable(entry, data):
        return result
    rooms, covered = rooms_and_coverage(data)
    reference = load_reference()
    for room in data["active_segments"]:
        if room not in rooms:
            continue
        key = f"{room}_{mode}"
        zones, area = missed_zones(reference, key, rooms[room], covered)
        if zones:
            result["zones"] += zones
            result["rooms"].append(room)
            result["m2"] = round(result["m2"] + area, 2)
        learn(reference, key, rooms[room], covered)
    save_reference(reference)
    return result


def main():
    parser = argparse.ArgumentParser()
    group = parser.add_mutually_exclusive_group(required=True)
    group.add_argument("--since", type=float, help="epoch seconds when the pass started")
    group.add_argument("--bootstrap", action="store_true")
    parser.add_argument("--vacuum", required=True, help="object id, e.g. xiaomi_robot_vacuum_x20")
    args = parser.parse_args()
    global VACUUM
    VACUUM = args.vacuum
    auth = token()
    if args.bootstrap:
        bootstrap(auth)
    else:
        print(json.dumps(check(args.since, auth)))


if __name__ == "__main__":
    main()
