#!/usr/bin/env bash
# Builds KMule from this source tree and installs it as a service on a Linux
# machine: a VM, a bare server, a Raspberry Pi, an LXC. Run as root from the
# repository's folder (a clone or an unpacked download).
#
#   ./install.sh [--mount UUID=...:FOLDER[:ro][:downloads|:share]]...
#   ./install.sh --uninstall [--purge]
#
# Systems: Debian and Ubuntu, Fedora and the RHEL family (Rocky, Alma,
# CentOS Stream), Arch, openSUSE, Alpine. Service: systemd, or OpenRC on
# Alpine. Processors: whatever Go builds for (x86-64, arm64, 32-bit ARM,
# RISC-V). On Alpine install bash first: apk add bash.
#
# Safe to run again, which is also how to update: it rebuilds and restarts,
# and keeps settings, password, downloads and shared folders.
#
# --uninstall stops KMule and removes the program and its services. Settings
# and downloads stay where they are, so installing again finds everything.
# With --purge the settings folder and the service user go too; downloads
# and shared folders are never deleted, and mounts in /etc/fstab are left.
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
#   KMULE_FIREWALL   0 = leave firewalld and ufw alone          (default: open the three ports)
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
have() { command -v "$1" >/dev/null 2>&1; }

DISKS=(); MODE=install; PURGE=
while [ $# -gt 0 ]; do
  case "$1" in
    --mount) [ -n "${2:-}" ] || die "--mount needs UUID=...:FOLDER"; DISKS+=("$2"); shift 2 ;;
    --uninstall) MODE=uninstall; shift ;;
    --purge) PURGE=1; shift ;;
    -h|--help) sed -n '2,35p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) die "unknown argument: $1 (see --help)" ;;
  esac
