#!/usr/bin/env bash
# Creates a Debian 13 LXC on a Proxmox VE host, builds KMule inside it from
# this source tree and starts it as a service. Run on the Proxmox host, as
# root, from a clone of this repository:
#
#   ./proxmox/create-kmule-lxc.sh [--mount SPEC]...
#   ./proxmox/create-kmule-lxc.sh --update CTID
#   ./proxmox/create-kmule-lxc.sh --add-mounts CTID --mount SPEC [--mount SPEC]...
#   ./proxmox/create-kmule-lxc.sh --uninstall CTID [--purge]
#   IP=192.168.1.50/24 GATEWAY=192.168.1.1 ./proxmox/create-kmule-lxc.sh --network CTID
#   ./proxmox/create-kmule-lxc.sh --list-disks
#
# --uninstall removes KMule from the container and leaves the container, the
# settings, the downloads and the mounts as they are; --purge removes the
# settings too. Nothing here ever destroys a container: "pct destroy" does,
# and it deletes the downloads kept on the container's own disk with it.
#
# --network changes the address of a container that exists: IP=dhcp, or IP
# and GATEWAY (DNS and VLAN as you wish). The network card keeps its MAC
# address; the container is restarted. Only IPv4 is set here.
#
# docs/index.html in this repository is a page that writes these commands
# for you: open it in a browser.
#
# A mount gives the container a folder of the host or a physical drive:
#   --mount SOURCE:DESTINATION[:ro][:downloads|:share]
#   SOURCE       a folder of the host (/tank/films), or a drive named by its
#                file system: UUID=1234-ABCD or LABEL=Films (see --list-disks)
#   DESTINATION  where it appears inside the container (/mnt/films)
#   ro           read-only inside the container
#   downloads    KMule keeps temporary and completed files there (one mount)
#   share        KMule shares it, subfolders included
# Examples:
#   --mount /tank/downloads:/srv/kmule:downloads
#   --mount UUID=1234-ABCD:/mnt/usb:ro:share
# A drive is mounted on the host under /mnt/kmule/ by scripts/mount-disk.sh,
# which never formats, lets the host boot without the drive and keeps the
# empty folder unwritable while the drive is missing.
#
# Settings (environment variables, all optional):
#   CTID       container id                      (default: next free id)
#   STORAGE    storage for the root disk         (default local-lvm)
#   TEMPLATES  storage holding CT templates      (default local)
#   BRIDGE     network bridge                    (default vmbr0)
#   IP         address as 192.168.1.50/24, or dhcp (default dhcp)
#   GATEWAY    with a fixed address: the router  (192.168.1.1)
#   DNS        name server for the container     (default: the host's)
#   VLAN       VLAN tag, 1 to 4094               (default: none; 0 takes one away)
#   DISK       root disk size in GB              (default 16)
#   MEMORY     RAM in MB                         (default 1024)
#   CORES      CPU cores                         (default 2)
#   DOWNLOADS  same as --mount "$DOWNLOADS:/srv/kmule:downloads"
#   SHARE      same as --mount "$SHARE:/srv/shared:ro:share"
#   DRY_RUN    1 = print the mount steps instead of doing them
set -euo pipefail

command -v pct >/dev/null || [ -n "${DRY_RUN:-}" ] || { echo "ERROR: run this on a Proxmox VE host" >&2; exit 1; }
REPO=$(cd "$(dirname "$0")/.." && pwd)

push_and_install() { # $1 = container id, the rest = environment for install.sh
  local id=$1 tmp; shift
  tmp=$(mktemp)
  tar -czf "$tmp" -C "$REPO" go.mod cmd internal scripts install.sh
  pct push "$id" "$tmp" /root/kmule-src.tar.gz
  rm -f "$tmp"
  pct exec "$id" -- bash -c 'rm -rf /root/kmule-src && mkdir -p /root/kmule-src && tar -xzf /root/kmule-src.tar.gz -C /root/kmule-src'
  # pct exec hands over little of an environment: the path and the locale
  # are set here, so that the installer finds its tools and prints plainly.
  pct exec "$id" -- env PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C LANG=C HOME=/root "$@" bash /root/kmule-src/install.sh
}

