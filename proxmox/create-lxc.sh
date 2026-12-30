#!/usr/bin/env bash
# Creates a Debian 13 LXC on a Proxmox VE host and installs the KMule engine
# trial in it. Run on the Proxmox host, as root, from a clone of this repository:
#
#   ./proxmox/create-lxc.sh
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
set -euo pipefail

command -v pct >/dev/null || { echo "ERROR: run this on a Proxmox VE host" >&2; exit 1; }
REPO=$(cd "$(dirname "$0")/.." && pwd)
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
ARGS=(--hostname kmule-trial --unprivileged 1 --features nesting=1 --onboot 1
      --cores "${CORES:-2}" --memory "${MEMORY:-1024}" --swap 512
      --rootfs "$STORAGE:${DISK:-16}" --net0 "name=eth0,bridge=$BRIDGE,ip=dhcp")
MP=0
if [ -n "${DOWNLOADS:-}" ]; then ARGS+=("--mp$MP" "$DOWNLOADS,mp=/srv/kmule-trial"); MP=$((MP + 1)); fi
if [ -n "${SHARE:-}" ]; then ARGS+=("--mp$MP" "$SHARE,mp=/srv/kmule-trial/shared,ro=1"); fi
pct create "$CTID" "$TEMPLATES:vztmpl/$TEMPLATE" "${ARGS[@]}"
pct start "$CTID"

echo "== Waiting for the network"
for _ in $(seq 1 30); do
  pct exec "$CTID" -- getent hosts github.com >/dev/null 2>&1 && break
  sleep 2
done

echo "== Installing the trial"
TMP=$(mktemp)
tar -czf "$TMP" -C "$REPO" trial
pct push "$CTID" "$TMP" /root/kmule-trial.tar.gz
rm -f "$TMP"
pct exec "$CTID" -- bash -c 'mkdir -p /root/kmule && tar -xzf /root/kmule-trial.tar.gz -C /root/kmule && /root/kmule/trial/install.sh'

echo
echo "Container $CTID is ready. Commands run inside it, for example:"
echo "  pct exec $CTID -- kmule-trial status"