done
for spec in ${DISKS[@]+"${DISKS[@]}"}; do
  case "$spec" in UUID=?*:/*|LABEL=?*:/*) ;; *) die "write a mount as UUID=...:/folder or LABEL=...:/folder, got: $spec" ;; esac
done
[ -z "$PURGE" ] || [ "$MODE" = uninstall ] || die "--purge goes with --uninstall"

[ "$(id -u)" = 0 ] || die "run this as root"
[ "$(uname -s)" = Linux ] || die "this installer is for Linux; for Windows and macOS see the README"
case "$TCP_PORT$UDP_PORT" in ''|*[!0-9]*) die "KMULE_TCP_PORT and KMULE_UDP_PORT must be numbers" ;; esac
WEB_PORT=${LISTEN##*:}

# Which init system starts services here.
INIT=none
if have systemctl && [ -d /run/systemd/system ]; then INIT=systemd
elif have rc-service && have rc-update; then INIT=openrc; fi

# An installation that is there already keeps the address it listens on.
if [ -z "${KMULE_LISTEN:-}" ]; then
  for unit in /etc/systemd/system/kmule.service /etc/init.d/kmule; do
    [ -f "$unit" ] || continue
    p=$(sed -n 's/.*-listen \([^ "]*\).*/\1/p' "$unit" | head -1); [ -z "$p" ] || LISTEN=$p
  done
  WEB_PORT=${LISTEN##*:}
fi

# firewall opens or closes KMule's ports where firewalld or ufw is in force.
# Without either, nothing is filtered on the machine and nothing is done.
firewall() { # $1 = open | close
  [ "${KMULE_FIREWALL:-1}" != 0 ] || return 0
  local p
  if have firewall-cmd && firewall-cmd --state >/dev/null 2>&1; then
    for p in "$WEB_PORT/tcp" "$TCP_PORT/tcp" "$UDP_PORT/udp"; do
      if [ "$1" = open ]; then firewall-cmd -q --permanent --add-port="$p" || true
      else firewall-cmd -q --permanent --remove-port="$p" 2>/dev/null || true; fi
    done
    firewall-cmd -q --reload || true
    echo "firewalld: ports $WEB_PORT/tcp, $TCP_PORT/tcp and $UDP_PORT/udp ${1}ed (KMULE_FIREWALL=0 leaves it alone)"
  elif have ufw && ufw status 2>/dev/null | grep -q '^Status: active'; then
    for p in "$WEB_PORT/tcp" "$TCP_PORT/tcp" "$UDP_PORT/udp"; do
      if [ "$1" = open ]; then ufw allow "$p" >/dev/null || true
      else ufw delete allow "$p" >/dev/null 2>&1 || true; fi
    done
    echo "ufw: ports $WEB_PORT/tcp, $TCP_PORT/tcp and $UDP_PORT/udp ${1}ed (KMULE_FIREWALL=0 leaves it alone)"
  fi
}

if [ "$MODE" = uninstall ]; then
  say "Removing KMule"
  # The ports to close are the ones KMule was installed with.
  if [ -f "$STATE/engine.json" ]; then
    p=$(sed -n 's/.*"tcp_port": *\([0-9]*\).*/\1/p' "$STATE/engine.json" | head -1); [ -z "$p" ] || TCP_PORT=$p
    p=$(sed -n 's/.*"udp_port": *\([0-9]*\).*/\1/p' "$STATE/engine.json" | head -1); [ -z "$p" ] || UDP_PORT=$p
  fi
  if [ "$INIT" = systemd ]; then
    systemctl disable -q --now kmule.service kmule-vpn.service 2>/dev/null || true
  elif [ "$INIT" = openrc ]; then
    for svc in kmule kmule-vpn; do
      rc-service "$svc" stop >/dev/null 2>&1 || true
      rc-update del "$svc" default >/dev/null 2>&1 || true
    done
  else
    pkill -x kmule 2>/dev/null || true
  fi
  rm -f /etc/systemd/system/kmule.service /etc/systemd/system/kmule-vpn.service /etc/init.d/kmule /etc/init.d/kmule-vpn "$BIN"
  [ "$INIT" != systemd ] || systemctl daemon-reload
  firewall close
  DL=$(sed -n 's/.*"incoming_dir": *"\([^"]*\)".*/\1/p' "$STATE/engine.json" 2>/dev/null | head -1)
  if [ -n "$PURGE" ]; then
    rm -rf "$STATE"
    if id "$RUN_USER" >/dev/null 2>&1; then userdel "$RUN_USER" 2>/dev/null || deluser "$RUN_USER" 2>/dev/null || true; fi
    echo "Removed: the program, its services, the settings in $STATE and the user $RUN_USER."
  else
    echo "Removed: the program and its services."
    echo "Kept:    settings and password in $STATE (./install.sh --uninstall --purge removes them too)."
  fi
  echo "Kept:    downloads and shared folders${DL:+ (completed files: $DL)}, and any drive set up with --mount."
  exit 0
fi

SRC=$(cd "$(dirname "$0")" && pwd)
[ -f "$SRC/go.mod" ] || die "run this from the KMule repository's folder"

# The package manager says which family this is.
PM=
for pm in apt-get dnf pacman zypper apk; do if have "$pm"; then PM=$pm; break; fi; done
[ -n "$PM" ] || die "no package manager this installer knows (apt, dnf, pacman, zypper, apk). Build by hand: see Development in the README."
pkg() { # installs packages, quietly; fails when one cannot be installed
  case "$PM" in
    apt-get) DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends "$@" >/dev/null ;;
    dnf)     dnf -y -q install "$@" >/dev/null ;;
    pacman)  pacman -S --noconfirm --needed -q "$@" >/dev/null ;;
    zypper)  zypper -n -q install --no-recommends "$@" >/dev/null ;;
    apk)     apk add -q --no-cache "$@" >/dev/null ;;
  esac
}