# allow_tun gives the container the tunnel device that OpenVPN needs
# (https://pve.proxmox.com/wiki/OpenVPN_in_LXC). It takes effect at the next
# start of the container.
allow_tun() {
  local conf="/etc/pve/lxc/$1.conf"
  grep -q 'dev/net/tun' "$conf" 2>/dev/null && return 1
  [ -c /dev/net/tun ] || [ -n "${DRY_RUN:-}" ] || return 1   # the host itself has none: a container asking for it would not start
  # A container that did not start with the device says so in this file.
  pct exec "$1" -- test -e /etc/kmule-no-tun 2>/dev/null && return 1
  printf '%s\n' 'lxc.cgroup2.devices.allow: c 10:200 rwm' 'lxc.mount.entry: /dev/net/tun dev/net/tun none bind,create=file' >> "$conf"
}

die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
run() { if [ -n "${DRY_RUN:-}" ]; then printf 'would run: %s\n' "$*"; else "$@"; fi; }

MOUNTS=()
MODE=create
TARGET=
PURGE=
while [ $# -gt 0 ]; do
  case "$1" in
    --mount) [ -n "${2:-}" ] || die "--mount needs SOURCE:DESTINATION"; MOUNTS+=("$2"); shift 2 ;;
    --update|--add-mounts|--uninstall|--network) MODE=${1#--}; TARGET=${2:-}; [ -n "$TARGET" ] || die "usage: $0 $1 <CTID>"; shift 2 ;;
    --purge) PURGE=--purge; shift ;;
    --list-disks) exec "$REPO/scripts/mount-disk.sh" --list ;;
    -h|--help) sed -n '2,54p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown argument: $1 (see --help)" ;;
  esac
done
[ -z "${DOWNLOADS:-}" ] || MOUNTS+=("$DOWNLOADS:/srv/kmule:downloads")
[ -z "${SHARE:-}" ] || MOUNTS+=("$SHARE:/srv/shared:ro:share")

