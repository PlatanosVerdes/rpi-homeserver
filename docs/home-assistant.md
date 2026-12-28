# Home Assistant

Home automation: lights, plugs, the robot vacuum and the rules between them. It runs as Home
Assistant **Container** on the main node only (profile `homeassistant`, group `home`), at
`https://home.<domain>` over the tailnet and `http://home.pi` on the LAN.

Container, not Home Assistant OS: HA OS wants the whole machine and would replace this stack. The
price is no Supervisor, so no add-ons (see [What it does not do](#what-it-does-not-do)).

## Where things live

| What | Where | Who changes it |
| :--- | :--- | :--- |
| `configuration.yaml` | `config/homeassistant/` in git, mounted read-only | a commit; the deploy restarts HA when it changes |
| HTTP server settings (reverse proxy) | `appdata/homeassistant/.storage/http` | the UI, once (see below) |
| Integrations, devices, users, dashboards | `appdata/homeassistant/.storage` | the UI |
| Automations, scripts, scenes | `appdata/homeassistant/{automations,scripts,scenes}.yaml` | the UI |
| History (the recorder database) | `appdata/homeassistant/home-assistant_v2.db` | HA |
| Community integrations from the Marketplace | `appdata/homeassistant/custom_components` | the Marketplace |

Everything under `appdata/` is in the nightly backup ([backups.md](backups.md)). Device passwords
and tokens are typed into the UI once and kept in `.storage`; they are not read from `.env`.
A token that `configuration.yaml` or a script needs (a `rest_command` header, for example) goes in
`.env` ([secrets.md](secrets.md)), reaches the container through `environment` in
`compose-core.yml`, and is referenced with `!env_var`. There is no `secrets.yaml`.

`configuration.yaml` is read-only on purpose: the UI cannot edit it anyway, and a hand edit inside
the container would be lost on the next recreate. The container's entrypoint creates the three
files it includes, because HA only writes them when it generates a configuration of its own.

## Why it is on the host network

HA finds devices with mDNS and SSDP, which are multicast and do not cross the Docker bridge. On
`media-network` it would see nothing. Caddy reaches it through `host.docker.internal:8123`.

## Behind Caddy: the reverse proxy setting

Until HA trusts Caddy as a proxy, every request through `https://home.<domain>` or `http://home.pi`
gets `400: Bad Request`, and the log says "A request from a reverse proxy was received from
172.19.x.x, but your HTTP integration is not set-up for reverse proxies".

The setting is not in `configuration.yaml`. HA keeps its HTTP settings in `.storage/http`: an `http:`
block in YAML is read once, staged as a *pending* config, and dropped if nobody confirms it in the UI
within five minutes. After that first read HA ignores the YAML for good, so putting it back does
nothing. Set it once from the LAN, where no proxy is involved:

1. Open `http://<STATIC_IP>:8123` directly.
2. **Settings → System → Network → HTTP server**: enable *Use X-Forwarded-For*, trusted proxies
   `172.16.0.0/12` (the Docker bridges Caddy can come from), save. HA restarts.
3. Within five minutes, open `https://home.<domain>` and confirm the new configuration when HA asks.
   Without the confirmation it goes back to the old settings on its own.

It is kept in `appdata`, so it survives upgrades and recreates, and comes back with a restore.

## The recorder and the SD card

`appdata` is on the SD card. The recorder commits every 30 s instead of every 5 s and keeps ten days
of history, which is enough for "when did the robot last run" and cheap on the card. Long-term
statistics (energy, daily totals) are kept apart by HA and are not purged.

## First start

1. Deploy, then open `http://<STATIC_IP>:8123` and create the owner account.
2. Trust Caddy as a proxy ([above](#behind-caddy-the-reverse-proxy-setting)); from then on use
   `https://home.<domain>`.
3. Set the home location: sunrise and sunset, and the phone app's "home" zone, come from it.
4. **Settings → Devices & services** lists what HA found on the LAN. Add the ones you want.

Devices change IP when the router's DHCP lease expires, and an integration set up by IP then loses
them. Reserve an address in the router for every device HA talks to.

## Adding a device that HA does not ship

Community integrations come from the **Marketplace** (Settings → Marketplace, or `/marketplace`),
which replaced HACS in 2026.11: the HACS installer refuses to run on 2026.11 and newer. Search the
catalog, or use **Add from link** with the GitHub repository when it is not listed. Installing is a
download into `appdata/homeassistant/custom_components`; no shell in the container is needed.

What it installs is not pinned in `versions.env` and Renovate does not see it: the Marketplace shows
its own updates. An integration installs its Python packages the first time it is set up, which is
a memory peak on top of HA itself; that is why `mem_limit` is 1536m and not less.

## The phone app

The companion app reports where the phone is, which is what arrive-home and leave-home rules use.
Set its internal URL to the Pi's LAN address (`http://<STATIC_IP>:8123`) and its external URL to
`https://homa.<domain>`. That name is the whole app from anywhere: on the tailnet Pi-hole sends it to
the Pi, elsewhere public DNS sends it through the tunnel, where HA's own login with 2FA is the guard
([access.md](access.md#an-app-public-with-its-own-login)). A new user who can log in needs 2FA too.

A person with both the app and a router tracker (nmap) is only ever placed *home* by the router
tracker: when the app's last GPS fix says home, a phone missing from the Wi-Fi does not make the
person leave. So a stale app keeps the house occupied forever, which is what happened before the
webhook was public.

## Cleaning again what a robot vacuum skipped

A robot vacuum driven by the `dreame_vacuum` integration goes around whatever is in its way: a
person standing in the hall, a bag on the floor. The integration keeps a history map of every pass,
with the path the robot drove, and `config/homeassistant/robot/coverage.py` (mounted read-only at
`/config/robot`) turns that into zones to clean again:

- It draws the path, widened to the robot's 35 cm, over each room the pass cleaned.
- It compares that with a reference per room and per mode (vacuum or mop): the share of recent
  passes that covered each 5 cm cell. A cell counts when at least half of them did, so corners the
  robot never reaches, or the floor under a sofa, are not reported every time.
- A missed patch of at least 0.3 m² becomes a zone, padded by 25 cm. The pass is then added to the
  reference, with a weight of a fifth.

HA calls it through `shell_command.robot_cobertura` with the vacuum's object id and the time the pass
started. It prints `{"ready": false}` until the newest history entry is that pass and its map can be
downloaded, which can take a minute after the pass ends, so the caller retries. It fetches the map
from HA's own API with a long-lived token stored as `HOMEASSISTANT_ROBOT_COVERAGE_TOKEN` in `.env`, and
keeps the reference in `appdata/homeassistant/robot_coverage/reference.npz`. The first time, and
after a new map of the house, build the reference from the passes the robot remembers:

```bash
docker exec homeassistant python3 /config/robot/coverage.py --vacuum <object id> --bootstrap
```

What it does not do: decide when to clean again (the scripts that start the passes do), look at a
zone pass or a pass that did not finish, or tell a person from a closed door. A room the robot could
not enter at all shows up as `blocked_rooms` in the history entry instead.

## Who is on the network

`sensor.dispositivos_en_la_red` counts the devices on the LAN, from an ARP scan every minute
(`config/homeassistant/network/devices.py`, mounted read-only at `/config/network`). Its `connected`
attribute has the name, IP, connection time and status of each one (`connected` when it answered in the
last 3 minutes, `idle` when it has been silent for longer), `disconnected` the devices that left and
when they were last seen (unknown ones for 30 days, so a visitor or an intruder still shows up later),
and `guests` the names of the phones that do not belong to the house. `binary_sensor.invitado_en_la_red` is on when there has been a guest for two
minutes; an automation can use it to leave a holiday mode, for example.

The devices of the house are in `appdata/homeassistant/network_devices.json`, not in git. A phone
that is not there is a guest, and so is a named device marked as such. Any other new device is only
listed, with `known: false`. A phone is an address with the "locally administered" bit (the random one
phones use, and some laptops and tablets) or a phone maker's. The next scan reads the changes:

```json
{
  "aa:bb:cc:dd:ee:ff": "Living room TV",
  "11:22:33:44:55:66": {"name": "Grandma's phone", "guest": true}
}
```

Without that file the script fails and both entities are unavailable, instead of calling every phone a
guest. A device counts as connected until it has been silent for 15 minutes, because phones sleep
through scans. A phone that rotates its private Wi-Fi address becomes a guest again: set it to
*Fixed* for this network.

## What it does not do

- **No add-ons.** Mosquitto, Zigbee2MQTT, Piper or Whisper would each be a service of their own in
  compose, like any other.
- **No working Bluetooth.** On the host network HA sees the Pi's adapter, but without `/run/dbus`
  mounted and the `NET_ADMIN` and `NET_RAW` capabilities it cannot use it: the entry fails with
  "DBus service not found". Delete it in the UI, and *Ignore* it if it is discovered again. For
  Bluetooth devices, see the proxy item in [PENDING.md](../PENDING.md).
- **Not on the internet**, apart from the phone app's webhooks. Cloud voice assistants (Alexa,
  Google) need the whole API public, or Nabu Casa; until then they cannot call HA.
- **Not on the second node.** It is not in streamhalla's service list, and the LAN it watches is the
  raspi's.