go_ok() { # true when the given go binary is new enough
  local v; v=$("$1" env GOVERSION 2>/dev/null) || return 1
  v=${v#go1.}; v=${v%%[!0-9]*}
  [ -n "$v" ] && [ "$v" -ge "$GO_MIN_MINOR" ]
}

say "Installing what the build needs"
[ "$PM" != apt-get ] || apt-get update -qq
# Only what is missing is installed, so that on a rolling system (Arch)
# nothing is updated by half.
NEED=()
have curl || NEED+=(curl)
have tar || NEED+=(tar)
have gzip || NEED+=(gzip)
have sha256sum || NEED+=(coreutils)
[ -e /etc/ssl/certs/ca-certificates.crt ] || [ -e /etc/pki/tls/certs/ca-bundle.crt ] || [ -e /etc/ssl/ca-bundle.pem ] || [ -e /etc/ssl/cert.pem ] || NEED+=(ca-certificates)
if ! have useradd && [ "$PM" != apk ]; then case "$PM" in apt-get) NEED+=(passwd) ;; pacman|zypper) NEED+=(shadow) ;; *) NEED+=(shadow-utils) ;; esac; fi
[ ${#NEED[@]} -eq 0 ] || pkg "${NEED[@]}" || die "could not install: ${NEED[*]}"
# For the optional VPN support. KMule works without them; the VPN page says what is missing.
VPN=()
have openvpn || VPN+=(openvpn)
have nft || VPN+=(nftables)
have ip || { [ "$PM" = dnf ] && VPN+=(iproute) || VPN+=(iproute2); }
MISSING=
for one in ${VPN[@]+"${VPN[@]}"}; do pkg "$one" 2>/dev/null || MISSING="$MISSING $one"; done
[ -z "$MISSING" ] || echo "Note:$MISSING could not be installed; the VPN support will not be available until then.$([ "$PM" != dnf ] || echo ' On the RHEL family OpenVPN comes from EPEL: dnf install epel-release.')"

GO=
for g in "$(command -v go 2>/dev/null || true)" /usr/local/go/bin/go; do
  if [ -n "$g" ] && go_ok "$g"; then GO=$g; break; fi
done
if [ -z "$GO" ]; then
  # The distribution's own Go first, where it is new enough.
  case "$PM" in apt-get) GOPKG=golang-go ;; dnf) GOPKG=golang ;; *) GOPKG=go ;; esac
  if [ "$PM" != pacman ] && pkg "$GOPKG" 2>/dev/null && have go && go_ok "$(command -v go)"; then
    GO=$(command -v go)
  else
    # Otherwise the current one from go.dev, checked against the SHA-256
    # that go.dev publishes for it.
    case "$(uname -m)" in
      x86_64) GOARCH=amd64 ;; aarch64|arm64) GOARCH=arm64 ;; armv6l|armv7l) GOARCH=armv6l ;;
      i386|i686) GOARCH=386 ;; riscv64) GOARCH=riscv64 ;; ppc64le) GOARCH=ppc64le ;; s390x) GOARCH=s390x ;;
      *) die "no Go download for this processor: $(uname -m)" ;;
    esac
    ENTRY=$(curl -fsSL 'https://go.dev/dl/?mode=json' | tr -d ' \n\r\t' | grep -o "{\"filename\":\"go[0-9.]*\\.linux-$GOARCH\\.tar\\.gz\"[^}]*}" | head -1) || true
    GO_FILE=$(printf '%s' "$ENTRY" | sed -n 's/.*"filename":"\([^"]*\)".*/\1/p')
    GO_SHA=$(printf '%s' "$ENTRY" | sed -n 's/.*"sha256":"\([0-9a-f]\{64\}\)".*/\1/p')
    [ -n "$GO_FILE" ] && [ -n "$GO_SHA" ] || die "could not find a Go download for linux/$GOARCH on go.dev"
    TMP=$(mktemp -d)
    curl -fsSL -o "$TMP/go.tgz" "https://go.dev/dl/$GO_FILE"
    echo "$GO_SHA  $TMP/go.tgz" | sha256sum -c - >/dev/null || die "the Go download does not match its checksum"
    rm -rf /usr/local/go && tar -C /usr/local -xzf "$TMP/go.tgz" && rm -rf "$TMP"
    GO=/usr/local/go/bin/go
  fi
fi
echo "using $("$GO" version)"

say "Building KMule"
BUILD=$(mktemp -d)
( cd "$SRC" && CGO_ENABLED=0 GOFLAGS=-buildvcs=false GOCACHE="$BUILD/cache" GOTOOLCHAIN=local "$GO" build -trimpath -ldflags '-s -w' -o "$BUILD/kmule" ./cmd/kmule ) \
  || die "the build failed (on a machine with less than 1 GB of memory, add swap and try again)"