# The mounts, checked before anything is created. M_SRC, M_DST, M_RO and
# M_ROLE hold one entry per mount.
M_SRC=(); M_DST=(); M_RO=(); M_ROLE=()
DL_DEST=/srv/kmule
DL_SET=
SHARE_DESTS=
for spec in ${MOUNTS[@]+"${MOUNTS[@]}"}; do
  IFS=: read -r -a f <<< "$spec"
  src=${f[0]:-}; dst=${f[1]:-}; ro=; role=
  for opt in "${f[@]:2}"; do
    case "$opt" in
      ro) ro=1 ;;
      downloads|share) [ -z "$role" ] || die "one of downloads and share per mount: $spec"; role=$opt ;;
      "") ;;
      *) die "unknown option \"$opt\" in --mount $spec" ;;
    esac
  done
  case "$src" in
    UUID=?*|LABEL=?*) ;;
    /*) [ -d "$src" ] || die "the host folder $src does not exist" ;;
    *) die "the source of a mount is a host folder (absolute path), UUID=... or LABEL=...: $spec" ;;
  esac
  case "$dst" in /*) ;; *) die "the destination inside the container must be an absolute path: $spec" ;; esac
  case "$src$dst" in *[[:space:],\\\"\']*) die "spaces, commas and quotes cannot be used in a mount: $spec" ;; esac
  dst=${dst%/}
  case "$dst" in ""|/bin|/boot|/dev|/etc|/lib|/lib64|/proc|/root|/run|/sbin|/sys|/tmp|/usr|/var|/var/lib/kmule) die "refusing to mount over $dst/ inside the container" ;; esac
  for d in ${M_DST[@]+"${M_DST[@]}"}; do [ "$d" != "$dst" ] || die "two mounts have the destination $dst"; done
  if [ "$role" = downloads ]; then
    [ -z "$ro" ] || die "the downloads mount cannot be read-only: $spec"
    [ -z "$DL_SET" ] || die "only one mount can be the downloads folder"
    DL_DEST=$dst; DL_SET=1
  fi
  [ "$role" != share ] || SHARE_DESTS=${SHARE_DESTS:+$SHARE_DESTS:}$dst
  M_SRC+=("$src"); M_DST+=("$dst"); M_RO+=("$ro"); M_ROLE+=("$role")
done

# apply_mounts adds the mounts to container $1 and restarts it. KMule must
# be installed in it already: its user's id decides who owns the files.
apply_mounts() {
  local id=$1 conf="/etc/pve/lxc/$1.conf" off=0 uid gid i src dst ro role n line hostdir name opts taken=""
  [ ${#M_SRC[@]} -gt 0 ] || return 0
  echo "== Adding the mounts"
  if [ -n "${DRY_RUN:-}" ] && ! command -v pct >/dev/null; then uid=999; gid=999; off=100000
  else
    grep -q '^unprivileged: 1' "$conf" && off=100000
    uid=$(pct exec "$id" -- id -u kmule) || die "KMule is not installed in container $id"
    gid=$(pct exec "$id" -- id -g kmule)
  fi
  for i in "${!M_SRC[@]}"; do
    src=${M_SRC[$i]}; dst=${M_DST[$i]}; ro=${M_RO[$i]}; role=${M_ROLE[$i]}
    case "$src" in
      UUID=*|LABEL=*)
        name=$(printf '%s' "${src#*=}" | tr -c 'A-Za-z0-9._-' '_')
        hostdir=/mnt/kmule/$name
        "$REPO/scripts/mount-disk.sh" "$src" "$hostdir" ${ro:+ro} "uid=$((off + uid))" "gid=$((off + gid))"
        src=$hostdir ;;
    esac
    line=$(grep -E "^mp[0-9]+: .*[,]mp=$dst(,|\$)" "$conf" 2>/dev/null || true)
    if [ -n "$line" ]; then
      case "$line" in *": $src,"*) echo "$dst is already mounted from $src"; continue ;; esac
      die "container $id already has another mount at $dst: ${line%%:*}"
    fi
    n=0; while grep -q "^mp$n:" "$conf" 2>/dev/null || [[ " $taken " == *" $n "* ]]; do n=$((n + 1)); done
    taken="$taken $n"
    opts="$src,mp=$dst"; [ -z "$ro" ] || opts="$opts,ro=1"
    run pct set "$id" "-mp$n" "$opts"
    if [ "$role" = downloads ]; then
      # Only the two folders KMule writes to change owner; what the drive
      # or folder already holds is left as it is.
      run mkdir -p "$src/temp" "$src/incoming"
      run chown "$((off + uid)):$((off + gid))" "$src/temp" "$src/incoming" 2>/dev/null || true
    elif [ -z "$ro" ]; then
      echo "Note: for KMule to write in $dst, the files must belong to user $((off + uid)) on the host:"
      echo "        chown -R $((off + uid)):$((off + gid)) $src"
      echo "      (not needed on NTFS, exFAT and FAT drives, which are mounted for that user)"
    fi
  done
  run pct reboot "$id"
}

# ---- the network ----
# ip4 turns a.b.c.d into a number, or fails when it is not an address.
ip4() {
  local a b c d x
  IFS=. read -r a b c d x <<< "$1"
  [ -z "${x:-}" ] || return 1
  for x in "$a" "$b" "$c" "$d"; do
    case "$x" in ''|*[!0-9]*|0?*|????*) return 1 ;; esac
    [ "$x" -le 255 ] || return 1
  done
  echo $(( (a << 24) + (b << 16) + (c << 8) + d ))
}
# check_network reads IP, GATEWAY, DNS and VLAN and sets NET_OPTS (the part
# of net0 after the bridge) and STATIC_IP. Everything is checked before
# anything is created or changed.
check_network() {
  local addr prefix n g mask one
  NET_OPTS="ip=dhcp"; STATIC_IP=
  IP=${IP:-dhcp}
  NO_TAG=; if [ "${VLAN:-}" = 0 ]; then VLAN=; NO_TAG=1; fi   # 0 = no tag, also to take one away
  if [ -n "${VLAN:-}" ]; then
    case "$VLAN" in *[!0-9]*) die "VLAN is a number from 1 to 4094, got: $VLAN" ;; esac
    [ "$VLAN" -ge 1 ] && [ "$VLAN" -le 4094 ] || die "VLAN is a number from 1 to 4094, got: $VLAN"
  fi
  for one in ${DNS:-}; do ip4 "$one" >/dev/null || die "DNS is one IPv4 address, or several separated by spaces; got: $one"; done
  if [ "$IP" = dhcp ]; then
    [ -z "${GATEWAY:-}" ] || die "GATEWAY goes with a fixed address: give IP=address/prefix too, or leave GATEWAY out"
  else
    case "$IP" in */*) ;; *) die "write the address with its prefix, as 192.168.1.50/24 (24 is the usual 255.255.255.0); got: $IP" ;; esac
    addr=${IP%/*}; prefix=${IP#*/}
    n=$(ip4 "$addr") || die "not an IPv4 address: $addr"
    case "$prefix" in ''|*[!0-9]*) die "the prefix after the / is a number from 8 to 30, got: $prefix" ;; esac
    [ "$prefix" -ge 8 ] && [ "$prefix" -le 30 ] || die "the prefix after the / is a number from 8 to 30, got: $prefix"
    [ -n "${GATEWAY:-}" ] || die "a fixed address needs GATEWAY=... (the router), or the container reaches nothing outside its network"
    g=$(ip4 "$GATEWAY") || die "GATEWAY is not an IPv4 address: $GATEWAY"
    mask=$(( (0xFFFFFFFF << (32 - prefix)) & 0xFFFFFFFF ))
    [ $(( n & mask )) -eq $(( g & mask )) ] || die "the gateway $GATEWAY is not in the network of $IP"
    [ "$n" -ne "$g" ] || die "the address and the gateway are the same: $addr"
    [ $(( n & ~mask & 0xFFFFFFFF )) -ne 0 ] || die "$addr is the address of the network itself, not of a machine"
    [ $(( n | mask )) -ne $(( 0xFFFFFFFF )) ] || die "$addr is the broadcast address of that network, not of a machine"
    { [ $(( g & ~mask & 0xFFFFFFFF )) -ne 0 ] && [ $(( g | mask )) -ne $(( 0xFFFFFFFF )) ]; } || die "$GATEWAY is the network or broadcast address, not a router"
    NET_OPTS="ip=$IP,gw=$GATEWAY"; STATIC_IP=$addr
  fi
  [ -z "${VLAN:-}" ] || NET_OPTS="$NET_OPTS,tag=$VLAN"
  if [ -n "$STATIC_IP" ]; then NET_SAYS="address $IP, gateway $GATEWAY"; else NET_SAYS="address from DHCP"; fi
  [ -z "${VLAN:-}" ] || NET_SAYS="$NET_SAYS, VLAN $VLAN"
}
# in_use warns when something on the network answers at the address already.
in_use() {
  [ -n "$STATIC_IP" ] && [ -z "${VLAN:-}" ] && command -v ping >/dev/null || return 0
  if ping -c 1 -W 1 "$STATIC_IP" >/dev/null 2>&1; then
    echo "WARNING: something already answers at $STATIC_IP. Two machines with one address disturb each other:" >&2
    echo "         if it is not the container you are replacing, stop now (Ctrl+C) and choose another. Going on in 10 seconds." >&2
    [ -n "${DRY_RUN:-}" ] || sleep "${KMULE_WARN_WAIT:-10}"
  fi
}

