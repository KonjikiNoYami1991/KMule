#!/usr/bin/env bash
# Creates a Debian 13 LXC on a Proxmox VE host, builds KMule inside it from
# this source tree and starts it as a service. Run on the Proxmox host, as
# root, from a clone of this repository:
#
#   ./proxmox/create-kmule-lxc.sh
#
# Settings (environment variables, all optional):
#   CTID       container id                      (default: next free id)
#   STORAGE    storage for the root disk         (default local-lvm)
#   TEMPLATES  storage holding CT templates      (default local)
#   BRIDGE     network bridge, DHCP is used      (default vmbr0)
#   DISK       root disk size in GB              (default 16)
#   MEMORY     RAM in MB                         (default 1024)
#   CORES      CPU cores                         (default 2)
#   DOWNLOADS  host folder for the downloads     (default: inside the root disk)
#   SHARE      host folder to share, read-only   (default: none)
#
# To update later, pull the repository and run:
#   ./proxmox/create-kmule-lxc.sh --update <CTID>
set -euo pipefail

command -v pct >/dev/null || { echo "ERROR: run this on a Proxmox VE host" >&2; exit 1; }
REPO=$(cd "$(dirname "$0")/.." && pwd)

push_and_install() { # $1 = container id, the rest = environment for install.sh
  local id=$1 tmp; shift
  tmp=$(mktemp)
  tar -czf "$tmp" -C "$REPO" go.mod cmd internal install.sh
  pct push "$id" "$tmp" /root/kmule-src.tar.gz
  rm -f "$tmp"
  pct exec "$id" -- bash -c 'rm -rf /root/kmule-src && mkdir -p /root/kmule-src && tar -xzf /root/kmule-src.tar.gz -C /root/kmule-src'
  pct exec "$id" -- env "$@" /root/kmule-src/install.sh
}

# allow_tun gives the container the tunnel device that OpenVPN needs
# (https://pve.proxmox.com/wiki/OpenVPN_in_LXC). It takes effect at the next
# start of the container.
allow_tun() {
  local conf="/etc/pve/lxc/$1.conf"
  grep -q 'dev/net/tun' "$conf" 2>/dev/null && return 1
  printf '%s\n' 'lxc.cgroup2.devices.allow: c 10:200 rwm' 'lxc.mount.entry: /dev/net/tun dev/net/tun none bind,create=file' >> "$conf"
}

if [ "${1:-}" = "--update" ]; then
  [ -n "${2:-}" ] || { echo "usage: $0 --update <CTID>" >&2; exit 2; }
  push_and_install "$2"
  if allow_tun "$2"; then
    echo "The container can now use a tunnel device, which the VPN support needs."
    echo "Restart it once when convenient:  pct reboot $2"
  fi
  exit 0
fi

CTID=${CTID:-$(pvesh get /cluster/nextid)}
STORAGE=${STORAGE:-local-lvm}
TEMPLATES=${TEMPLATES:-local}
BRIDGE=${BRIDGE:-vmbr0}

echo "== Finding the Debian 13 template"
pveam update >/dev/null
TEMPLATE=$(pveam available --section system | awk '$2 ~ /^debian-13-standard/ {print $2}' | sort -V | tail -1)
[ -n "$TEMPLATE" ] || { echo "ERROR: no Debian 13 template is offered by pveam" >&2; exit 1; }
pveam list "$TEMPLATES" | grep -q "$TEMPLATE" || pveam download "$TEMPLATES" "$TEMPLATE"

echo "== Creating container $CTID"
ARGS=(--hostname kmule --unprivileged 1 --features nesting=1 --onboot 1
      --cores "${CORES:-2}" --memory "${MEMORY:-1024}" --swap 512
      --rootfs "$STORAGE:${DISK:-16}" --net0 "name=eth0,bridge=$BRIDGE,ip=dhcp")
MP=0
ENVS=(KMULE_DOWNLOADS=/srv/kmule)
if [ -n "${DOWNLOADS:-}" ]; then ARGS+=("--mp$MP" "$DOWNLOADS,mp=/srv/kmule"); MP=$((MP + 1)); fi
if [ -n "${SHARE:-}" ]; then ARGS+=("--mp$MP" "$SHARE,mp=/srv/shared,ro=1"); ENVS+=(KMULE_SHARE=/srv/shared); fi
pct create "$CTID" "$TEMPLATES:vztmpl/$TEMPLATE" "${ARGS[@]}"
allow_tun "$CTID" || true
pct start "$CTID"

echo "== Waiting for the network"
for _ in $(seq 1 30); do
  pct exec "$CTID" -- getent hosts deb.debian.org >/dev/null 2>&1 && break
  sleep 2
done

echo "== Building and installing KMule"
push_and_install "$CTID" "${ENVS[@]}"

echo
echo "Container $CTID is ready. Useful commands:"
echo "  pct exec $CTID -- journalctl -u kmule -f"
echo "  $0 --update $CTID"