install -m 0755 "$BUILD/kmule" "$BIN"
rm -rf "$BUILD"
"$BIN" -version

say "Preparing the service"
if ! id "$RUN_USER" >/dev/null 2>&1; then
  NOLOGIN=$(command -v nologin 2>/dev/null || echo /sbin/nologin)
  if have useradd; then useradd --system --user-group --home-dir "$STATE" --shell "$NOLOGIN" "$RUN_USER"
  else addgroup -S "$RUN_USER" 2>/dev/null || true; adduser -S -D -H -h "$STATE" -s "$NOLOGIN" -G "$RUN_USER" "$RUN_USER"; fi
fi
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
  || echo "WARNING: could not give $DOWNLOADS to the $RUN_USER user; see 'Folder permissions' in docs/install.md"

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

if [ "$INIT" = systemd ]; then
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

elif [ "$INIT" = openrc ]; then
  cat > /etc/init.d/kmule <<UNIT
#!/sbin/openrc-run
description="KMule eD2K client"
supervisor=supervise-daemon
command="$BIN"
command_args="-data $STATE -listen $LISTEN"
command_user="$RUN_USER:$RUN_USER"
respawn_delay=5
output_log="/var/log/kmule.log"
error_log="/var/log/kmule.log"
rc_ulimit="-n 65536"
depend() { need net; }
start_pre() { checkpath -f -o $RUN_USER:$RUN_USER -m 0640 /var/log/kmule.log; }
UNIT
  # The VPN helper is the only part that runs as root (see above).
  cat > /etc/init.d/kmule-vpn <<UNIT
#!/sbin/openrc-run
description="KMule VPN helper (OpenVPN tunnels and kill switch)"
supervisor=supervise-daemon
command="$BIN"
command_args="-vpn-helper -data $STATE -listen $LISTEN -user $RUN_USER"
respawn_delay=5
depend() { need net; }
start_pre() { checkpath -d -m 0700 /run/kmule-vpn; }
UNIT
  chmod 0755 /etc/init.d/kmule /etc/init.d/kmule-vpn
  rc-update add kmule-vpn default >/dev/null
  rc-update add kmule default >/dev/null
  rc-service kmule-vpn restart >/dev/null 2>&1 || echo "Note: the VPN helper did not start; KMule works without it."
  rc-service kmule restart
else
  echo "Neither systemd nor OpenRC is running here, so no service was installed. Start KMule with:"
  echo "  su -s /bin/sh $RUN_USER -c '$BIN -data $STATE -listen $LISTEN'"
  echo "and, for the VPN support, as root:"
  echo "  $BIN -vpn-helper -data $STATE -listen $LISTEN -user $RUN_USER"
  exit 0
fi
firewall open

say "KMule is running"
IP=$(hostname -I 2>/dev/null | awk '{print $1}') || true
[ -n "${IP:-}" ] || IP=$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -1) || true
echo "Web interface:  http://${IP:-<this-host>}:$WEB_PORT   (https:// on the same port, with KMule's own certificate)"
for _ in 1 2 3 4 5 6 7 8 9 10; do [ -f "$STATE/auth.json" ] && break; sleep 1; done
CODE=$(sed -n 's/.*"setup_code": *"\([^"]*\)".*/\1/p' "$STATE/auth.json" 2>/dev/null || true)
if [ -n "$CODE" ]; then
  echo "Setup code:     $CODE   (asked once, to choose your password)"
else
  echo "A password is already set."
fi
echo "Forward TCP port $TCP_PORT and UDP port $UDP_PORT on the router to this machine (High ID, open Kad)."
if [ "$INIT" = systemd ]; then LOGS="journalctl -u kmule -f"; else LOGS="tail -f /var/log/kmule.log"; fi
echo "Service user:   $RUN_USER (uid $(id -u "$RUN_USER")); logs: $LOGS"
echo "Update: run this script again. Remove: $0 --uninstall (downloads and settings stay)."