if [ "$MODE" = network ]; then
  case "$TARGET" in ''|*[!0-9]*) die "the container is named by its number" ;; esac
  [ -n "${IP:-}" ] || die "say the new address: IP=192.168.1.50/24 GATEWAY=192.168.1.1 $0 --network $TARGET   (or IP=dhcp)"
  check_network
  OLD=$(pct config "$TARGET" | sed -n 's/^net0: *//p') || die "there is no container $TARGET"
  [ -n "$OLD" ] || die "container $TARGET has no network card net0"
  case ",$OLD," in *",ip=${IP},"*) ;; *) in_use ;; esac
  # Everything about the card stays (name, bridge, MAC address, firewall);
  # only the IPv4 address, its gateway and the VLAN tag are replaced.
  KEEP=$(printf '%s' "$OLD" | tr ',' '\n' | grep -v -E '^(ip|gw|tag)=' | paste -sd, -)
  if [ -z "${VLAN:-}" ] && [ -z "$NO_TAG" ]; then
    T=$(printf '%s' "$OLD" | tr ',' '\n' | sed -n 's/^tag=//p')
    [ -z "$T" ] || NET_OPTS="$NET_OPTS,tag=$T"
  fi
  run pct set "$TARGET" -net0 "$KEEP,$NET_OPTS"
  [ -z "${DNS:-}" ] || run pct set "$TARGET" -nameserver "$DNS"
  run pct reboot "$TARGET"
  echo
  echo "Container $TARGET now has: $NET_SAYS${DNS:+, DNS $DNS}."
  echo "Before it was:  $OLD"
  [ -z "$STATIC_IP" ] || echo "Web interface:  http://$STATIC_IP:4711"
  [ -z "$STATIC_IP" ] || echo "On the router, forward TCP port 4662 and UDP port 4672 to $STATIC_IP now (the old address no longer answers)."
  exit 0
