# Host setup

From a fresh Raspberry Pi OS to the first deploy: everything outside Docker that the Pi itself needs.
Run it once per machine. Everything after this is converged by the deploy ([deploy.md](deploy.md)).

## 1. Docker and Tailscale

```bash
curl -fsSL https://get.docker.com | sh
sudo usermod -aG docker $USER          # log out and back in
curl -fsSL https://tailscale.com/install.sh | sh
```

## 2. The repo and `.env`

```bash
git clone https://github.com/PlatanosVerdes/rpi-homeserver.git ~/rpi-homeserver
cd ~/rpi-homeserver
cp .env.example .env                   # fill in STATIC_IP, TAILSCALE_IP, PUID/PGID, DATA_ROOT, keys
```

`PUID`/`PGID` are `id -u` and `id -g`; every container runs as that user. On the two nodes here,
`.env` is not edited on the Pi: the deploy writes it from an encrypted copy in a private repo
([secrets.md](secrets.md)). A second node also sets `COMPOSE_PROFILES` and `COMPOSE_FILE`
([nodes.md](nodes.md)).

## 3. External disk

`DATA_ROOT` is the data disk (here a mergerfs pool of two USB disks at `/mnt/data`). Mount it by UUID:

```bash
lsblk -f                               # UUID and fstype
sudo mkdir -p /mnt/data
echo 'UUID=your-disk-uuid  /mnt/data  ext4  defaults,noatime,nofail  0  2' | sudo tee -a /etc/fstab
sudo mount -a
```

`nofail` keeps a boot from hanging when the disk is unplugged. Set `DATA_ROOT=/mnt/data` and
`DATA_DB_ROOT=/mnt/data/db`: databases that write constantly (VictoriaLogs) go there, not
on the SD card.

## 4. Docker log limits

The deploy installs `/etc/docker/daemon.json` from `config/docker/daemon.json`
(`scripts/setup/install-docker-daemon.sh`), so no compose file needs a `logging:` block. It caps each
container's log at three files of 10 MB, and pulls one layer at a time (`max-concurrent-downloads: 1`):
the SD card holds Docker's images, and three layers unpacking at once kept it 100% busy for half an
hour during a Home Assistant update, stalling everything else that lives on it.

The deploy only installs the file and never reloads or restarts Docker. A restart stops every
container, and a reload (`systemctl reload docker`) is worse than it looks: on Docker 29 it leaves
`host-gateway` unresolved, so every container created after it gets `invalid IP host.docker.internal`
in its `/etc/hosts` and Prometheus loses every host-network target. So the file takes effect on the
next `sudo systemctl restart docker` or reboot: on a new Pi run it once after the first deploy, and the
deploy log warns whenever a change is waiting for it.

This only bounds how far back `docker logs` reaches; VictoriaLogs keeps 30 days ([logging.md](logging.md)).

## 5. The systemd journal

Debian ships `journald.conf` commented out, which caps the journal at 10% of the filesystem (about
11 GB on a 117 GB card), and Raspberry Pi OS keeps it in RAM, so a reboot erases why it rebooted.
One drop-in fixes both: on disk, three days, 200 MB.

`/etc/systemd/journald.conf.d/99-persistent-3d.conf`:

```ini
[Journal]
Storage=persistent
MaxRetentionSec=3day
MaxFileSec=1day
SystemMaxUse=200M
SystemMaxFileSize=25M
Compress=yes
```

```bash
sudo systemctl restart systemd-journald
sudo journalctl --flush        # journald keeps writing to RAM until it is told to migrate
```

Two things make this fail silently:

- **The `99-` prefix is load-bearing.** The OS ships `/usr/lib/systemd/journald.conf.d/40-rpi-volatile-storage.conf`
  with `Storage=volatile`, and drop-ins apply in filename order across every directory, so anything
  numbered below `40` is overridden. `/etc` only beats `/usr` for the *same* filename.
- **`MaxFileSec=1day` is what makes the 3 days real.** `MaxRetentionSec` only drops *rotated* files,
  so without daily rotation the active file keeps entries well past the window.

Verify with `systemd-analyze cat-config systemd/journald.conf | grep Storage` (last value wins).
Once it works, `journalctl --list-boots` lists more than the current boot and `journalctl -b -1`
reaches the log that ends at a crash.

### Keeping it off the SD card

A persistent journal logs little, but every entry also rewrites the file's index, so it ends up
writing a megabyte or two a minute to the card. With a data disk, bind-mount the journal directory
onto it. Use one disk directly, not the mergerfs pool: the mount has to work before FUSE is up.

```bash
sudo install -d -m 2755 -o root -g systemd-journal /mnt/disk1/journal
sudo journalctl --relinquish-var    # journald writes to RAM while the directory moves
sudo rsync -aAX /var/log/journal/ /mnt/disk1/journal/
echo '/mnt/disk1/journal /var/log/journal none bind,nofail,x-systemd.requires=/mnt/disk1 0 0' | sudo tee -a /etc/fstab
sudo systemctl daemon-reload
sudo mount /var/log/journal
sudo journalctl --flush
```

