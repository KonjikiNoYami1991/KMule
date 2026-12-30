#!/bin/sh
# Starts the VPN helper as root and KMule as an ordinary user. The firewall
# rule that holds KMule's traffic to the tunnel is tied to that user.
set -eu
uid=${KMULE_UID:-1000}
gid=${KMULE_GID:-1000}
[ "$uid" != 0 ] || { echo "KMULE_UID must not be 0: the kill switch works per user" >&2; exit 1; }
mkdir -p /data /run/kmule-vpn
chown "$uid:$gid" /data
kmule -vpn-helper -data /data -listen :4711 -user "$uid" &
helper=$!
trap 'kill -TERM "$helper" "$main" 2>/dev/null; wait' TERM INT
setpriv --reuid "$uid" --regid "$gid" --clear-groups kmule -data /data -listen :4711 &
main=$!
wait "$main"
kill -TERM "$helper" 2>/dev/null || true