fi

if [ "$MODE" = add-mounts ]; then
  [ ${#M_SRC[@]} -gt 0 ] || die "--add-mounts needs at least one --mount"
  apply_mounts "$TARGET"
  echo
  echo "Done. KMule's own settings are not changed for a container that exists already:"
  [ -z "$DL_SET" ] || echo "  set the two folders in Settings to $DL_DEST/temp and $DL_DEST/incoming"
  [ -z "$SHARE_DESTS" ] || echo "  add to the Sharing page: ${SHARE_DESTS//:/, }"
  exit 0
fi

if [ "$MODE" = uninstall ]; then
  case "$TARGET" in ''|*[!0-9]*) die "the container is named by its number" ;; esac
  pct push "$TARGET" "$REPO/install.sh" /root/kmule-install.sh
  pct exec "$TARGET" -- bash /root/kmule-install.sh --uninstall $PURGE
  pct exec "$TARGET" -- rm -rf /root/kmule-install.sh /root/kmule-src /root/kmule-src.tar.gz
  echo "Container $TARGET itself was left as it is."
  exit 0
fi
[ -z "$PURGE" ] || die "--purge goes with --uninstall"

if [ "$MODE" = update ]; then set -- --update "$TARGET"; fi
if [ "${1:-}" = "--update" ]; then
  [ -n "${2:-}" ] || { echo "usage: $0 --update <CTID>" >&2; exit 2; }
  push_and_install "$2"
  if allow_tun "$2"; then
    echo "The container can now use a tunnel device, which the VPN support needs."
    echo "Restart it once when convenient:  pct reboot $2"
  fi
  exit 0
fi

# ---- a new container ----
# Everything that can be checked is checked before anything is created.
ARCH=$(dpkg --print-architecture 2>/dev/null || true)
[ -n "$ARCH" ] || case "$(uname -m)" in x86_64) ARCH=amd64 ;; aarch64) ARCH=arm64 ;; *) die "unknown processor: $(uname -m)" ;; esac
BRIDGE=${BRIDGE:-vmbr0}
[ -d "/sys/class/net/$BRIDGE" ] || die "there is no network bridge $BRIDGE on this host; name yours with BRIDGE=... (see: ip -br link)"

check_network
in_use