`findmnt /var/log/journal` should show the disk. Nothing else changes: the path is the same, so
`journalctl` and anything reading it keep working. If the disk does not mount at boot, `nofail`
lets the system start and journald writes to the card's own `/var/log/journal` again.

To undo it: `journalctl --relinquish-var`, `umount /var/log/journal`, remove the fstab line, then
`journalctl --flush`.

## 6. IP forwarding, static IP, Tailscale

- **IP forwarding** and the **Tailscale** flags (`up` once, then only `set`): [tailscale.md](tailscale.md).
  Do this before anything relies on the tailnet; `--accept-dns=false` is what keeps Pi-hole working.
- **Static IP:** reserve the Pi's address in the router's DHCP settings against its MAC, for wifi
  **and** cable, and put it in `STATIC_IP`. The Tailscale `/32` routes and Plex depend on those
  addresses not moving.
- **Keep `/run/tailscale` across restarts.** systemd deletes and recreates a unit's
  `RuntimeDirectory` on every restart, apt upgrades included, and `tailscale-metrics` keeps
  pointing at the deleted directory until it is restarted. One drop-in keeps it:

  ```bash
  sudo mkdir -p /etc/systemd/system/tailscaled.service.d
  printf '[Service]\nRuntimeDirectoryPreserve=yes\n' |
      sudo tee /etc/systemd/system/tailscaled.service.d/preserve-runtime-dir.conf
  sudo systemctl daemon-reload
  ```

## 7. Directories the containers expect

`appdata/` bind mounts for services running as `1000:1000` are created and chowned by the deploy.
After restoring or copying `appdata` by hand, run `sudo chown -R $USER:$USER ~/rpi-homeserver/appdata`.

**Jellyfin's transcode directory belongs on a data disk.** Jellyfin buffers every Live TV channel
there for as long as it plays (one match is several GB) and writes transcodes there too. On the SD
card that write stream saturates the card and the whole Pi stalls on I/O wait, Jellyfin first.
Create the directory on one disk and name it in `JELLYFIN_TRANSCODE_PATH`:

```bash
sudo install -d -o 1000 -g 1000 /mnt/disk1/jellyfin-transcodes
```

The deploy does not create it, since it lives outside `appdata`: a missing directory is created by
Docker as root and Jellyfin cannot write to it. Nothing in it outlives a playback, so it is not
backed up. A single disk rather than the mergerfs pool keeps a FUSE hop out of every write.

**A USB disk that drops off the bus.** Some USB-SATA bridges reset under load in UAS mode and take
the Pi 4's whole USB controller with them: `uas_eh_abort_handler` in `dmesg`, then `xHCI host
controller not responding, assume dead`, and the disk is gone until a reboot. The JMicron JMS578
(`152d:0578`) does this. Turning UAS off for that bridge fixes it, at a speed cost no media or
buffer workload notices. Put the bridge's id (from `lsusb`) in `.env`:

```bash
USB_STORAGE_QUIRKS=152d:0578:u
```

The deploy writes it into `cmdline.txt` and it applies on the next reboot; `dmesg` then says
`UAS is ignored for this device, using usb-storage instead`. A modprobe.d option would not work:
usb-storage is built into the kernel.

## 8. First start and cron

```bash
export COMPOSE_ENV_FILES=versions.env,.env    # image versions live in versions.env
docker compose up -d
bash scripts/setup/install-crontab.sh          # once; every deploy reinstalls it after this
```

The crontab comes from `scripts/crontab` (plus the companion repo's fragment), with `@PROJECT_DIR@`
replaced by this checkout and `# when:` jobs dropped where their service does not run. `crontab -e`
changes are overwritten. logrotate (`config/logrotate/`) and the udev readahead rules
(`config/udev/`) are installed by the deploy the same way; logrotate needs `copytruncate` because
cron holds the logs open with `>>`, and the policy must be root-owned 0644 or logrotate ignores it.

For deploys on push rather than every 30 minutes, set up the webhook and tunnel: [deploy.md](deploy.md).

## 9. LAN short names

Pi-hole answers `*.<domain>` for the tailnet on its own (written by the deploy from the
Caddyfile); those go through Tailscale. At home use `http://<name>.pi` (`http://jellyfin.pi`): the
deploy writes one per `http://<name>` site in Caddy, pointing at `STATIC_IP`, so it stays on the
LAN and the Pi does not encrypt the video twice. For bare `http://jellyfin` names, `/etc/hosts`:

```
<STATIC_IP>    raspi homepage jellyfin seerr plex grafana prometheus push prowlarr radarr sonarr flare torrent pihole
```

## 10. What still needs a human

```bash
bash scripts/recovery/recovery-status.sh
```

The deploy converges everything derivable from git and `.env`: formats and profiles in the arrs,
Pi-hole records, qBittorrent's limits, the Seerr and Bazarr links, Plex's LAN networks. This lists
what it cannot: the Plex claim, Jellyfin's setup wizard, and whether a fresh Grafana database came
up in WAL mode. After a restore from backup, see also [backups.md](backups.md).
