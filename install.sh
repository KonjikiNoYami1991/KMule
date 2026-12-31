#!/usr/bin/env bash
# Builds KMule from this source tree and installs it as a service on a Debian
# or Ubuntu system (Proxmox LXC, VM, bare server). Run as root from a clone of
# the repository. Safe to run again: it rebuilds and restarts, and it keeps
# settings, password, downloads and shared folders.
#
#   ./install.sh [--mount UUID=...:FOLDER[:ro][:downloads|:share]]...
#
# --mount puts a physical drive (a USB hard disk, for example) at FOLDER, now
# and at every boot, through scripts/mount-disk.sh: it never formats, lets the
# machine boot without the drive and keeps the empty folder unwritable while
# the drive is missing. Name the drive by UUID=... or LABEL=...; list them
# with ./scripts/mount-disk.sh --list. "downloads" makes it KMule's downloads
# folder, "share" a shared folder. docs/index.html writes the command for you.
#
# Settings (environment variables, all optional, used on the first install):
#   KMULE_DOWNLOADS  folder for temporary and completed files (default /srv/kmule)
#   KMULE_SHARE      folders to share, subfolders included, separated by ":" (default: none)
#   KMULE_LISTEN     address of the web interface               (default :4711)
#   KMULE_TCP_PORT   TCP port for other clients                 (default 4662)
#   KMULE_UDP_PORT   UDP port for Kad                           (default 4672)
set -euo pipefail

GO_MIN_MINOR=24               # go.mod asks for Go 1.24
BIN=/usr/local/bin/kmule
STATE=/var/lib/kmule
DOWNLOADS=${KMULE_DOWNLOADS:-/srv/kmule}
SHARE=${KMULE_SHARE:-}
LISTEN=${KMULE_LISTEN:-:4711}
TCP_PORT=${KMULE_TCP_PORT:-4662}
UDP_PORT=${KMULE_UDP_PORT:-4672}
RUN_USER=kmule

say() { printf '\n== %s\n' "$*"; }
die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }

DISKS=()
while [ $# -gt 0 ]; do
  case "$1" in
    --mount) [ -n "${2:-}" ] || die "--mount needs UUID=...:FOLDER"; DISKS+=("$2"); shift 2 ;;
    -h|--help) sed -n '2,24p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown argument: $1 (see --help)" ;;
  esac