# storages_for lists the active storages that can hold the given content.
storages_for() { pvesm status --content "$1" 2>/dev/null | awk 'NR > 1 && $3 == "active" {print $1}'; }
# pick_storage checks the storage named in $1 (empty = choose) for content
# $2; $3 is the usual name, $4 the variable to set it with.
pick_storage() {
  local want=$1 content=$2 usual=$3 var=$4 all first
  all=$(storages_for "$content")
  [ -n "$all" ] || die "no active storage on this host can hold $content content; allow it in Datacenter, Storage"
  if [ -n "$want" ]; then
    printf '%s\n' "$all" | grep -qx -- "$want" \
      || die "storage $want does not exist, is not active or cannot hold $content content. Those that can: $(echo $all). Choose with $var=..."
    echo "$want"; return
  fi
  if printf '%s\n' "$all" | grep -qx -- "$usual"; then echo "$usual"; return; fi
  first=$(printf '%s\n' "$all" | head -1)
  echo "Note: there is no storage $usual here; using $first for $content ($var=... chooses another)" >&2
  echo "$first"
}
STORAGE=$(pick_storage "${STORAGE:-}" rootdir local-lvm STORAGE)
TEMPLATES=$(pick_storage "${TEMPLATES:-}" vztmpl local TEMPLATES)
if [ -n "${CTID:-}" ]; then
  case "$CTID" in *[!0-9]*) die "CTID is a number" ;; esac
  ! pct status "$CTID" >/dev/null 2>&1 && ! qm status "$CTID" >/dev/null 2>&1 || die "the number $CTID is taken already; leave CTID out for the next free one"
else
  CTID=$(pvesh get /cluster/nextid)
fi

echo "== Finding the Debian 13 template for $ARCH"
pveam update >/dev/null || echo "Note: the list of templates could not be refreshed; using the one at hand."
# pveam lists the templates of every architecture: only this host's will start.
HAVE=$(pveam list "$TEMPLATES" 2>/dev/null | awk '{print $1}' | sed 's|.*/||' | grep -E "^debian-13-standard_.*_$ARCH\.tar\." | sort -V | tail -1 || true)
TEMPLATE=$(pveam available --section system 2>/dev/null | awk '{print $2}' | grep -E "^debian-13-standard_.*_$ARCH\.tar\." | sort -V | tail -1 || true)
if [ -z "$TEMPLATE" ]; then
  [ -n "$HAVE" ] || die "pveam offers no Debian 13 template for $ARCH, and storage $TEMPLATES holds none"
  TEMPLATE=$HAVE
elif [ "$TEMPLATE" != "$HAVE" ]; then
  pveam download "$TEMPLATES" "$TEMPLATE" || { [ -n "$HAVE" ] || die "the template $TEMPLATE could not be downloaded to $TEMPLATES"; echo "Note: the download failed; using $HAVE"; TEMPLATE=$HAVE; }
fi
echo "template: $TEMPLATE"

# left_behind tells what exists after a failure. Nothing is destroyed here:
# the container may hold something, and its number is the user's to free.
left_behind() {
  echo >&2
  if pct status "$CTID" >/dev/null 2>&1; then
    echo "Container $CTID exists and was left as it is. $1" >&2
    echo "To remove it and start again:  pct stop $CTID 2>/dev/null; pct destroy $CTID" >&2
  else
    echo "No container was created." >&2
  fi
  exit 1
}

echo "== Creating container $CTID on $STORAGE, $NET_SAYS"
ARGS=(--hostname kmule --unprivileged 1 --features nesting=1 --onboot 1 --arch "$ARCH"
      --cores "${CORES:-2}" --memory "${MEMORY:-1024}" --swap 512
      --rootfs "$STORAGE:${DISK:-16}" --net0 "name=eth0,bridge=$BRIDGE,$NET_OPTS")
