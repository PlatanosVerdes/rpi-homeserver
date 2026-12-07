# Access

How anything here is reached, by door rather than by app. Three doors, and every app sits behind
one or more of them on purpose.

![Two nodes and the three ways in](diagrams/two-nodes-three-doors.png)

| Door | How you get in | Who decides |
| :--- | :--- | :--- |
| **Tailnet** | Tailscale on. Pi-hole resolves `*.<domain>` to the Pi's Tailscale address, Caddy routes by name | Being on the tailnet. Most apps ask nothing more |
| **Public, behind a login** | Any network, no VPN: Cloudflare's edge, Cloudflare Access, the tunnel, the Pi | Cloudflare asks for a login before anything reaches the house; an app whose client cannot do that login uses its own, with 2FA ([below](#an-app-public-with-its-own-login)) |
| **Public, no login** | Any network | Nobody, on purpose: only for things that must be open, and each has its own guard |

| App | Tailnet | Public |
| :--- | :---: | :--- |
| Seerr, muninn, sleipnir, subtitle-links (`subs`), torrent-drop (`drop`) | yes | behind Access |
| Grafana | through Access | behind Access, its own application (see below) |
| Deploy webhook | no | no login, `/hooks/deploy` only, HMAC-checked ([deploy.md](deploy.md)) |
| Home Assistant | yes | `homa.<domain>`, the whole app behind HA's own login with 2FA, so the phone app works without Tailscale; `home.<domain>` has no public DNS ([below](#an-app-public-with-its-own-login)) |
| Companion repo apps | per app | some behind Access, some public by design (a public flight board, rate limited) |
| Plex | yes, on its LAN address | no ([plex-remote-access.md](plex-remote-access.md)) |
| bifrost, each node | yes | behind Access, its own application per node; only the page and its API pass the tunnel, streams answer 404. Viewers are invited from the page (bifrost's Share…), by email or by a one-use invite link; `/join` is a second Access app that admits anyone who signs in, and bifrost checks the link |
| Jellyfin, audio-manager, the arrs, qBittorrent, Homepage, the rest | yes | no public DNS at all |

Video never goes through Cloudflare: its terms forbid it, and TV apps cannot do a web login. Media
players stay on the tailnet and the LAN.

## The tailnet

Tailscale gives each device an address in `100.64.0.0/10`; the Pi is also the tailnet's DNS server
and an exit node ([tailscale.md](tailscale.md)).

- **DNS.** Pi-hole holds one record per HTTPS host in the Caddyfile, pointing at `TAILSCALE_IP`.
  `scripts/sync/pihole-dns.sh` writes them on every deploy, adds and removes them with their routes,
  and never touches a record it did not derive. Nothing is typed by hand.
- **Certificates.** Caddy gets real Let's Encrypt certificates by DNS-01 challenge through
  Cloudflare (`CF_API_TOKEN`), so nothing needs to be reachable for a certificate to be issued.
- **LAN.** At home without Tailscale, Caddy also answers short names (`http://jellyfin`) on
  `STATIC_IP` ([host-setup.md](host-setup.md#9-lan-short-names)).
- **Plex is the exception**: Caddy `redir`s it to the LAN address instead of proxying it, because
  Plex decides "local" from the connection it sees. Never put it behind `reverse_proxy`.
- **The second node's pages** are reached through the raspi's Caddy, over Tailscale ([nodes.md](nodes.md)).

## Public, behind Cloudflare Access

`cloudflared` (profile `tunnel`, host network) holds an outbound tunnel to Cloudflare, so nothing on
the router is forwarded for it. Each public hostname is a route on that tunnel, and each one sits
behind a Cloudflare Access application, which asks for a login (Google) at Cloudflare's edge before
the request is sent down the tunnel.

- Across the tunnel, a Cloudflare WAF rule blocks the usual scanner paths (`.env`, `.git`, `.php`,
  `wp-`), and any host or path the tunnel does not list answers 404.
- On the tailnet, Pi-hole keeps resolving the same names to Tailscale, so the tailnet path does not
  change when an app is made public.
- **Grafana** is its own Access application, so viewers can be added without opening the other apps.
  With `GRAFANA_ACCESS_JWT` set, Grafana signs people in from the Access token (new users are
  Viewers, `GRAFANA_ADMIN_EMAIL` is admin). Its hostname is listed in `PIHOLE_DNS_PUBLIC_HOSTS`, so
  Pi-hole leaves it out and it resolves to Cloudflare even on the tailnet: one login everywhere.
  `grafana-tailnet.<domain>` is the emergency door with the password form, for when Cloudflare is
  not reachable.

### Adding a public app

1. **Access application first**, so the hostname never answers without a login.
2. **The tunnel route**: straight to the app's port, or to Caddy with the right `originServerName`.
   Limit it to the paths the page needs when the same port also serves something that must stay
   private, such as video.
3. **The proxied DNS record** to the tunnel, last. Use a one-level name (`a-b.<domain>`, not
   `a.b.<domain>`): Cloudflare's free certificate does not cover two levels.
4. **The probe**: add a `prometheus.probe.access` label with the public URL. It is probed from the
   internet's side, through public DNS, and is healthy only when Access answers a stranger with the
   redirect to its login. "Public route behind Access broken" fires when one stops asking for a
   login or stops answering; it stays quiet when every public URL fails at once, which is the
   tunnel or a blocked Cloudflare range rather than the app.

### An app public with its own login

Access is the default, but it only works where the client can do its web login. Home Assistant's
phone app cannot: it has no way to follow Access's redirect or send a service token. Keeping
Tailscale on all day was the other answer, and it failed in practice: the iOS app showed
"Connected" while the tunnel was dead, and with an exit node selected, DNS stopped reaching
Pi-hole. So HA is public on `homa.<domain>` and its own login is the guard.

That only holds if the login is a real one:

1. **2FA on every user who can log in** (Profile, Security, multi-factor authentication). HA does
   not enforce it; check `.storage/auth_module.totp` lists every non-system user.
2. **The visitor's real address reaches HA.** The tunnel hands requests to Caddy from the Docker
   gateway, so Caddy trusts private ranges and reads `Cf-Connecting-Ip` (the global `servers`
   block in the Caddyfile). Without that, HA sees every visitor as the gateway, and its ban below
   would lock everyone out at the first one.
3. **HA bans an address after 5 failed logins** (`login_attempts_threshold` in the UI's HTTP
   settings, kept in `.storage/http`). Bans live in `ip_bans.yaml`; delete a line there and
   restart HA to lift one.
4. **The tunnel route**: hostname `homa.<domain>`, service `https://localhost:443` with *Origin
   Server Name* and *HTTP Host Header* set to the same hostname, so Caddy serves it and HA sees
   Caddy as its trusted proxy. HA answers 400 to a proxy it does not trust, which is what pointing
   the route at `localhost:8123` would be.
5. **The probe**: a `prometheus.probe.public` label with a public URL that answers 200
   (`/manifest.json`). "Public route with app login broken" fires when it stops answering and, like
   the Access rule, stays quiet while every public URL fails at once.

`home.<domain>` keeps no public record; `homa.<domain>` is a second Caddy site for the same app, and
on the tailnet Pi-hole resolves it to the Pi like any other name.

What it does not do:

- **No country block.** It was left out on purpose, so the app keeps working abroad.
- **No Cloudflare rate limit on the login.** The free plan allows one rate limiting rule, and the
  companion repo's flight board uses it. HA's ban after 5 failures is the brake.
- **It does not protect the webhooks.** `/api/webhook/<id>` needs no login: anyone with an id can
  post as that device or trigger that automation. Give webhook triggers a long random id, or none.

Undo: put the path `^/api/webhook/` back on the tunnel route (the app then only reports its
location without Tailscale) and switch the label back to a probe that expects 404 at `/`.

## Public, no login

Only what cannot sit behind a login:

- **The deploy webhook.** GitHub cannot log in to Access, so it is public on one path and the
  receiver rejects anything without a valid HMAC signature ([deploy.md](deploy.md#security)).
- **Apps that are public by design**, in the companion repo, each with its own rate limit.

## What reaches the home address directly

The line has a public IPv4 (it was behind CGNAT until October 2026). Port 443 on it is closed and
nothing above is served from it. What does reach it: the BitTorrent port (`QBIT_BT_PORT`, forwarded
by hand on the router), Traccar's 5027/TCP for GPS trackers ([traccar.md](traccar.md)), and the ports aceserve maps for itself over UPnP. Plex's own Remote Access
stays off (a manual setting in Plex, not enforced by any script), so it maps nothing ([plex-remote-access.md](plex-remote-access.md#step-4--keep-plexs-own-remote-access-off)).