done
for spec in ${DISKS[@]+"${DISKS[@]}"}; do
  case "$spec" in UUID=?*:/*|LABEL=?*:/*) ;; *) die "write a mount as UUID=...:/folder or LABEL=...:/folder, got: $spec" ;; esac
done

[ "$(id -u)" = 0 ] || die "run this as root"
command -v apt-get >/dev/null || die "this installer supports Debian and Ubuntu"
SRC=$(cd "$(dirname "$0")" && pwd)
[ -f "$SRC/go.mod" ] || die "run this from a clone of the KMule repository"
case "$TCP_PORT$UDP_PORT" in ''|*[!0-9]*) die "KMULE_TCP_PORT and KMULE_UDP_PORT must be numbers" ;; esac

go_ok() { # true when the given go binary is new enough
  local v; v=$("$1" env GOVERSION 2>/dev/null) || return 1
  v=${v#go1.}; v=${v%%[!0-9]*}
  [ -n "$v" ] && [ "$v" -ge "$GO_MIN_MINOR" ]
}

say "Installing build tools"
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq --no-install-recommends ca-certificates curl tar >/dev/null
# For the optional VPN support. KMule works without them; the VPN page says what is missing.
apt-get install -y -qq --no-install-recommends openvpn nftables iproute2 >/dev/null 2>&1 \
  || echo "Note: openvpn, nftables or iproute2 could not be installed; the VPN support will not be available."
GO=
if apt-get install -y -qq --no-install-recommends golang-go >/dev/null 2>&1 && go_ok /usr/bin/go; then
  GO=/usr/bin/go
elif go_ok /usr/local/go/bin/go; then
  GO=/usr/local/go/bin/go
else
  # The distribution's Go is too old: take the current one from go.dev and
  # check it against the SHA-256 that go.dev publishes for it.
  case "$(uname -m)" in x86_64) GOARCH=amd64 ;; aarch64) GOARCH=arm64 ;; *) die "unsupported CPU: $(uname -m)" ;; esac
  apt-get install -y -qq --no-install-recommends python3 >/dev/null
  read -r GO_FILE GO_SHA < <(curl -fsSL 'https://go.dev/dl/?mode=json' | python3 -c '
import json, sys
for f in json.load(sys.stdin)[0]["files"]:
    if f["os"] == "linux" and f["arch"] == sys.argv[1] and f["kind"] == "archive":
        print(f["filename"], f["sha256"])' "$GOARCH")
  [ -n "${GO_FILE:-}" ] || die "could not find a Go download for linux/$GOARCH"
  TMP=$(mktemp -d)
  curl -fsSL -o "$TMP/go.tgz" "https://go.dev/dl/$GO_FILE"
  echo "$GO_SHA  $TMP/go.tgz" | sha256sum -c - >/dev/null || die "the Go download does not match its checksum"
  rm -rf /usr/local/go && tar -C /usr/local -xzf "$TMP/go.tgz" && rm -rf "$TMP"
  GO=/usr/local/go/bin/go
fi
echo "using $("$GO" version)"

say "Building KMule"
BUILD=$(mktemp -d)
( cd "$SRC" && CGO_ENABLED=0 GOFLAGS=-buildvcs=false GOCACHE="$BUILD/cache" "$GO" build -trimpath -ldflags '-s -w' -o "$BUILD/kmule" ./cmd/kmule )
install -m 0755 "$BUILD/kmule" "$BIN"
rm -rf "$BUILD"
"$BIN" -version

say "Preparing the service"
id "$RUN_USER" >/dev/null 2>&1 || useradd --system --home-dir "$STATE" --shell /usr/sbin/nologin "$RUN_USER"
install -d -m 0700 -o "$RUN_USER" -g "$RUN_USER" "$STATE"
for spec in ${DISKS[@]+"${DISKS[@]}"}; do
  IFS=: read -r -a f <<< "$spec"
  ro=; role=
  for opt in "${f[@]:2}"; do
    case "$opt" in ro) ro=ro ;; downloads|share) role=$opt ;; "") ;; *) die "unknown option \"$opt\" in --mount $spec" ;; esac
  done
  [ "$role" != downloads ] || [ -z "$ro" ] || die "the downloads drive cannot be read-only: $spec"
  "$SRC/scripts/mount-disk.sh" "${f[0]}" "${f[1]}" $ro "uid=$(id -u "$RUN_USER")" "gid=$(id -g "$RUN_USER")"
  [ "$role" != downloads ] || DOWNLOADS=${f[1]%/}
  [ "$role" != share ] || SHARE=${SHARE:+$SHARE:}${f[1]%/}
done
mkdir -p "$DOWNLOADS/temp" "$DOWNLOADS/incoming"
chown "$RUN_USER:$RUN_USER" "$DOWNLOADS" "$DOWNLOADS/temp" "$DOWNLOADS/incoming" 2>/dev/null \
  || echo "WARNING: could not give $DOWNLOADS to the $RUN_USER user; see 'Folder permissions' in the README"

if [ ! -f "$STATE/engine.json" ]; then
  esc() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g'; }
  SHARES=
  IFS=: read -r -a SHARE_LIST <<< "$SHARE"
  for one in ${SHARE_LIST[@]+"${SHARE_LIST[@]}"}; do
    [ -z "$one" ] || SHARES="${SHARES:+$SHARES, }{\"path\": \"$(esc "$one")\", \"recursive\": true}"
  done
  SHARES="[$SHARES]"
  cat > "$STATE/engine.json" <<JSON
{
  "tcp_port": $TCP_PORT,
  "udp_port": $UDP_PORT,
  "temp_dir": "$(esc "$DOWNLOADS/temp")",
  "incoming_dir": "$(esc "$DOWNLOADS/incoming")",
  "shares": $SHARES
}
JSON
  chown "$RUN_USER:$RUN_USER" "$STATE/engine.json"; chmod 0600 "$STATE/engine.json"
fi

if ! command -v systemctl >/dev/null || [ ! -d /run/systemd/system ]; then
  echo "systemd is not running here, so no service was installed. Start KMule with:"
  echo "  runuser -u $RUN_USER -- $BIN -data $STATE -listen $LISTEN"
  echo "and, for the VPN support, as root:"
  echo "  $BIN -vpn-helper -data $STATE -listen $LISTEN -user $RUN_USER"
  exit 0
fi

cat > /etc/systemd/system/kmule.service <<UNIT
[Unit]
Description=KMule eD2K client
After=network-online.target
Wants=network-online.target

[Service]
User=$RUN_USER
Group=$RUN_USER
ExecStart=$BIN -data $STATE -listen $LISTEN
Restart=on-failure
RestartSec=5
TimeoutStopSec=60
LimitNOFILE=65536
NoNewPrivileges=yes
ProtectSystem=full
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
UNIT
# The VPN helper is the only part that runs as root: it starts OpenVPN and
# sets the firewall rule that holds KMule's traffic to the tunnel. It does
# nothing until the VPN is switched on in the web interface.
cat > /etc/systemd/system/kmule-vpn.service <<UNIT
[Unit]
Description=KMule VPN helper (OpenVPN tunnels and kill switch)
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=$BIN -vpn-helper -data $STATE -listen $LISTEN -user $RUN_USER
Restart=always
RestartSec=5
RuntimeDirectory=kmule-vpn
RuntimeDirectoryMode=0700

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable -q kmule.service kmule-vpn.service
systemctl restart kmule-vpn.service
systemctl restart kmule.service

say "KMule is running"
IP=$(hostname -I 2>/dev/null | awk '{print $1}')
PORT=${LISTEN##*:}
echo "Web interface:  http://${IP:-<this-host>}:$PORT"
for _ in 1 2 3 4 5 6 7 8 9 10; do [ -f "$STATE/auth.json" ] && break; sleep 1; done
CODE=$(sed -n 's/.*"setup_code": *"\([^"]*\)".*/\1/p' "$STATE/auth.json" 2>/dev/null || true)
if [ -n "$CODE" ]; then
  echo "Setup code:     $CODE   (asked once, to choose your password)"
else
  echo "A password is already set."
fi
echo "Forward TCP port $TCP_PORT and UDP port $UDP_PORT on the router to this machine (High ID, open Kad)."
echo "Service user:   $RUN_USER (uid $(id -u "$RUN_USER")); logs: journalctl -u kmule -f"
