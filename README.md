<a id="kmule"></a>
<p align="center"><img src="docs/img/icon.svg" width="120" alt="KMule"></p>
<h1 align="center">KMule</h1>
<p align="center"><b>An eDonkey (eD2K) and Kad client written from scratch for servers.</b><br>
Proxmox LXC · Docker · VM · one static binary · built-in web interface</p>
<p align="center"><b>English</b> · <a href="#italiano">Italiano</a></p>
<p align="center">
<a href="#at-a-glance">At a glance</a> ·
<a href="#quick-start">Quick start</a> ·
<a href="#how-it-is-built">How it is built</a> ·
<a href="#status">Status</a> ·
<a href="#installation">Installation</a> ·
<a href="#the-interface">Interface</a> ·
<a href="#desktop-client">Desktop client</a> ·
<a href="#vpn">VPN</a>
</p>
<p align="center"><b>➜ <a href="https://konjikinoyami1991.github.io/KMule/">Open the command builder</a></b>: choose where KMule goes, copy one command, paste it.</p>

![The Transfers page with 400 downloads, three of them selected and the right-click menu open](docs/img/transfers.png)

KMule has its own engine: it is not a layer over aMule. The reference for features
is classic eMule and the MorphXT mod, brought up to date with what current eMule
releases and mods do. A [desktop client](#desktop-client) runs KMule in a window of
its own, or connects to the one on your server. There are no
releases: KMule is built and installed with the commands below, straight from this
repository.

## At a glance

| | What KMule does today |
|---|---|
| **Networks** | eD2K servers and Kad, with protocol obfuscation between clients and on Kad |
| **Transfers** | Part map per file, sources with client, state and queue position, priorities, categories |
| **Long lists** | Compact rows, filters by state and name, multiple selection, group actions, right-click menu; smooth with thousands of downloads |
| **Search** | The connected server, all servers, Kad or everything; several searches in tabs; filters by type, size, sources, extension |
| **Sharing** | Shared folders with a diagnosis of what is not shared and why |
| **Protection** | IP filter with automatic updates; VPN with several `.ovpn` profiles, failover, controlled return and kill switch |
| **DNS** | A resolver of your choice, such as Pi-hole or AdGuard Home, with a test |
| **Running it** | One binary without dependencies, unprivileged user, systemd service, web interface in ten languages, light and dark |
| **Desktop** | A client for Windows, macOS and Linux: KMule on this computer, or the window of a KMule on a server |

**KMule is young: try it before you rely on it.** Everything in the table was
tested in a lab against aMule 3.2.0, a test eD2K server and two OpenVPN servers.
On the real network it has run on one Windows machine so far, and it has been
installed on one real Proxmox host. The details are in
[Status](#status).

| Sources of a download | VPN with failover |
|---|---|
| ![A download opened to show its sources](docs/img/sources.png) | ![The VPN page while on a backup profile](docs/img/vpn.png) |

The screenshots come from the lab: made-up file names and addresses from private or reserved test ranges.

## Quick start

```bash
git clone <this repository> KMule && cd KMule

# Proxmox LXC (on the host, as root)
./proxmox/create-kmule-lxc.sh

# Docker
docker compose -f docker/kmule/compose.yaml up -d --build

# VM or any Debian or Ubuntu server (as root)
./install.sh
```

Then open `http://<address>:4711` and enter the setup code that the installer
printed. Ports: TCP 4662 and UDP 4672 for the network, TCP 4711 for the web
interface. Options and updates are in [Installation](#installation).

## How it is built

```mermaid
flowchart LR
  B[Browser] -->|HTTP 4711| W[Web interface and API]
  subgraph K[kmule: one binary, unprivileged user]
    W --> E[Engine]
    E --> S[eD2K servers]
    E --> P[Clients: download, upload, obfuscation]
    E --> D[Kad over UDP]
    E --> F[IP filter]
  end
  H[kmule -vpn-helper: root, optional] -->|status| E
  H --> O[OpenVPN tunnels]
  H --> N[nftables kill switch]
  P --> O
  S --> O
  D --> O
```

The engine never waits for the interface, and the interface asks only for what
changed. Go, standard library only.

## Status

| Stage | Content | State |
|---|---|---|
| 1 | Downloads and uploads with other eD2K clients, eD2K servers, search, web interface, shared folders with diagnosis | done, seen on the real network |
| 2 | Protocol obfuscation between clients (**done**), Kad (**first version done**), IP filter (**done**), VPN and DNS (**done**), Low ID through a server (**done**), source exchange (**done**), Low ID on Kad (**done**), sources and search on all servers (**done**), UDP re-ask (**done**), compressed blocks (**done**), obfuscation toward the server (**done**), AICH repair of damaged parts (**done**) | done, with the limits listed below |
| 3 | Credits with secure identification (**done**), slot control (**done**), PowerShare and file priorities (**done**), protection based on behaviour (**first rules done**) (the MorphXT ideas, brought up to date) | done, with the limits listed below |

Seen on the real network, on one Windows machine over one day: servers, Kad and
search; High ID and Low ID; complete downloads, among them Linux images and a 177 MB
installer whose SHA-256 matches the official one; more than 200 downloads at once
with the interface still smooth; the first uploads to strangers, about 285 MB; the
searches of the *arr interface, asked by hand.

Tested in the lab, against aMule 3.2.0 and a test eD2K server on a private network:

- eD2K hashes equal to aMule's; files of one and several parts, and of an exact
  multiple of the part size, downloaded from aMule and checked by SHA-256;
- a 30 MB file in several parts and a small one uploaded to aMule and checked;
- server login with High ID, file offer, source requests and keyword search;
- obfuscated connections in both directions, with aMule set to refuse plain ones;
- Kad with aMule on a private network: the nodes find and verify each other over
  obfuscated UDP, the port check passes, keywords published by KMule are stored by
  aMule and found again through it; sources published and found between KMule nodes;
- Kad sources with aMule in both directions: aMule publishes a file's source to
  KMule nodes, another KMule finds it there and downloads the file from aMule;
  KMule publishes a source, aMule finds it through Kad and downloads the file
  (both checked by SHA-256);
- the interface under load (`cmd/kmule-loadtest`, 5,000 downloads with 60 sources
  each, 300,000 sources): 26 table rows in the page whatever the list length, a
  full redraw in about 12 ms, the list answered by the engine in about 80 ms and
  only the changed rows sent, 60 frames a second while scrolling in headless
  Chromium;
- Low ID through a server: a KMule whose port is closed gets a Low ID from the
  test server; a KMule with a High ID and aMule each ask the server for a
  callback, the Low ID node connects to them and they download its file
  (checked by SHA-256);
- source exchange with aMule in both directions: a KMule with no server and no
  Kad, given aMule as its only source, learned a second source from aMule and
  finished the file from both; aMule asked that KMule for sources and got one
  (file checked by SHA-256);
- Low ID on Kad, with buddies: a KMule with a closed port and no server found
  an open KMule as its buddy, kept the link to it and published its file with
  the buddy's address; another KMule and aMule each found that source in Kad,
  asked the buddy, were called back by the firewalled node and downloaded the
  file (checked by SHA-256). The other way round too: aMule behind a closed
  port took a KMule as its buddy, and another KMule downloaded aMule's file
  through it (checked by SHA-256);
- direct UDP callback on Kad: a KMule with a closed TCP port had its UDP port
  tested (aMule and another KMule answered the test), published itself as a
  source that needs no buddy, and connected back when asked with one UDP
  packet: another KMule and aMule each downloaded its file that way (checked by
  SHA-256 and `cmp`);
- sources and search on all servers: with two test servers, a KMule logged in
  to the first found by search, and then downloaded, a file that only a client
  of the second server had (checked by SHA-256), with Kad switched off;
- UDP re-ask: a KMule waiting in the queue of another KMule kept its place with
  one obfuscated UDP packet per round instead of a TCP connection, and got its
  rank back;
- compressed blocks: a 25 MB text file went from KMule to KMule and from KMule
  to aMule as 10.9 MB on the wire (both checked by SHA-256);
- obfuscated connection to the server: login, search and sources over the
  key exchange and the encrypted stream, against the test server;
- AICH: the hash tree gives the same root as aMule for files of one block, one
  part, exactly two parts and several parts; with one byte damaged on purpose, a
  KMule node repaired its part with recovery data from aMule, and aMule repaired
  its part with recovery data from KMule, fetching one 180 KB block again instead
  of the 9.28 MB part;
- credits and secure identification: KMule checked aMule's signature and aMule
  reported the KMule node as identified;
- the upload queue with five clients (three KMule, aMule, one more KMule) on a
  single slot: the client the uploader had taken 40 MB from went ahead of
  clients that had waited longer, its advantage shrinking as it was served; turns
  passed every 10 MB; the client asking for a PowerShare file went to the top at
  once and was served again after each turn;
- a file of 4.7 GB (64-bit offsets, AICH with 32-bit places): aMule downloaded it
  from KMule and KMule from aMule, byte for byte the same, each time with one
  byte damaged on purpose and one 180 KB block repaired;
- installation in a Debian 13 container and the Docker image.

Not tested yet: KMule on Linux on the real network, runs of several days, the
Proxmox script on a real host, NAS devices, real VPN providers, the macOS
client, the real *arr programs on the real network, a callback asked to a Low ID
aMule, aMule or eMule as the buddy of a KMule.

Known limits, which matter on the real network:

- Obfuscation covers the connections between clients, Kad and the connection
  to the server (when the server has an obfuscation port). The UDP requests to
  the other servers are still plain. The server side was only tried against
  KMule's own test server.
- Credits follow eMule's formula and count only for a client that proved its
  identity (or whose user hash never came with a key). The identity key is the
  protocol's 384-bit RSA, kept in `identity.json` in the data folder: keep that
  file with the rest of the data, or the credits earned with other clients are
  lost.
- PowerShare is set per shared file on the Sharing page: on, on until the file
  has been uploaded a chosen number of times its size, or on while the file is
  rare. Rare means at most N complete sources, taken as the middle value of
  what the clients asking for the file report in their requests (eMule's
  extended request); until someone reports, the file counts as rare. Clients
  asking for a PowerShare file come before all others in the queue. A file's
  priority (very low to release) multiplies the score with eMule's figures. Both
  can be set on one file or on all the files left by the name filter. The rare
  mode was seen working between KMule nodes; aMule took KMule's extended
  requests without trouble, but its own reports were not observed.
- Upload slots are automatic for new installations: the upload limit divided by
  the speed aimed at per slot (50 KB/s unless changed), from 2 to 100; with no
  limit, 20 or more as the upload grows. When all slots are busy and together
  stay under 85% of the limit for ten seconds, with clients waiting, one more
  slot is opened, up to twice the usual number. A turn in a slot ends after
  10 MB or one hour when someone waits; one address holds two slots at most.
  An installation made before this version keeps its fixed number of slots
  until it is set to 0 in the settings. The opening of extra slots for slow
  clients is covered by unit tests only: the lab has no slow clients.
- Protection refuses upload for two hours to a client that presents KMule's
  own user hash, changes user hash more than three times in an hour at the same
  address and port, asks for the same file sooner than every 590 seconds four
  times (eMule's rule), or sent at least two damaged blocks making up 32% or
  more of what it sent for a repaired part. One address waits in the queue with
  three clients at most. No rule looks at client names or mod strings. The
  refused clients are listed under Transfers, where a ban can be lifted, and
  the whole thing can be turned off in the settings. The rules are covered by
  unit tests and a normal aMule download passed untouched; no rule has met a
  real misbehaving client yet. Bans are kept across restarts.
- AICH repairs a part only when the file's AICH hash is trusted: it came with
  the link (`h=` field), or ten sources at different addresses reported the same
  one (eMule's rule). The hash is not yet taken from search results or from Kad.
  Files shared before this version are hashed once more, in the background, to
  build their tree.
- Kad reaches sources with an open port, firewalled sources that have a buddy
  and firewalled sources that take a direct UDP callback (source type 6). A
  firewalled KMule tests its own UDP port, and with it open it is reached
  directly and looks for no buddy. Not confirmed: KMule downloading from a
  firewalled aMule that way, because aMule runs its UDP test only through nodes
  it has never talked to, which a lab of four nodes does not have; the same
  holds for KMule's test on the real network, where it picks such strangers
  from a walk through Kad. The test does not track a UDP port changed by a
  router: behind such a router KMule goes through a buddy. A buddy serves one
  client at a time, as in eMule, and with obfuscation set to required neither a
  buddy nor the UDP test is used, because they cannot ask for it. What Kad
  stores for the network is lost on restart.
- The requests to the other servers over UDP (sources and "global" search) were
  only tried against KMule's own test server, written from the formats in
  aMule's source code: real servers may differ in details. Low ID sources that
  another server reports are left out, since only that server can call them.
- Changing the TCP port or the download folders takes effect after a restart.

## Installation

**[The command builder](https://konjikinoyami1991.github.io/KMule/)** is a page that
writes the commands below for you: where KMule goes (Proxmox LXC, Docker with
notes for Synology, QNAP and UGREEN, a Linux VM, server or Raspberry Pi, the
desktop client), installation, update or removal, the options, and the folders
and drives to use. Its commands download the repository by themselves (the one-command form
below); a tick switches to a clone that is on the machine already. The page sends
your choices to nobody, and it also works offline: open
[`docs/index.html`](docs/index.html) from your disk.

**Windows (trial build).** `./scripts/build-windows.sh` builds
`dist/kmule-windows-amd64.zip` on any machine with Go: one `kmule.exe` with the
web interface inside, which keeps everything in a `data` folder beside it and
opens the interface at `http://127.0.0.1:4711`. There is no VPN and no kill
switch on Windows, and the VPN page says so; no service either. The notes in
the package ([`windows/README.txt`](windows/README.txt)) have the rest.

**One command on a machine without a browser.** The command downloads the
repository into `/root/kmule` and starts the installer; nothing has to be copied
to the machine first. Add after the script the same arguments as below
(`--mount ...`, or `--update <CTID>` to update):

```bash
bash -c 'set -o pipefail; mkdir -p "$0" && { U="https://github.com/$1/archive/refs/heads/main.tar.gz"; if command -v curl >/dev/null; then curl -fsSL "$U"; else wget -qO- "$U"; fi; } | tar -xz --strip-components=1 -C "$0" && cd "$0" && shift && exec "$@"' /root/kmule KonjikiNoYami1991/KMule \
  ./proxmox/create-kmule-lxc.sh
```

**Proxmox LXC** (on the Proxmox host, as root, from the repository's folder):

```bash
./proxmox/create-kmule-lxc.sh
# a host folder for the downloads, a USB drive shared read-only:
./proxmox/create-kmule-lxc.sh \
  --mount /tank/downloads:/srv/kmule:downloads \
  --mount UUID=1234-ABCD:/mnt/films:ro:share
# add storage to a container that exists already:
./proxmox/create-kmule-lxc.sh --add-mounts <CTID> --mount /tank/media:/mnt/media:ro
# update an existing container after `git pull` (or after the download above):
./proxmox/create-kmule-lxc.sh --update <CTID>
# remove KMule from a container; the container, its settings and downloads stay
# (--purge removes the settings too):
./proxmox/create-kmule-lxc.sh --uninstall <CTID>
# a new container with a fixed address instead of DHCP:
IP=192.168.1.50/24 GATEWAY=192.168.1.1 ./proxmox/create-kmule-lxc.sh
# give a fixed address to a container that exists (IP=dhcp goes back):
IP=192.168.1.50/24 GATEWAY=192.168.1.1 ./proxmox/create-kmule-lxc.sh --network <CTID>
```

The script creates an unprivileged Debian 13 container, builds KMule inside it and
starts the `kmule` service. Other settings (`CTID`, `STORAGE`, `BRIDGE`, `DISK`,
`MEMORY`, `CORES`) are listed at the top of the script.

The container takes its address from DHCP unless you give one: `IP` is the
address with its prefix, `GATEWAY` the router, and `DNS` (one or more servers,
separated by a space) and `VLAN` (a tag from 1 to 4094) are there for the
networks that use them. The values are checked before anything is created (the
gateway must be in the network of the address, and the script warns and waits
ten seconds if something already answers at it), and the last lines show the
address to forward the two ports to. `--network` changes only the address, the
gateway and, if you name one, the VLAN tag (`VLAN=0` takes it away) of the
first network card: its MAC address and everything else stay, and the container
is restarted. Only IPv4 is set this way.

A mount is `SOURCE:DESTINATION[:ro][:downloads|:share]`: the source is a folder
of the host or a physical drive, the destination is where it appears inside the
container, and you choose both. `downloads` makes it KMule's downloads folder,
`share` a shared folder. A drive is named by the UUID or the label of its file
system, which do not change between boots as `/dev/sdb1` does;
`./proxmox/create-kmule-lxc.sh --list-disks` shows them. For a drive the script
calls [`scripts/mount-disk.sh`](scripts/mount-disk.sh), which:

- never formats and never repairs: a partition without a file system it can
  mount is refused;
- adds a line with `nofail` to `/etc/fstab`, so the host boots normally without
  the drive (a copy of the file from before is kept);
- makes the empty folder the drive is mounted on unwritable, so that with the
  drive missing nothing fills the system disk by mistake: KMule reports that the
  folder cannot be written;
- mounts NTFS, exFAT and FAT drives for the container's user, since they have
  no Unix permissions. On other file systems only `temp` and `incoming` of the
  downloads mount change owner; for any other folder KMule must write to, the
  script prints the exact `chown`.

A drive plugged in after the boot is mounted with `mount /mnt/kmule/<name>`,
then `pct reboot <CTID>`. `DRY_RUN=1` in front of the command prints the steps
and changes nothing. Creating the container and installing KMule in it
has been done on a real Proxmox host (x86-64, `local-lvm`, `vmbr0`). Mounts,
USB drives, fixed addresses, `--network`, `--update` and `--uninstall` have not: the drive script was run on
test images (ext4), those container steps against a stand-in for `pct`.

**Linux: VM, server, Raspberry Pi** (also inside an existing LXC), as root,
from the repository's folder:

```bash
./install.sh
# optional, on the first install (several shared folders are separated by ":"):
KMULE_DOWNLOADS=/path/to/downloads KMULE_SHARE=/path/to/share:/another ./install.sh
# a physical drive, mounted now and at every boot, as the downloads folder:
./install.sh --mount UUID=1234-ABCD:/mnt/usb:downloads
# remove the program and its services; settings and downloads stay:
./install.sh --uninstall
# the settings too (downloads and shared folders are never deleted):
./install.sh --uninstall --purge
```

Running it again is the update: it rebuilds and restarts KMule and keeps
settings and data. The same script serves these systems:

| System | Service | Tried |
|---|---|---|
| Debian 12 and 13, Ubuntu 24.04 | systemd | yes, x86-64 |
| Fedora, Rocky Linux 9 (the RHEL family) | systemd | yes, x86-64 |
| Arch | systemd | yes, x86-64 |
| openSUSE Leap 15.6 and Tumbleweed | systemd | yes, x86-64 |
| Alpine 3.20 and 3.22 | OpenRC | yes, x86-64 (`apk add bash` first) |
| Raspberry Pi OS, arm64, 32-bit ARM | systemd | the program starts under emulation (arm64, ARMv6); the installer was not run there |

"Tried" means install, update, removal and a second install in a container
with the system's own service manager running, not on real hardware. The
script needs Go 1.24 or newer to build: it takes the system's package when
that is new enough, otherwise the current Go from go.dev, checked against its
SHA-256. Where `firewalld` or `ufw` is in force it opens the web port and the
two eD2K ports, and closes them again on removal (`KMULE_FIREWALL=0` leaves
the firewall alone; this part has not been run against a real firewall). On
the RHEL family OpenVPN, needed only for the VPN support, comes from EPEL.
Other systems (the BSDs, a Linux without one of those package managers) are
not supported by the script; `go build ./cmd/kmule` still gives the program.

**Windows and macOS.** There is no installer and no ready-made download: the
[desktop client](#desktop-client) is built from the source with
`./scripts/build-desktop.sh`, and the builder writes that command too.

**Docker** (a NAS or any machine with Docker and Compose), from the root of the repository:

```bash
mkdir -p data/kmule/state data/kmule/downloads data/kmule/shared
docker compose -f docker/kmule/compose.yaml up -d --build
docker compose -f docker/kmule/compose.yaml logs kmule   # shows the setup code
# update: fetch the new source, then
docker compose -f docker/kmule/compose.yaml up -d --build
# remove the container and its image; the data folders stay:
docker compose -f docker/kmule/compose.yaml down --rmi local
```

The container runs as user `1000:1000` unless `KMULE_UID` and `KMULE_GID` say
otherwise; the three folders must belong to that user. The folder to share is the
volume mounted on `/shared` in `docker/kmule/compose.yaml`. For other folders,
each with the place you choose inside the container, the builder writes a
`mounts.yaml` that is given to `docker compose` with a second `-f`; a physical
drive is first mounted on the Docker host with `scripts/mount-disk.sh`.

The image is built on the machine itself, for its own processor (the first
time Docker downloads the Go image, about 300 MB). On a NAS the commands go in
over SSH; the builder has the steps for each. Synology offers Container Manager
for DSM 7.2 on the models it lists, and not on others such as the DS218. On
QNAP models with a 32-bit ARM processor some containers do not run, and QNAP
names the 32K memory pages of several models as the cause. UGREEN NAS with
UGOS Pro have a Docker app. None of the three has been tried on a real device:
the Docker path was run on an x86-64 Linux machine only.

## First start

1. Open `http://<address>:4711`. The interface is in English and Italian.
2. Enter the **setup code** printed at the end of the installation (also in
   `journalctl -u kmule`, or in the Docker logs) and choose a password.
3. Forward **TCP 4662** and **UDP 4672** on the router to the machine: the first
   gives a High ID, the second lets Kad work. The status bar at the top shows the
   server, whether the ID is high or low, and whether Kad is open or firewalled.
4. In **Sharing**, add the folders to share. Each folder shows what KMule really
   sees: how many files are shared, or why none are (missing folder, no read
   permission, files that cannot be read).
5. In **Downloads**, paste `ed2k://` links, or use **Search**. Each download says
   why it is not moving: no sources, queued (with the best queue position), remote
   queue full, sources with Low ID, unreachable sources.

**Server lists.** KMule knows two server lists by name, and both are optional:
tick or untick them in **Settings**, and add any number of lists and servers of
your own.

| List | Default | Why |
|---|---|---|
| eMule Security, `https://upd.emule-security.org/server.met` | on | Checked by its maintainers, and the list aMule ships as its default. 20 servers on 2026-12-31. |
| shortypower.org, `https://shortypower.org/server.met` | off | Named as a source by aMule's documentation, but gathered from several sources: on 2026-12-31 it held 16 servers the curated list leaves out. Nothing found says they are fake, and nothing says who checked them. |

Other addresses that guides still quote (gruk.org, peerates.net) no longer serve
a server list. A server sees the searches of its users and the names of the
files they share, so a wider list is your choice, not a default. KMule never
adds servers that other servers or clients suggest, which is how fake servers
spread. While no chosen list can be fetched, KMule uses the servers they held the
last time; it does not come with a list of its own. Sources:
[aMule docs, eD2k servers](https://amule-org.github.io/docs/p2p-networks/ed2k/servers),
[aMule wiki, safe list of servers](https://wiki.amule.org/wiki/Keep_a_safe_list_of_servers).

The Kad node list comes from `https://upd.emule-security.org/nodes.dat`; it can
be changed in **Settings**, like the protocol
obfuscation (on by default, can be made mandatory or turned off). The web port answers
both `http://` and `https://`, the latter with a certificate KMule makes for itself
(its fingerprint is in the log and in Settings). Even so, keep the web interface on
the local network, and put a reverse proxy or a VPN in front of it before exposing it.

### Folder permissions

KMule runs as the `kmule` user. In an unprivileged LXC, a host folder mounted into
the container must be readable (and, for the downloads, writable) by that user as
the host sees it: the container's uid plus 100000 with the default mapping. The
installer prints the uid at the end. For example, for uid 999:

```bash
chown -R 100999:100999 /mnt/data/kmule      # on the Proxmox host
```

A share that KMule cannot read is reported in the **Sharing** page instead of
being silently empty.

## The interface

- **Transfers**: downloads with a bar of the file's parts (complete, being
  received, and how many sources have each missing one), priority, categories,
  and the reason a download is not moving. A download opens to show its sources:
  client and version, address, how it was found, state and queue position, parts
  it has, speed. Three more views list the uploads in progress, the upload queue
  and all open connections.
- **Long lists**: a compact view with one line per download; filters by state
  (receiving, waiting, stalled, paused) with counts, by category and by words in
  the name; active downloads on top; columns you can hide. Rows are selected with
  the mouse (Ctrl, Shift) or the keyboard (arrows, Shift, Space, Ctrl+A), and one
  action (pause, resume, priority, category, copy links, remove after a
  confirmation) applies to all of them, from the bar at the bottom or from the
  right-click menu. Long names are cut in the middle so that their end stays
  readable. The view is remembered by the browser.
- **Search**: several searches side by side in tabs, on the connected server, on all
  servers, on Kad or on everything; filters for type, size, sources and extension; files already shared or
  being downloaded are marked.
- **IP filter**: KMule refuses connections, sources, servers and Kad contacts
  whose address is in a block list. The list (eMule's `ipfilter.dat` or the
  PeerGuardian text format, also zipped) is downloaded from
  `https://upd.emule-security.org/ipfilter.zip` and refreshed every seven days;
  the address, the level and the interval are in Settings.
- **Sharing**: a file added to a shared folder is noticed within a minute or so, and
  **Read again** looks at once. Between one full reading and the next (ten minutes,
  more where the folders are slow) only the folders' times are looked at, so large
  shares do not keep the disks busy.
- **Temporary folder**: KMule deletes the part files of downloads you remove and
  nothing else. A part file whose `.part.json` is lost or damaged is left alone and
  shown on the Overview page: add its link again and the good parts are kept, or
  delete it there. Files of other programs in that folder are not touched.
- Every table sorts by its columns. Long tables draw only the rows on screen, and
  the page receives only the downloads that changed, so thousands of downloads do
  not slow the page down. The engine never waits for the interface: they are
  separate, and a closed browser costs nothing.

### Languages

The interface is available in English, Italian, Spanish, French, German,
Portuguese, Russian, Simplified Chinese, Japanese and Arabic (written right to
left), chosen from the menu at the bottom of the side bar; the first time it
follows the browser. Numbers and dates follow the language.

Only English and Italian were written and read by the project's author. **The
other eight are machine translations that no native speaker has reviewed yet**:
expect some awkward wording, and corrections are welcome. Each language is one
file in `internal/web/static/lang/`, listed in `index.json`; a text missing from
a language is shown in English, and `go test ./internal/web` checks every file
against English (unknown keys, empty texts, placeholders, plural forms). Counts
follow each language's plural rules, as the browser knows them: a text holds its
forms as `{0|one:file|other:files}`, with the classes the language has (Russian
`few`, Arabic `two`, `few` and `many`). Japanese and Chinese need none; Russian
and Arabic have forms for part of their texts, and the rest keeps a wording that
reads the same with any number.

## Preview

A download can be looked at while it is still coming in, and a finished file
too, without copying it anywhere: the file stays on the machine KMule runs on
and only the stretch a player asks for travels. In Transfers the row menu has
**Preview**, and so has every file on the Sharing page.

- Video and audio play in the page when the browser knows the format (MP4,
  WebM, MP3, Ogg, FLAC, WAV). AVI and most Matroska files need a player: **Link
  for an external player** gives an address for VLC, mpv and the like. It
  serves that one file, needs no login and stops working after six hours.
- Pictures are shown, text files show their first 64 KB, ZIP archives show
  the list of their files (other archive formats are not read).
- **Fetch the first and the last part first** does what eMule's preview
  option did: most players need both ends of a file to start and to seek.
- Only parts that passed verification are ever sent. Where data is missing
  the answer says so (HTTP 416 and the list of what is there); nothing is
  filled in.
- When playing reaches a part that has not arrived, the page says so and
  goes on from the same place once the part is there.
- The type is read from the file's first bytes, not from its name. A program
  called `film.avi`, or a name like `film.avi.exe`, is flagged and never
  shown. HTML, SVG and scripts are never opened in the page either.

There is no transcoder: KMule does not convert formats, so what the browser
cannot play goes to an external player. The calls are listed at the top of
[`internal/web/preview.go`](internal/web/preview.go). Tried with finished
files of each kind in a browser and with ffprobe through the player link,
and with unfinished downloads both between two KMule on one machine and from
the real network. VLC and mpv themselves have not been tried.

## Desktop client

![The desktop client connected to a server, with 400 made-up downloads](docs/img/desktop.png)

The same interface, in a window of its own. It works in two ways, also together,
and the top of the side bar always says which KMule you are looking at:

- **This computer**: KMule runs inside the program. Nothing else to install, no
  password, and no port open for the interface.
- **A server**: the window of a KMule that runs elsewhere. Downloads stay there and
  go on with the client closed. Several servers can be saved.

What the browser does not do: `ed2k://` links open in it (if you say so, and it asks
before adding), the icon beside the clock keeps KMule running with the window
closed, a notification for each finished download, system folder dialogs, opening
finished files, [previews](#preview) in the system's player, start with the system.

**Connecting to a server.** Type its address. The first time, the client shows the
fingerprint of the server's certificate: compare it with the one in the server's log
or under Settings. From then on any other certificate is refused, and it never falls
back to plain HTTP by itself. A KMule older than the HTTPS support is reached over
HTTP and marked as not encrypted: update it. The password is kept by the system
(Credential Manager, keychain, Secret Service); where there is none, it is not saved.

**Building it**, on any machine with Go 1.26 or later, no C compiler needed. The
packages end up in `dist/`:

```bash
./scripts/build-desktop.sh windows/amd64 darwin/arm64 linux/amd64
```

| System | It needs | Notes |
|---|---|---|
| Windows 10 and 11 | WebView2, part of Windows 11 | Not signed: SmartScreen may warn |
| macOS | Nothing | Not signed by Apple: a downloaded copy has to be let through once, see the README in the package |
| Linux | GTK 4 and WebKitGTK 6.0 (`libgtk-4-1 libwebkitgtk-6.0-4`) | On GNOME the icon beside the clock needs the AppIndicator extension; without it, closing the window minimises it |

Limits: VPN and kill switch exist only where KMule runs on Linux with its helper, so
not for a local KMule on Windows or macOS. The client was tried on Windows and
Linux; the macOS package has only been built, never run.

## Sonarr, Radarr and the like

The *arr programs only know torrents and Usenet. KMule presents itself to them
as a Torznab indexer and as a qBittorrent download client, so that Sonarr,
Radarr, Prowlarr, Lidarr and the others search and download on eD2K and Kad
with no bridge container. It is off by default and has a key of its own:
**Settings → Sonarr, Radarr and the like**. Setup, paths, hard links and what
was tried with each program: [docs/arr.md](docs/arr.md).

## VPN

KMule can run behind OpenVPN tunnels made from the `.ovpn` files that a provider
lets you export. There are no provider accounts or tokens in the program: you
import the files, each with its user name and password, on the **VPN** page.

- **Several profiles, in order.** The first enabled one is the preferred tunnel.
  When it stops working, or stays connected but carries no traffic, KMule moves
  to the next one.
- **A controlled return.** While on a backup profile, the preferred one is tested
  every few minutes beside the tunnel in use, without moving any traffic. KMule
  goes back only after it answered every test for the chosen time (30 minutes by
  default) and never before a minimum stay on the backup. A return that does not
  last doubles the time asked, so the tunnels do not bounce. "Return now" does
  it by hand.
- **Kill switch, your choice.** On by default: a firewall rule lets the traffic
  of KMule's user leave only through the tunnel; the web interface stays
  reachable. KMule also checks for itself: with the VPN on and no tunnel up, it
  opens and accepts no connection. During a change of tunnel nothing leaves on
  the plain network. It can be switched off on the VPN page: KMule then goes on
  over the plain connection, with your real address, whenever no tunnel is up.
  The switch was checked in the helper's logic and in the interface, not against
  a live tunnel.
- **Imported files are checked.** A file with directives that run programs, load
  plugins or write files is refused; unknown directives are left out and listed.
- **DNS.** In Settings you can give the resolver KMule uses for its own lookups,
  for example a Pi-hole or AdGuard Home, and test what a name resolves to. With
  the VPN on, a resolver on the local network is reached outside the tunnel (only
  the DNS questions go there); with none set, KMule uses the one the VPN gives.

How it is built: tunnels and firewall need root, KMule does not. A small helper,
the same program started as `kmule -vpn-helper`, runs as root and does only that;
`install.sh` installs it as the service `kmule-vpn`, with `openvpn` and `nftables`.
In a Proxmox container the script also allows the tunnel device
([OpenVPN in LXC](https://pve.proxmox.com/wiki/OpenVPN_in_LXC)); a container made
before this needs `--update` and one restart. For Docker use
`docker/kmule-vpn/compose.yaml`, which adds `NET_ADMIN` and `/dev/net/tun`.

Tested with two real OpenVPN 2.6 servers on a private network: import and refusal
of a file with a script, tunnel up, kill switch (KMule's user cannot reach the
plain network, root can), failover when the preferred server stops, return after
the stable time, doubled time after a relapse, all servers down, helper stopped,
VPN switched off. Not tested: a commercial provider, a real Proxmox host, the
systemd unit.

What to expect: most providers do not forward ports, so behind them KMule has a
Low ID and a firewalled Kad. On Kad it then tests its UDP port: with it open,
other clients reach it with one UDP packet and the status bar says "reachable
over UDP". Otherwise it looks for a buddy, an open node that passes connection
requests on, and the status bar says so when it has one.
Two nodes that are both firewalled still cannot reach each other. Every change of tunnel changes the public address
and interrupts the transfers, which then resume. The password of a profile is
kept in a file readable only by KMule's user and root, not encrypted.

## Planned next

Installation on real hosts and longer runs on the real network, with the fixes they
will call for. Then the gaps listed under the known limits.

## Development

```bash
go test ./...
go build -o kmule ./cmd/kmule && ./kmule -data ./data/dev -listen 127.0.0.1:4711
```

Standard library only, no external modules; the desktop client is a module of its
own in `desktop/`, so its libraries never reach the server. `cmd/ed2k-testserver` is a minimal
eD2K server for lab tests, and `cmd/kmule-loadtest` serves the interface over
thousands of made-up downloads to measure it. Setting `KMULE_DEBUG=1` logs every
packet exchanged with other clients.

The earlier engine trial (aMule 3.2.0 against MyMule 1.4.1) is still available and
optional: see [trial/README.md](trial/README.md).

## What you share

KMule is a file sharing program: while it downloads a file it also offers the parts it
has, and it offers every file in the shared folders. What you download and share, and
whether you may under the law where you live, is your responsibility.

Most of KMule's code is written by Claude, Anthropic's AI model, under the direction of
the maintainer.

## Licence

GNU General Public License, version 2 or later: see [LICENSE](LICENSE). KMule's
code is written from scratch; eMule and MorphXT, whose behaviour it follows, are
under the same licence. The licences of Go and of the desktop client's libraries are
in [THIRD_PARTY.txt](THIRD_PARTY.txt); the macOS and Linux desktop clients, which
contain an Apache 2.0 library, are distributed under the GPL version 3.

---

<a id="italiano"></a>

---

<p align="center"><img src="docs/img/icon.svg" width="120" alt="KMule"></p>
<h1 align="center">KMule (Italiano)</h1>
<p align="center"><b>Un client eDonkey (eD2K) e Kad scritto da zero per i server.</b><br>
Proxmox LXC · Docker · VM · un solo eseguibile statico · interfaccia web integrata</p>
<p align="center"><a href="#kmule">English</a> · <b>Italiano</b></p>
<p align="center">
<a href="#in-breve">In breve</a> ·
<a href="#avvio-rapido">Avvio rapido</a> ·
<a href="#come-è-fatto">Com'è fatto</a> ·
<a href="#stato">Stato</a> ·
<a href="#installazione">Installazione</a> ·
<a href="#linterfaccia">Interfaccia</a> ·
<a href="#client-desktop">Client desktop</a> ·
<a href="#vpn-1">VPN</a>
</p>
<p align="center"><b>➜ <a href="https://konjikinoyami1991.github.io/KMule/">Apri il costruttore di comandi</a></b>: scegli dove va KMule, copia un comando, incollalo.</p>

KMule ha un motore proprio: non è uno strato sopra aMule. Il riferimento per le
funzioni è eMule classico e la mod MorphXT, aggiornati a quello che fanno le
versioni e le mod di eMule di oggi. Un [client desktop](#client-desktop) fa
girare KMule in una finestra sua, oppure si collega a quello sul tuo server. Niente release: KMule si compila e si installa con i comandi qui
sotto, direttamente da questo repository.

## In breve

| | Cosa fa KMule oggi |
|---|---|
| **Reti** | Server eD2K e Kad, con offuscamento del protocollo tra client e su Kad |
| **Trasferimenti** | Mappa delle parti per file, fonti con client, stato e posizione in coda, priorità, categorie |
| **Liste lunghe** | Righe compatte, filtri per stato e nome, selezione multipla, azioni di gruppo, menu col tasto destro; fluida con migliaia di download |
| **Ricerca** | Il server collegato, tutti i server, Kad o tutto insieme; più ricerche in schede; filtri per tipo, dimensione, fonti, estensione |
| **Condivisione** | Cartelle condivise con la diagnosi di cosa non viene condiviso e perché |
| **Protezione** | Filtro IP con aggiornamento automatico; VPN con più profili `.ovpn`, riserva, ritorno controllato e blocco del traffico |
| **DNS** | Un resolver a tua scelta, come Pi-hole o AdGuard Home, con prova |
| **Esecuzione** | Un eseguibile senza dipendenze, utente senza privilegi, servizio systemd, interfaccia web in dieci lingue, chiara e scura |
| **Desktop** | Un client per Windows, macOS e Linux: KMule su questo computer, o la finestra di un KMule su un server |

**KMule è giovane: provalo prima di farci affidamento.** Tutto ciò che è in
tabella è stato provato in laboratorio con aMule 3.2.0, un server eD2K di prova e
due server OpenVPN. Sulla rete vera per ora ha girato su una sola macchina
Windows, ed è stato installato su un host Proxmox vero. I dettagli
sono in [Stato](#stato).

Le schermate sono all'inizio della pagina, nella parte in inglese; vengono dal
laboratorio, con nomi di file inventati e indirizzi di reti private o riservate alle prove.

## Avvio rapido

```bash
git clone <questo repository> KMule && cd KMule

# Proxmox LXC (sull'host, come root)
./proxmox/create-kmule-lxc.sh

# Docker
docker compose -f docker/kmule/compose.yaml up -d --build

# VM o qualunque server Debian o Ubuntu (come root)
./install.sh
```

Poi apri `http://<indirizzo>:4711` e inserisci il codice di configurazione
stampato dall'installatore. Porte: TCP 4662 e UDP 4672 per la rete, TCP 4711 per
l'interfaccia web. Opzioni e aggiornamenti sono in [Installazione](#installazione).

## Come è fatto

Lo schema è nella parte in inglese, in [How it is built](#how-it-is-built). In
breve: un solo eseguibile che gira come utente senza privilegi e contiene motore,
interfaccia web e API; un assistente facoltativo con i permessi di root che fa
solo tunnel OpenVPN e regole del firewall. Il motore non aspetta mai
l'interfaccia, e l'interfaccia chiede solo ciò che è cambiato. Go, solo libreria
standard.

## Stato

| Tappa | Contenuto | Stato |
|---|---|---|
| 1 | Download e upload con altri client eD2K, server eD2K, ricerca, interfaccia web, cartelle condivise con diagnosi | fatta, vista sulla rete vera |
| 2 | Offuscamento del protocollo tra client (**fatto**), Kad (**prima versione fatta**), filtro IP (**fatto**), VPN e DNS (**fatti**), ID basso tramite server (**fatto**), scambio fonti (**fatto**), ID basso su Kad (**fatto**), fonti e ricerca su tutti i server (**fatto**), richiesta UDP alle code (**fatto**), blocchi compressi (**fatto**), offuscamento verso il server (**fatto**), riparazione AICH delle parti danneggiate (**fatta**) | fatta, con i limiti elencati sotto |
| 3 | Crediti con identificazione sicura (**fatti**), controllo degli slot (**fatto**), PowerShare e priorità dei file (**fatti**), protezione basata sul comportamento (**prime regole fatte**) (le idee di MorphXT, aggiornate) | fatta, con i limiti elencati sotto |

Visto sulla rete vera, su una macchina Windows nell'arco di un giorno: server, Kad
e ricerca; ID alto e ID basso; download completi, fra cui immagini di Linux e un
programma da 177 MB con lo SHA-256 uguale a quello ufficiale; più di 200 download
insieme con l'interfaccia sempre fluida; i primi upload a sconosciuti, circa
285 MB; le ricerche dell'interfaccia per gli *arr, chieste a mano.

Provato in laboratorio, contro aMule 3.2.0 e un server eD2K di prova su una rete privata:

- hash eD2K uguali a quelli di aMule; file di una e di più parti, e di dimensione
  multipla esatta della parte, scaricati da aMule e verificati con SHA-256;
- un file da 30 MB in più parti e uno piccolo inviati ad aMule e verificati;
- accesso al server con ID alto, offerta dei file, richiesta di fonti e ricerca
  per parole chiave;
- connessioni offuscate nei due sensi, con aMule impostato per rifiutare quelle
  in chiaro;
- Kad con aMule su una rete privata: i nodi si trovano e si verificano su UDP
  offuscato, il controllo della porta riesce, le parole chiave pubblicate da KMule
  vengono conservate da aMule e ritrovate tramite lui; fonti pubblicate e trovate
  tra nodi KMule;
- fonti Kad con aMule nei due versi: aMule pubblica la fonte di un file sui nodi
  KMule, un altro KMule la trova lì e scarica il file da aMule; KMule pubblica
  una fonte, aMule la trova via Kad e scarica il file (entrambi verificati con
  SHA-256);
- l'interfaccia sotto carico (`cmd/kmule-loadtest`, 5.000 download con 60 fonti
  ciascuno, 300.000 fonti): 26 righe di tabella nella pagina qualunque sia la
  lunghezza della lista, un ridisegno completo in circa 12 ms, la lista
  restituita dal motore in circa 80 ms e inviate solo le righe cambiate, 60
  fotogrammi al secondo durante lo scorrimento in Chromium senza schermo;
- ID basso tramite server: un KMule con la porta chiusa riceve un ID basso dal
  server di prova; un KMule con ID alto e aMule chiedono ciascuno al server una
  callback, il nodo con ID basso si collega a loro e scaricano il suo file
  (controllato con SHA-256);
- scambio fonti con aMule nei due sensi: un KMule senza server né Kad, con aMule
  come unica fonte, ha imparato da aMule una seconda fonte e ha finito il file
  da entrambe; aMule ha chiesto fonti a quel KMule e ne ha ricevuta una (file
  controllato con SHA-256);
- ID basso su Kad, con i buddy: un KMule con la porta chiusa e senza server ha
  trovato un KMule aperto come buddy, ha tenuto il collegamento con lui e ha
  pubblicato il suo file con l'indirizzo del buddy; un altro KMule e aMule hanno
  trovato quella fonte in Kad, hanno chiesto al buddy, sono stati richiamati dal
  nodo dietro firewall e hanno scaricato il file (controllato con SHA-256).
  Anche al contrario: aMule con la porta chiusa ha preso un KMule come buddy, e
  un altro KMule ha scaricato il file di aMule passando da lui (controllato con
  SHA-256);
- callback diretta via UDP su Kad: un KMule con la porta TCP chiusa ha fatto
  provare la sua porta UDP (aMule e un altro KMule hanno risposto alla prova),
  si è pubblicato come fonte che non ha bisogno di buddy e si è collegato a chi
  glielo chiedeva con un solo pacchetto UDP: un altro KMule e aMule hanno
  scaricato così il suo file (controllato con SHA-256 e `cmp`);
- fonti e ricerca su tutti i server: con due server di prova, un KMule
  collegato al primo ha trovato con la ricerca, e poi scaricato, un file che
  aveva solo un client del secondo server (controllato con SHA-256), con Kad
  spento;
- richiesta UDP alle code: un KMule in attesa nella coda di un altro KMule ha
  mantenuto il posto con un pacchetto UDP offuscato per giro al posto di una
  connessione TCP, e ha ricevuto la sua posizione;
- blocchi compressi: un file di testo da 25 MB è passato da KMule a KMule e da
  KMule ad aMule come 10,9 MB sulla rete (entrambi controllati con SHA-256);
- connessione offuscata al server: accesso, ricerca e fonti attraverso lo
  scambio di chiavi e il flusso cifrato, con il server di prova;
- AICH: l'albero degli hash dà la stessa radice di aMule per file di un blocco,
  di una parte, di due parti esatte e di più parti; con un byte rovinato apposta,
  un nodo KMule ha riparato la sua parte con i dati di recupero di aMule, e aMule
  ha riparato la sua con quelli di KMule, riprendendo un solo blocco da 180 KB
  invece della parte da 9,28 MB;
- crediti e identificazione sicura: KMule ha verificato la firma di aMule e aMule
  ha indicato il nodo KMule come identificato;
- la coda di upload con cinque client (tre KMule, aMule, un altro KMule) su un
  solo slot: il client da cui l'uploader aveva preso 40 MB è passato davanti a
  chi aspettava da più tempo, con un vantaggio che cala man mano che viene
  servito; i turni passano ogni 10 MB; il client che chiede un file in
  PowerShare è salito subito in cima ed è stato servito di nuovo dopo ogni turno;
- un file da 4,7 GB (offset a 64 bit, AICH con posizioni a 32 bit): aMule lo ha
  scaricato da KMule e KMule da aMule, identico byte per byte, ogni volta con un
  byte rovinato apposta e un solo blocco da 180 KB riparato;
- installazione in un container Debian 13 e immagine Docker.

Non ancora provato: KMule su Linux sulla rete vera, sessioni di più giorni, lo
script Proxmox su un host vero, i NAS, provider VPN veri, il client per macOS, i
veri programmi *arr sulla rete vera, una callback chiesta a un aMule con ID
basso, aMule o eMule come buddy di un KMule.

Limiti noti, che sulla rete vera contano:

- L'offuscamento copre le connessioni tra client, Kad e la connessione al
  server (quando il server ha una porta per l'offuscamento). Le richieste UDP
  agli altri server sono ancora in chiaro. Il lato server è stato provato solo
  con il server di prova di KMule.
- I crediti seguono la formula di eMule e contano solo per un client che ha
  provato la propria identità (o il cui hash utente non si è mai presentato con
  una chiave). La chiave d'identità è la RSA a 384 bit del protocollo, tenuta in
  `identity.json` nella cartella dei dati: conserva quel file con il resto dei
  dati, altrimenti i crediti guadagnati presso gli altri client vanno persi.
- PowerShare si imposta per ogni file nella pagina Condivisione: attivo, attivo
  finché il file non è stato inviato un numero scelto di volte la sua
  dimensione, oppure attivo finché il file è raro. Raro vuol dire al massimo N
  fonti complete, prese come valore centrale di ciò che i client che chiedono il
  file riferiscono nelle loro richieste (la richiesta estesa di eMule); finché
  nessuno riferisce, il file conta come raro. I client che chiedono un file in
  PowerShare passano davanti a tutti gli altri nella coda. La priorità di un
  file (da molto bassa a release) moltiplica il punteggio con i valori di eMule.
  Si impostano su un file o su tutti quelli lasciati dal filtro per nome. La
  modalità per i file rari è stata vista funzionare tra nodi KMule; aMule ha
  accettato senza problemi le richieste estese di KMule, ma le sue segnalazioni
  non sono state osservate.
- Gli slot di upload sono automatici per le nuove installazioni: il limite di
  upload diviso per la velocità cercata per slot (50 KB/s se non la cambi), da
  2 a 100; senza limite, 20 o più al crescere dell'upload. Quando tutti gli slot
  sono occupati e insieme restano sotto l'85% del limite per dieci secondi, con
  client in attesa, se ne apre uno in più, fino al doppio del numero normale. Un
  turno in uno slot finisce dopo 10 MB o un'ora quando qualcuno aspetta; un
  indirizzo tiene al massimo due slot. Un'installazione fatta prima di questa
  versione conserva il suo numero fisso di slot finché non lo porti a 0 nelle
  impostazioni. L'apertura di slot in più per i client lenti è coperta solo da
  test unitari: in laboratorio non ci sono client lenti.
- La protezione nega l'upload per due ore a un client che presenta l'hash utente
  di KMule stesso, cambia hash utente più di tre volte in un'ora dallo stesso
  indirizzo e porta, chiede lo stesso file prima di 590 secondi per quattro
  volte (la regola di eMule), o ha inviato almeno due blocchi danneggiati pari
  al 32% o più di quanto ha inviato per una parte riparata. Un indirizzo resta
  in coda con tre client al massimo. Nessuna regola guarda i nomi dei client o
  le stringhe delle mod. I client rifiutati sono elencati in Trasferimenti, dove
  il blocco si può togliere, e tutto si può spegnere nelle impostazioni. Le
  regole sono coperte da test unitari e un normale download di aMule è passato
  indenne; nessuna regola ha ancora incontrato un vero client scorretto. I
  blocchi restano anche dopo un riavvio.
- AICH ripara una parte solo quando l'hash AICH del file è fidato: è arrivato
  con il link (campo `h=`), oppure dieci fonti a indirizzi diversi hanno riferito
  lo stesso (la regola di eMule). L'hash non viene ancora preso dai risultati di
  ricerca né da Kad. I file condivisi prima di questa versione vengono passati
  un'altra volta, in sottofondo, per costruire il loro albero.
- Kad raggiunge le fonti con la porta aperta, quelle dietro firewall che hanno
  un buddy e quelle dietro firewall che accettano la callback diretta via UDP
  (fonti di tipo 6). Un KMule dietro firewall prova la propria porta UDP, e se è
  aperta viene raggiunto direttamente e non cerca un buddy. Non confermato:
  KMule che scarica così da un aMule dietro firewall, perché aMule fa la sua
  prova UDP solo tramite nodi con cui non ha mai parlato, che un laboratorio di
  quattro nodi non ha; lo stesso vale per la prova di KMule sulla rete vera,
  dove sceglie questi sconosciuti da una ricerca dentro Kad. La prova non segue
  una porta UDP cambiata dal router: dietro un router così KMule passa da un
  buddy. Un buddy serve un client alla volta, come in eMule, e con
  l'offuscamento impostato su obbligatorio non si usano né il buddy né la prova
  UDP, perché non possono chiederlo. Quello che Kad conserva per la rete si
  perde al riavvio.
- Le richieste agli altri server via UDP (fonti e ricerca "globale") sono state
  provate solo con il server di prova di KMule, scritto a partire dai formati
  del sorgente di aMule: i server veri possono differire nei dettagli. Le fonti
  con ID basso segnalate da un altro server vengono scartate, perché solo quel
  server può richiamarle.
- Il cambio della porta TCP o delle cartelle di download vale dopo un riavvio.

## Installazione

**[Il costruttore di comandi](https://konjikinoyami1991.github.io/KMule/)** è una pagina
che scrive per te i comandi qui sotto: dove va KMule (Proxmox LXC, Docker con le
note per Synology, QNAP e UGREEN, una VM, un server o un Raspberry Pi con Linux,
il client desktop), installazione, aggiornamento o rimozione, le opzioni, le
cartelle e i dischi da usare. I suoi comandi scaricano il repository da soli (la forma a un solo
comando qui sotto); una spunta passa a un clone già presente sulla macchina.
La pagina non manda le tue scelte a nessuno e funziona anche senza rete: apri
[`docs/index.html`](docs/index.html) dal tuo disco.

**Windows (versione di prova).** `./scripts/build-windows.sh` costruisce
`dist/kmule-windows-amd64.zip` su qualsiasi macchina con Go: un solo `kmule.exe`
con l'interfaccia web dentro, che tiene tutto in una cartella `data` accanto a
sé e apre l'interfaccia su `http://127.0.0.1:4711`. Su Windows non ci sono VPN
né kill switch, e la pagina VPN lo dice; nemmeno il servizio. Il resto è nelle
note del pacchetto ([`windows/LEGGIMI.txt`](windows/LEGGIMI.txt)).

**Un solo comando su una macchina senza browser.** Il comando scarica il
repository in `/root/kmule` e avvia l'installazione; non devi copiare nulla
sulla macchina prima. Aggiungi dopo lo script gli stessi argomenti di sotto
(`--mount ...`, oppure `--update <CTID>` per aggiornare):

```bash
bash -c 'set -o pipefail; mkdir -p "$0" && { U="https://github.com/$1/archive/refs/heads/main.tar.gz"; if command -v curl >/dev/null; then curl -fsSL "$U"; else wget -qO- "$U"; fi; } | tar -xz --strip-components=1 -C "$0" && cd "$0" && shift && exec "$@"' /root/kmule KonjikiNoYami1991/KMule \
  ./proxmox/create-kmule-lxc.sh
```

**Proxmox LXC** (sull'host Proxmox, come root, dalla cartella del repository):

```bash
./proxmox/create-kmule-lxc.sh
# una cartella dell'host per i download, un disco USB condiviso in sola lettura:
./proxmox/create-kmule-lxc.sh \
  --mount /tank/downloads:/srv/kmule:downloads \
  --mount UUID=1234-ABCD:/mnt/films:ro:share
# aggiungere spazio a un container che esiste già:
./proxmox/create-kmule-lxc.sh --add-mounts <CTID> --mount /tank/media:/mnt/media:ro
# aggiornare un container esistente dopo `git pull` (o dopo lo scaricamento qui sopra):
./proxmox/create-kmule-lxc.sh --update <CTID>
# togliere KMule da un container; il container, le impostazioni e i download
# restano (--purge toglie anche le impostazioni):
./proxmox/create-kmule-lxc.sh --uninstall <CTID>
# un container nuovo con un indirizzo fisso al posto del DHCP:
IP=192.168.1.50/24 GATEWAY=192.168.1.1 ./proxmox/create-kmule-lxc.sh
# dare un indirizzo fisso a un container che esiste (IP=dhcp torna indietro):
IP=192.168.1.50/24 GATEWAY=192.168.1.1 ./proxmox/create-kmule-lxc.sh --network <CTID>
```

Lo script crea un container Debian 13 non privilegiato, ci compila KMule dentro e
avvia il servizio `kmule`. Le altre impostazioni (`CTID`, `STORAGE`, `BRIDGE`,
`DISK`, `MEMORY`, `CORES`) sono elencate in testa allo script.

Il container prende l'indirizzo dal DHCP, se non gliene dai uno: `IP` è
l'indirizzo con il prefisso, `GATEWAY` il router, e `DNS` (uno o più server,
separati da uno spazio) e `VLAN` (un tag da 1 a 4094) servono alle reti che li
usano. I valori vengono controllati prima di creare qualcosa (il gateway deve
stare nella rete dell'indirizzo, e lo script avvisa e aspetta dieci secondi se a
quell'indirizzo risponde già qualcuno), e le ultime righe mostrano l'indirizzo
verso cui inoltrare le due porte. `--network` cambia solo l'indirizzo, il
gateway e, se ne indichi uno, il tag VLAN (`VLAN=0` lo toglie) della prima
scheda di rete: il suo indirizzo MAC e tutto il resto restano, e il container
viene riavviato. In questo modo si imposta solo IPv4.

Un montaggio è `SORGENTE:DESTINAZIONE[:ro][:downloads|:share]`: la sorgente è una
cartella dell'host o un disco fisico, la destinazione è dove compare dentro il
container, e le scegli entrambe. `downloads` ne fa la cartella dei download di
KMule, `share` una cartella condivisa. Un disco si indica con l'UUID o
l'etichetta del suo file system, che non cambiano da un avvio all'altro come fa
`/dev/sdb1`; `./proxmox/create-kmule-lxc.sh --list-disks` li mostra. Per un disco
lo script chiama [`scripts/mount-disk.sh`](scripts/mount-disk.sh), che:

- non formatta e non ripara mai: una partizione senza un file system che sa
  montare viene rifiutata;
- aggiunge a `/etc/fstab` una riga con `nofail`, così l'host si avvia
  normalmente anche senza il disco (viene tenuta una copia del file di prima);
- rende non scrivibile la cartella vuota su cui il disco viene montato, così
  quando il disco manca nulla riempie per sbaglio il disco di sistema: KMule
  segnala che la cartella non è scrivibile;
- monta i dischi NTFS, exFAT e FAT per l'utente del container, dato che non
  hanno permessi Unix. Sugli altri file system cambiano proprietario solo `temp`
  e `incoming` del montaggio dei download; per ogni altra cartella in cui KMule
  deve scrivere, lo script stampa il `chown` esatto.

Un disco collegato dopo l'avvio si monta con `mount /mnt/kmule/<nome>`, poi
`pct reboot <CTID>`. `DRY_RUN=1` davanti al comando stampa i passi e non cambia
nulla. La creazione del container e l'installazione di KMule al suo interno sono
state fatte su un vero host Proxmox (x86-64, `local-lvm`, `vmbr0`). Montaggi,
dischi USB, indirizzi fissi, `--network`, `--update` e `--uninstall` no: lo script dei dischi è stato eseguito
su immagini di prova (ext4), quei passi del container contro un sostituto di
`pct`.

**Linux: VM, server, Raspberry Pi** (anche dentro un LXC esistente), come root,
dalla cartella del repository:

```bash
./install.sh
# facoltativo, alla prima installazione (più cartelle condivise si separano con ":"):
KMULE_DOWNLOADS=/percorso/download KMULE_SHARE=/percorso/condivisa:/un/altro ./install.sh
# un disco fisico, montato ora e a ogni avvio, come cartella dei download:
./install.sh --mount UUID=1234-ABCD:/mnt/usb:downloads
# togliere il programma e i suoi servizi; impostazioni e download restano:
./install.sh --uninstall
# anche le impostazioni (download e cartelle condivise non vengono mai cancellati):
./install.sh --uninstall --purge
```

Rilanciarlo è l'aggiornamento: ricompila e riavvia KMule, e conserva
impostazioni e dati. Lo stesso script serve questi sistemi:

| Sistema | Servizio | Provato |
|---|---|---|
| Debian 12 e 13, Ubuntu 24.04 | systemd | sì, x86-64 |
| Fedora, Rocky Linux 9 (la famiglia RHEL) | systemd | sì, x86-64 |
| Arch | systemd | sì, x86-64 |
| openSUSE Leap 15.6 e Tumbleweed | systemd | sì, x86-64 |
| Alpine 3.20 e 3.22 | OpenRC | sì, x86-64 (prima `apk add bash`) |
| Raspberry Pi OS, arm64, ARM a 32 bit | systemd | il programma parte in emulazione (arm64, ARMv6); lo script di installazione lì non è stato eseguito |

"Provato" vuol dire installazione, aggiornamento, rimozione e una seconda
installazione in un container con il gestore dei servizi del sistema in
funzione, non su hardware vero. Per compilare serve Go 1.24 o successivo: lo
script usa il pacchetto del sistema quando è abbastanza recente, altrimenti il
Go attuale da go.dev, controllato con il suo SHA-256. Dove è attivo `firewalld`
o `ufw` apre la porta web e le due porte eD2K, e le richiude alla rimozione
(`KMULE_FIREWALL=0` lascia stare il firewall; questa parte non è stata eseguita
contro un firewall vero). Sulla famiglia RHEL OpenVPN, che serve solo per il
supporto VPN, arriva da EPEL. Altri sistemi (i BSD, un Linux senza uno di quei
gestori di pacchetti) non sono supportati dallo script; `go build ./cmd/kmule`
dà comunque il programma.

**Windows e macOS.** Non c'è un installatore né un download pronto: il
[client desktop](#client-desktop) si costruisce dal sorgente con
`./scripts/build-desktop.sh`, e il costruttore scrive anche quel comando.

**Docker** (un NAS o qualsiasi macchina con Docker e Compose), dalla radice del repository:

```bash
mkdir -p data/kmule/state data/kmule/downloads data/kmule/shared
docker compose -f docker/kmule/compose.yaml up -d --build
docker compose -f docker/kmule/compose.yaml logs kmule   # mostra il codice di configurazione
# aggiornare: scarica il nuovo sorgente, poi
docker compose -f docker/kmule/compose.yaml up -d --build
# togliere il container e la sua immagine; le cartelle dei dati restano:
docker compose -f docker/kmule/compose.yaml down --rmi local
```

Il container gira come utente `1000:1000`, salvo indicazione diversa in
`KMULE_UID` e `KMULE_GID`; le tre cartelle devono appartenere a quell'utente. La
cartella da condividere è il volume montato su `/shared` in
`docker/kmule/compose.yaml`. Per altre cartelle, ognuna nel punto del container
che scegli tu, il costruttore scrive un `mounts.yaml` da passare a
`docker compose` con un secondo `-f`; un disco fisico viene prima montato
sull'host Docker con `scripts/mount-disk.sh`.

L'immagine viene costruita sulla macchina stessa, per il suo processore (la
prima volta Docker scarica l'immagine di Go, circa 300 MB). Su un NAS i comandi
si danno via SSH; il costruttore ha i passi per ognuno. Synology offre Container
Manager per DSM 7.2 sui modelli che elenca, e non su altri come il DS218. Sui
modelli QNAP con processore ARM a 32 bit alcuni container non partono, e QNAP
indica come causa le pagine di memoria da 32K di diversi modelli. I NAS UGREEN
con UGOS Pro hanno un'app Docker. Nessuno dei tre è stato provato su un
dispositivo vero: il percorso Docker è stato eseguito solo su una macchina
Linux x86-64.

## Primo avvio

1. Apri `http://<indirizzo>:4711`. L'interfaccia è in inglese e in italiano.
2. Inserisci il **codice di configurazione** stampato alla fine dell'installazione
   (anche in `journalctl -u kmule`, o nei log di Docker) e scegli una password.
3. Inoltra la **TCP 4662** e la **UDP 4672** sul router verso la macchina: la
   prima dà l'ID alto, la seconda fa funzionare Kad. La barra di stato in alto
   mostra il server, se l'ID è alto o basso e se Kad è aperto o dietro firewall.
4. In **Condivisione** aggiungi le cartelle da condividere. Ogni cartella mostra
   quello che KMule vede davvero: quanti file sono condivisi, oppure perché non ce
   ne sono (cartella mancante, permesso di lettura assente, file illeggibili).
5. In **Download** incolla i link `ed2k://`, oppure usa **Ricerca**. Ogni download
   dice perché non si muove: nessuna fonte, in coda (con la posizione migliore),
   coda remota piena, fonti con ID basso, fonti irraggiungibili.

**Liste di server.** KMule conosce per nome due liste di server, entrambe
facoltative: le spunti o le togli in **Impostazioni**, e aggiungi quante liste e
quanti server tuoi vuoi.

| Lista | All'inizio | Perché |
|---|---|---|
| eMule Security, `https://upd.emule-security.org/server.met` | attiva | Controllata da chi la mantiene, ed è la lista predefinita di aMule. 20 server al 31/12/2026. |
| shortypower.org, `https://shortypower.org/server.met` | spenta | Indicata come fonte dalla documentazione di aMule, ma raccolta da più fonti: al 31/12/2026 conteneva 16 server che la lista curata non include. Non ho trovato nulla che li dica falsi, e nulla che dica chi li ha controllati. |

Altri indirizzi che le guide citano ancora (gruk.org, peerates.net) non servono
più una lista di server. Un server vede le ricerche dei suoi utenti e i nomi dei
file che condividono, quindi una lista più ampia è una tua scelta, non un valore
predefinito. KMule non aggiunge mai server suggeriti da altri server o client,
che è il modo in cui i server falsi si diffondono. Finché nessuna lista scelta è
scaricabile, KMule usa i server che contenevano l'ultima volta; non ne porta una
con sé. Fonti:
[documentazione aMule, server eD2k](https://amule-org.github.io/docs/p2p-networks/ed2k/servers),
[wiki aMule, lista sicura di server](https://wiki.amule.org/wiki/Keep_a_safe_list_of_servers).

La lista dei nodi Kad viene da `https://upd.emule-security.org/nodes.dat`; si
cambia in **Impostazioni**, come l'offuscamento
del protocollo (attivo di norma, si può rendere obbligatorio o spegnere). La porta web
risponde sia a `http://` sia a `https://`, quest'ultimo con un certificato che KMule
si crea da sé (l'impronta è nel registro e in Impostazioni). Tieni comunque
l'interfaccia sulla rete locale e, prima di esporla, mettile davanti un reverse
proxy o una VPN.

### Permessi delle cartelle

KMule gira come utente `kmule`. In un LXC non privilegiato, una cartella dell'host
montata nel container deve essere leggibile (e, per i download, scrivibile) da
quell'utente così come lo vede l'host: l'uid del container più 100000 con la
mappatura predefinita. L'installer stampa l'uid alla fine. Per esempio, con uid 999:

```bash
chown -R 100999:100999 /mnt/data/kmule      # sull'host Proxmox
```

Una condivisione che KMule non riesce a leggere viene segnalata nella pagina
**Condivisione**, invece di restare vuota in silenzio.

## L'interfaccia

- **Trasferimenti**: download con la barra delle parti del file (complete, in
  ricezione, e quante fonti hanno ciascuna parte mancante), priorità, categorie e
  il motivo per cui un download è fermo. Un download si apre per mostrare le sue
  fonti: client e versione, indirizzo, come è stata trovata, stato e posizione in
  coda, parti possedute, velocità. Altre tre viste elencano gli upload in corso,
  la coda di upload e tutte le connessioni aperte.
- **Liste lunghe**: una vista compatta con una riga per download; filtri per
  stato (in ricezione, in attesa, fermi, in pausa) con i conteggi, per categoria e
  per parole nel nome; download attivi in alto; colonne che puoi nascondere. Le
  righe si selezionano con il mouse (Ctrl, Maiusc) o con la tastiera (frecce,
  Maiusc, Spazio, Ctrl+A), e un'azione (pausa, ripresa, priorità, categoria,
  copia dei link, rimozione dopo conferma) vale per tutte, dalla barra in basso o
  dal menu del tasto destro. I nomi lunghi sono tagliati nel mezzo, così la fine
  resta leggibile. La vista viene ricordata dal browser.
- **Ricerca**: più ricerche affiancate in schede, sul server collegato, su tutti
  i server, su Kad o su tutto insieme; filtri per tipo, dimensione, fonti ed estensione; i file già
  condivisi o in download sono segnalati.
- **Filtro IP**: KMule rifiuta connessioni, fonti, server e contatti Kad il cui
  indirizzo è in una lista di blocco. La lista (`ipfilter.dat` di eMule o il
  formato testo PeerGuardian, anche zippata) viene scaricata da
  `https://upd.emule-security.org/ipfilter.zip` e aggiornata ogni sette giorni;
  indirizzo, livello e intervallo sono nelle Impostazioni.
- **Cartella temporanea**: KMule cancella i file parziali dei download che rimuovi e
  nient'altro. Un file parziale che ha perso il suo `.part.json`, o lo ha danneggiato,
  resta dov'è e compare nella Panoramica: aggiungi di nuovo il link e le parti buone
  vengono tenute, oppure eliminalo da lì. I file di altri programmi in quella cartella
  non vengono toccati.
- **Condivisione**: un file aggiunto a una cartella condivisa viene notato entro un
  minuto circa, e **Rileggi** guarda subito. Tra una lettura completa e l'altra (dieci
  minuti, di più dove le cartelle sono lente) si guardano solo gli orari delle
  cartelle, così le condivisioni grandi non tengono occupati i dischi.
- Ogni tabella si ordina per colonna. Le tabelle lunghe disegnano solo le righe a
  schermo e la pagina riceve solo i download cambiati, quindi migliaia di
  download non la rallentano. Il motore non aspetta mai l'interfaccia: sono
  separati, e un browser chiuso non costa nulla.

### Lingue

L'interfaccia è disponibile in inglese, italiano, spagnolo, francese, tedesco,
portoghese, russo, cinese semplificato, giapponese e arabo (scritto da destra a
sinistra), a scelta dal menu in fondo alla barra laterale; la prima volta segue
il browser. Numeri e date seguono la lingua.

Solo inglese e italiano sono stati scritti e riletti dall'autore del progetto.
**Le altre otto sono traduzioni automatiche che nessun madrelingua ha ancora
rivisto**: aspettati qualche frase goffa, e le correzioni sono benvenute. Ogni
lingua è un file in `internal/web/static/lang/`, elencato in `index.json`; un
testo che manca in una lingua viene mostrato in inglese, e `go test
./internal/web` controlla ogni file rispetto all'inglese (chiavi sconosciute,
testi vuoti, segnaposto, forme plurali). I conteggi seguono le regole del
plurale di ogni lingua, così come le conosce il browser: un testo tiene le sue
forme come `{0|one:file|other:files}`, con le classi che la lingua ha (il russo
`few`, l'arabo `two`, `few` e `many`). Giapponese e cinese non ne hanno bisogno;
russo e arabo hanno le forme per una parte dei testi, e il resto mantiene una
formula che si legge allo stesso modo con qualsiasi numero.

## Anteprima

Un download si può guardare mentre sta ancora arrivando, e così un file
finito, senza copiarlo da nessuna parte: il file resta sulla macchina dove
gira KMule e viaggia solo il tratto che il player chiede. In Trasferimenti il
menu della riga ha **Anteprima**, e ce l'ha ogni file della pagina
Condivisione.

- Video e audio partono nella pagina quando il browser conosce il formato
  (MP4, WebM, MP3, Ogg, FLAC, WAV). AVI e la maggior parte dei Matroska
  vogliono un player: **Link per un player esterno** dà un indirizzo per VLC,
  mpv e simili. Serve solo quel file, non chiede l'accesso e smette di
  funzionare dopo sei ore.
- Le immagini vengono mostrate, i file di testo mostrano i primi 64 KB, gli
  archivi ZIP l'elenco dei loro file (gli altri formati di archivio non
  vengono letti).
- **Prendi per prime la prima e l'ultima parte** fa quello che faceva
  l'opzione di anteprima di eMule: quasi tutti i player hanno bisogno dei due
  estremi del file per partire e per spostarsi.
- Vengono inviate solo parti che hanno superato la verifica. Dove i dati
  mancano la risposta lo dice (HTTP 416 e l'elenco di ciò che c'è); nulla
  viene riempito.
- Quando la riproduzione arriva a una parte non ancora arrivata, la pagina lo
  dice e riprende dallo stesso punto appena la parte c'è.
- Il tipo è letto dai primi byte del file, non dal nome. Un programma
  chiamato `film.avi`, o un nome come `film.avi.exe`, viene segnalato e mai
  mostrato. Nemmeno HTML, SVG e script vengono mai aperti nella pagina.

Non c'è un transcoder: KMule non converte i formati, quindi quello che il
browser non riproduce va a un player esterno. Le chiamate sono elencate in
cima a [`internal/web/preview.go`](internal/web/preview.go). Provata nel
browser con file finiti di ogni tipo e con ffprobe tramite il link per il
player, e con download non finiti sia tra due KMule sulla stessa macchina sia
dalla rete vera. VLC e mpv non sono stati provati.

## Client desktop

La stessa interfaccia, in una finestra sua (la schermata è nella parte in inglese).
Funziona in due modi, anche insieme, e in cima alla barra laterale c'è sempre scritto
quale KMule stai guardando:

- **Questo computer**: KMule gira dentro il programma. Niente altro da installare,
  nessuna password e nessuna porta aperta per l'interfaccia.
- **Un server**: la finestra di un KMule che gira altrove. I download restano lì e
  vanno avanti anche a client chiuso. Si possono salvare più server.

Quello che il browser non fa: apre i link `ed2k://` (se lo vuoi tu, e chiede prima di
aggiungerli), l'icona vicino all'orologio tiene acceso KMule a finestra chiusa, una
notifica per ogni download finito, le finestre di sistema per scegliere le cartelle,
l'apertura dei file completati, le [anteprime](#anteprima) nel lettore di sistema,
l'avvio insieme al sistema.

**Collegarsi a un server.** Scrivi l'indirizzo. La prima volta il client mostra
l'impronta del certificato del server: confrontala con quella nel registro del server
o nelle Impostazioni. Da lì in poi rifiuta qualunque altro certificato, e non torna
mai da solo all'HTTP in chiaro. Un KMule precedente al supporto HTTPS viene raggiunto
in HTTP e segnato come non cifrato: aggiornalo. La password la conserva il sistema
(Gestione credenziali, portachiavi, Secret Service); dove manca, non viene salvata.

**Compilarlo**, su qualunque macchina con Go 1.26 o più recente, senza compilatore C.
I pacchetti finiscono in `dist/`:

```bash
./scripts/build-desktop.sh windows/amd64 darwin/arm64 linux/amd64
```

| Sistema | Gli serve | Note |
|---|---|---|
| Windows 10 e 11 | WebView2, già in Windows 11 | Non firmato: SmartScreen può avvisare |
| macOS | Niente | Non firmato da Apple: una copia scaricata va sbloccata una volta, vedi il LEGGIMI nel pacchetto |
| Linux | GTK 4 e WebKitGTK 6.0 (`libgtk-4-1 libwebkitgtk-6.0-4`) | Su GNOME l'icona vicino all'orologio richiede l'estensione AppIndicator; senza, chiudere la finestra la riduce a icona |

Limiti: VPN e kill switch ci sono solo dove KMule gira su Linux con il suo helper,
quindi non per un KMule locale su Windows o macOS. Il client è stato provato su
Windows e Linux; il pacchetto macOS è solo stato compilato, mai avviato.

## Sonarr, Radarr e simili

I programmi *arr conoscono solo torrent e Usenet. KMule si presenta loro come
indexer Torznab e come client di download qBittorrent, così Sonarr, Radarr,
Prowlarr, Lidarr e gli altri cercano e scaricano su eD2K e Kad senza container
ponte. È spento finché non lo attivi e ha una chiave tutta sua:
**Impostazioni → Sonarr, Radarr e simili**. Configurazione, percorsi, hardlink
e che cosa è stato provato con ciascun programma:
[docs/arr.md](docs/arr.md#italiano).

## VPN

KMule può lavorare dietro tunnel OpenVPN creati dai file `.ovpn` che il provider
permette di esportare. Nel programma non ci sono account né token dei provider:
importi i file, ciascuno con nome utente e password, nella pagina **VPN**.

- **Più profili, in ordine.** Il primo attivo è il tunnel principale. Quando
  smette di funzionare, o resta collegato ma non porta traffico, KMule passa al
  successivo.
- **Ritorno controllato.** Mentre è su un profilo di riserva, il principale viene
  provato ogni pochi minuti accanto al tunnel in uso, senza spostare traffico.
  KMule ci torna solo dopo che ha risposto a ogni prova per il tempo scelto (30
  minuti di base) e mai prima di una permanenza minima sulla riserva. Un ritorno
  che non regge raddoppia il tempo richiesto, così i tunnel non rimbalzano.
  "Torna ora" lo fa a mano.
- **Kill switch, a tua scelta.** Attivo se non lo cambi: una regola del firewall
  lascia uscire il traffico dell'utente di KMule solo dal tunnel; l'interfaccia
  web resta raggiungibile. KMule controlla anche da sé: con la VPN attiva e
  nessun tunnel su, non apre né accetta connessioni. Durante un cambio di tunnel
  nulla esce in chiaro. Si può spegnere nella pagina VPN: KMule allora continua
  sulla connessione normale, con il tuo indirizzo reale, ogni volta che nessun
  tunnel è su. L'interruttore è stato controllato nella logica dell'helper e
  nell'interfaccia, non contro un tunnel vero.
- **I file importati vengono controllati.** Un file con direttive che eseguono
  programmi, caricano plugin o scrivono file viene rifiutato; le direttive
  sconosciute vengono tolte ed elencate.
- **DNS.** Nelle Impostazioni puoi indicare il resolver che KMule usa per le sue
  ricerche, per esempio un Pi-hole o un AdGuard Home, e provare come viene
  risolto un nome. Con la VPN attiva, un resolver nella rete locale viene
  raggiunto fuori dal tunnel (lì vanno solo le domande DNS); se non ne indichi
  uno, KMule usa quello fornito dalla VPN.

Com'è fatto: tunnel e firewall richiedono root, KMule no. Un piccolo assistente,
lo stesso programma avviato come `kmule -vpn-helper`, gira come root e fa solo
quello; `install.sh` lo installa come servizio `kmule-vpn`, insieme a `openvpn` e
`nftables`. In un container Proxmox lo script abilita anche il dispositivo del
tunnel ([OpenVPN in LXC](https://pve.proxmox.com/wiki/OpenVPN_in_LXC)); un
container creato prima richiede `--update` e un riavvio. Per Docker usa
`docker/kmule-vpn/compose.yaml`, che aggiunge `NET_ADMIN` e `/dev/net/tun`.

Provato con due server OpenVPN 2.6 veri su una rete privata: importazione e
rifiuto di un file con uno script, tunnel su, blocco del traffico (l'utente di
KMule non raggiunge la rete in chiaro, root sì), passaggio alla riserva quando il
server principale si ferma, ritorno dopo il tempo di stabilità, tempo raddoppiato
dopo una ricaduta, tutti i server giù, assistente fermato, VPN spenta. Non
provato: un provider commerciale, un host Proxmox vero, l'unità systemd.

Cosa aspettarsi: la maggior parte dei provider non inoltra porte, quindi dietro
di loro KMule ha ID basso e Kad dietro firewall. Su Kad prova allora la sua
porta UDP: se è aperta, gli altri client lo raggiungono con un solo pacchetto
UDP e la barra di stato dice "raggiungibile via UDP". Altrimenti cerca un buddy,
un nodo aperto che gli inoltra le richieste di connessione, e la barra di stato
lo indica quando ne ha uno. Due nodi entrambi dietro firewall continuano a non
potersi raggiungere. Ogni cambio di tunnel cambia
l'indirizzo pubblico e interrompe i trasferimenti, che poi riprendono. La
password di un profilo è in un file leggibile solo dall'utente di KMule e da
root, non cifrato.

## Prossimi passi

L'installazione su host veri e sessioni più lunghe sulla rete vera, con le correzioni
che richiederanno. Poi i buchi elencati nei limiti noti.

## Sviluppo

```bash
go test ./...
go build -o kmule ./cmd/kmule && ./kmule -data ./data/dev -listen 127.0.0.1:4711
```

Solo libreria standard, nessun modulo esterno; il client desktop è un modulo a parte
in `desktop/`, quindi le sue librerie non arrivano mai al server. `cmd/ed2k-testserver` è un server
eD2K minimo per le prove di laboratorio, e `cmd/kmule-loadtest` serve l'interfaccia
sopra migliaia di download finti per misurarla. Con `KMULE_DEBUG=1` viene
registrato ogni pacchetto scambiato con gli altri client.

La precedente prova dei motori (aMule 3.2.0 contro MyMule 1.4.1) resta
disponibile e facoltativa: vedi [trial/README.md](trial/README.md).

## Che cosa condividi

KMule è un programma di condivisione: mentre scarica un file offre già le parti che ha,
e offre tutti i file delle cartelle condivise. Ciò che scarichi e condividi, e se la
legge del tuo paese lo consente, è una tua responsabilità.

La maggior parte del codice di KMule è scritta da Claude, il modello di intelligenza
artificiale di Anthropic, sotto la direzione di chi mantiene il progetto.

## Licenza

GNU General Public License, versione 2 o successiva: vedi [LICENSE](LICENSE). Il
codice di KMule è scritto da zero; eMule e MorphXT, di cui segue il comportamento,
hanno la stessa licenza. Le licenze di Go e delle librerie del client desktop sono in
[THIRD_PARTY.txt](THIRD_PARTY.txt); i client desktop per macOS e Linux, che
contengono una libreria Apache 2.0, sono distribuiti con la GPL versione 3.