[ -z "${DNS:-}" ] || ARGS+=(--nameserver "$DNS")
ENVS=("KMULE_DOWNLOADS=$DL_DEST")
[ -z "$SHARE_DESTS" ] || ENVS+=("KMULE_SHARE=$SHARE_DESTS")
pct create "$CTID" "$TEMPLATES:vztmpl/$TEMPLATE" "${ARGS[@]}" || { echo "ERROR: pct create failed (see above)" >&2; left_behind ""; }
TUN=; if allow_tun "$CTID"; then TUN=1; fi
if ! pct start "$CTID"; then
  # The only thing added to Proxmox's own configuration is the tunnel
  # device for the VPN. If the container does not start with it, it is
  # taken out again: KMule works without, only its VPN support does not.
  if [ -n "$TUN" ]; then
    echo "The container did not start; trying once more without the tunnel device that the VPN support uses." >&2
    sed -i '/dev\/net\/tun/d; /^lxc\.cgroup2\.devices\.allow: c 10:200 rwm$/d' "/etc/pve/lxc/$CTID.conf"
    pct start "$CTID" || { echo "ERROR: container $CTID does not start. The reason is shown by:  pct start $CTID --debug" >&2; left_behind ""; }
    pct exec "$CTID" -- touch /etc/kmule-no-tun 2>/dev/null || true
    echo "Note: started without the tunnel device: KMule's VPN support will not work in this container." >&2
  else
    echo "ERROR: container $CTID does not start. The reason is shown by:  pct start $CTID --debug" >&2; left_behind ""
  fi
fi

# wait_network waits until the container can resolve names.
wait_network() {
  local _
  for _ in $(seq 1 30); do
    pct exec "$CTID" -- getent hosts deb.debian.org >/dev/null 2>&1 && return 0
    sleep 2
  done
  return 1
}
echo "== Waiting for the network"
if ! wait_network; then
  if [ -n "$STATIC_IP" ]; then echo "ERROR: after a minute container $CTID reaches nothing with $IP through $GATEWAY${VLAN:+ on VLAN $VLAN} (wrong gateway or VLAN, or no DNS: DNS=... sets one)." >&2
  else echo "ERROR: after a minute container $CTID still has no working network (no address from DHCP on $BRIDGE, or no DNS)." >&2; fi
  echo "Its addresses now: $(pct exec "$CTID" -- ip -br addr show eth0 2>/dev/null | tr -s ' ' || echo unknown)" >&2
  left_behind "Once its network works, this finishes the installation:  $0 --update $CTID"
fi

echo "== Building and installing KMule (a few minutes)"
push_and_install "$CTID" "${ENVS[@]}" || { echo "ERROR: the installation inside container $CTID failed (see above)" >&2; left_behind "To try the installation again:  $0 --update $CTID"; }
apply_mounts "$CTID"
[ ${#M_SRC[@]} -eq 0 ] || wait_network || true

# The closing lines are written here, after any restart for the mounts,
# so that they are the last thing on the screen.
IP=$STATIC_IP
[ -n "$IP" ] || IP=$(pct exec "$CTID" -- hostname -I 2>/dev/null | awk '{print $1}' || true)
CODE=
for _ in $(seq 1 15); do
  CODE=$(pct exec "$CTID" -- sed -n 's/.*"setup_code": *"\([^"]*\)".*/\1/p' /var/lib/kmule/auth.json 2>/dev/null || true)
  [ -z "$CODE" ] || break
  pct exec "$CTID" -- test -s /var/lib/kmule/auth.json 2>/dev/null && break
  sleep 1
done
echo
echo "== Container $CTID is ready"
echo "Web interface:  http://${IP:-<address of container $CTID>}:4711   (https:// on the same port, with KMule's own certificate)"
if [ -n "$CODE" ]; then echo "Setup code:     $CODE   (asked once, to choose your password)"
else echo "Setup code:     pct exec $CTID -- journalctl -u kmule | grep 'setup code'"; fi
echo "Forward TCP port 4662 and UDP port 4672 on the router to ${IP:-the container} (High ID, open Kad)."
echo "Logs:           pct exec $CTID -- journalctl -u kmule -f"
echo "Update:         $0 --update $CTID"
[ -n "$STATIC_IP" ] || echo "The address comes from DHCP and can change: reserve it on the router, or fix it with  IP=... GATEWAY=... $0 --network $CTID"
