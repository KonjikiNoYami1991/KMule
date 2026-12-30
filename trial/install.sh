#!/usr/bin/env bash
# KMule engine trial: installs aMule and MyMule side by side on a Debian or
# Ubuntu system (Proxmox LXC, VM, bare server) so that both can be measured on
# the same files. Run as root. Safe to run again: settings and data are kept.
#
#   ./trial/install.sh                   install, start the services, print access data
#   ./trial/install.sh --binaries-only   packages and engines only (Docker image build)
#   ./trial/install.sh --configure-only  settings only, no services (Docker container start)
#
# Settings (environment variables, all optional):
#   KMULE_DATA   where downloads go                (default /srv/kmule-trial)
#   KMULE_SHARE  folder shared by both engines, subfolders included
#                                                  (default <KMULE_DATA>/shared)
#   KMULE_BIND   address of the web UIs and APIs   (default 0.0.0.0)
set -euo pipefail

AMULE_VERSION=3.2.0
MYMULE_VERSION=1.4.1
# SHA-256 of the upstream archives. aMule publishes no checksum file, so its
# values were computed from the release downloads on 2026-12-30. MyMule's come
# from its own SHA256SUMS.
AMULE_SHA_x64=f78bbe4b2dd765a02c267ef36be4970e1d3c0d2e02b86727f188e3e4042d3567
AMULE_SHA_arm64=8348f84aa074d5b53518077882c04164a76fa81eb9842365ab4298e65427d0b1
MYMULE_SHA_amd64=cde921b74fc836b36f9581fea75105d75241323e6df79ae0af213de3598ad066
MYMULE_SHA_arm64=a1cb3796d148d7251b70fd20027b3add970239a1500bae03605aa8ef219e2d6f

PREFIX=/opt/kmule-trial
STATE=/var/lib/kmule-trial
DATA=${KMULE_DATA:-/srv/kmule-trial}
SHARE=${KMULE_SHARE:-$DATA/shared}
BIND=${KMULE_BIND:-0.0.0.0}
RUN_USER=kmule

# Ports. Each engine needs its own, forwarded on the router, to get a High ID.
AMULE_TCP=4662   # aMule also uses UDP 4665 (TCP + 3) for servers
AMULE_UDP=4672
AMULE_EC=4712    # loopback only
AMULE_WEB=4711
MYMULE_TCP=4762
MYMULE_UDP=4772
MYMULE_WEB=4721

MODE=${1:-all}
case "$MODE" in all|--binaries-only|--configure-only) ;; *) echo "unknown option: $MODE" >&2; exit 2 ;; esac

say() { printf '\n== %s\n' "$*"; }
die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }

[ "$(id -u)" = 0 ] || die "run this as root"
command -v apt-get >/dev/null || die "this installer supports Debian and Ubuntu"
SRC_DIR=$(cd "$(dirname "$0")" && pwd)

case "$(uname -m)" in
  x86_64)  A_ARCH=x64;   M_ARCH=amd64; A_SHA=$AMULE_SHA_x64;   M_SHA=$MYMULE_SHA_amd64 ;;
  aarch64) A_ARCH=arm64; M_ARCH=arm64; A_SHA=$AMULE_SHA_arm64; M_SHA=$MYMULE_SHA_arm64 ;;
  *) die "unsupported CPU: $(uname -m)" ;;
esac

if [ "$MODE" != "--configure-only" ]; then
say "Installing system packages"
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq --no-install-recommends ca-certificates curl tar python3 >/dev/null

say "Creating user and folders"
id "$RUN_USER" >/dev/null 2>&1 || useradd --system --home-dir "$STATE" --shell /usr/sbin/nologin "$RUN_USER"
mkdir -p "$PREFIX"

fetch() { # url sha256 destination-dir
  local tmp; tmp=$(mktemp)
  curl -fsSL --retry 3 -o "$tmp" "$1" || die "download failed: $1"
  echo "$2  $tmp" | sha256sum -c --status || die "checksum mismatch for $1"
  rm -rf "$3"; mkdir -p "$3"
  tar -xzf "$tmp" -C "$3" --strip-components=1
  rm -f "$tmp"
}

if [ "$(cat "$PREFIX/amule/.version" 2>/dev/null)" != "$AMULE_VERSION" ]; then
  say "Downloading aMule $AMULE_VERSION"
  fetch "https://github.com/amule-org/amule/releases/download/$AMULE_VERSION/aMule-$AMULE_VERSION-Linux-$A_ARCH-static.tar.gz" "$A_SHA" "$PREFIX/amule"
  echo "$AMULE_VERSION" > "$PREFIX/amule/.version"
fi
if [ "$(cat "$PREFIX/mymule/.version" 2>/dev/null)" != "$MYMULE_VERSION" ]; then
  say "Downloading MyMule $MYMULE_VERSION"
  fetch "https://github.com/i234dev/MyMule/releases/download/v$MYMULE_VERSION/mymule-v$MYMULE_VERSION-linux-$M_ARCH.tar.gz" "$M_SHA" "$PREFIX/mymule"
  echo "$MYMULE_VERSION" > "$PREFIX/mymule/.version"
fi
install -m 755 "$SRC_DIR/kmule-trial" /usr/local/bin/kmule-trial
install -m 755 "$SRC_DIR/run-all.sh" "$SRC_DIR/install.sh" "$PREFIX/"
fi
[ "$MODE" = "--binaries-only" ] && exit 0
mkdir -p "$SHARE"
mkdir -p "$STATE/amule" "$STATE/mymule" \
         "$DATA/amule/temp" "$DATA/amule/incoming" "$DATA/mymule/temp" "$DATA/mymule/incoming"

# One generated secret protects both web UIs and APIs. It is kept across runs.
ENV_FILE=$STATE/trial.env
if [ ! -f "$ENV_FILE" ]; then
  SECRET=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
  EC_SECRET=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
  umask 077
  cat > "$ENV_FILE" <<EOT
KMULE_SECRET=$SECRET
KMULE_EC_SECRET=$EC_SECRET
EOT
  umask 022
fi
# shellcheck disable=SC1090
. "$ENV_FILE"
cat > "$STATE/endpoints.env" <<EOT
KMULE_AMULE_URL=http://127.0.0.1:$AMULE_WEB
KMULE_MYMULE_URL=http://127.0.0.1:$MYMULE_WEB
KMULE_SAMPLES=$STATE/samples.csv
EOT

say "Writing engine settings"
EC_MD5=$(printf %s "$KMULE_EC_SECRET" | md5sum | cut -d' ' -f1)
if [ ! -f "$STATE/amule/amule.conf" ]; then
  # Only what differs from aMule's defaults; amuled fills in the rest.
  cat > "$STATE/amule/amule.conf" <<EOT
[eMule]
Nick=kmule-trial
Port=$AMULE_TCP
UDPPort=$AMULE_UDP
TempDir=$DATA/amule/temp
IncomingDir=$DATA/amule/incoming
ConnectToKad=1
ConnectToED2K=1
Autoconnect=1
Reconnect=1
UPnPEnabled=0
MaxUpload=0
[ExternalConnect]
AcceptExternalConnections=1
ECAddress=127.0.0.1
ECPort=$AMULE_EC
ECPassword=$EC_MD5
[Obfuscation]
IsClientCryptLayerSupported=1
IsCryptLayerRequested=1
IsClientCryptLayerRequired=0
EOT
fi
if [ ! -f "$STATE/amule/amuleapi.conf" ]; then
  cat > "$STATE/amule/amuleapi.conf" <<EOT
[Server]
BindAddress=$BIND
Port=$AMULE_WEB
[EC]
Host=127.0.0.1
Port=$AMULE_EC
PasswordMD5=$EC_MD5
Encryption=1
EOT
fi
printf '%s\n' "$DATA/amule" "$SHARE" > "$STATE/amule/allowed-remote-dirs.dat"
# The shared folder, with its subfolders. MyMule shares one level per entry,
# so it gets every subfolder listed.
printf '%s\n' "$SHARE" > "$STATE/amule/shareddir-recursive.dat"
SHARE_LIST=$(find "$SHARE" -type d 2>/dev/null | paste -sd';')
chmod 600 "$STATE/amule/amule.conf" "$STATE/amule/amuleapi.conf"

# MyMule reads MYMULE_<SETTING> variables, which win over its own file.
cat > "$STATE/mymule.env" <<EOT
MYMULE_HOME=$STATE/mymule
MYMULE_NICK=kmule-trial
MYMULE_PORT=$MYMULE_TCP
MYMULE_KAD_PORT=$MYMULE_UDP
MYMULE_TEMP_DIR=$DATA/mymule/temp
MYMULE_DOWNLOAD_DIR=$DATA/mymule/incoming
MYMULE_API_LISTEN=$BIND:$MYMULE_WEB
MYMULE_API_KEY=$KMULE_SECRET
MYMULE_WEB_UI=true
MYMULE_SHARED_DIRS="${SHARE_LIST:-$SHARE}"
MYMULE_UPNP=false
MYMULE_ED3K=false
MYMULE_OBFUSCATION=true
MYMULE_UPLOAD_LIMIT=0
MYMULE_UPDATE_CHECK=false
EOT
chmod 600 "$STATE/mymule.env"
chown -R "$RUN_USER": "$STATE"
chown "$RUN_USER": "$DATA" "$DATA"/* "$DATA"/*/* 2>/dev/null || true

if ! setpriv --reuid "$RUN_USER" --regid "$RUN_USER" --init-groups \
     sh -c 'test -r "$1" && test -x "$1"' sh "$SHARE"; then
  printf '\nWARNING: user %s cannot read %s, so nothing in it will be shared.\n' "$RUN_USER" "$SHARE"
  printf '         Give that user read access, or map the folder with matching ownership.\n'
fi

if ! setpriv --reuid "$RUN_USER" --regid "$RUN_USER" --init-groups \
     sh -c 'test -w "$1/amule/temp" && test -w "$1/mymule/temp"' sh "$DATA"; then
  printf '\nWARNING: user %s (uid %s) cannot write to %s, so downloads will fail.\n' \
         "$RUN_USER" "$(id -u "$RUN_USER")" "$DATA"
  printf '         In an unprivileged LXC a host folder must belong to host uid 100000 + that uid.\n'
fi

say "Setting the aMule web password"
printf '%s\n' "$KMULE_SECRET" | setpriv --reuid "$RUN_USER" --regid "$RUN_USER" --init-groups \
  "$PREFIX/amule/amuleapi" --config-dir="$STATE/amule" --set-admin-pass-stdin >/dev/null

if [ "$MODE" = all ]; then
  say "Installing services"
  HARDEN="NoNewPrivileges=yes
ProtectSystem=strict
PrivateTmp=yes
ReadWritePaths=$STATE $DATA"
  unit() { # name description after exec [extra]
    cat > "/etc/systemd/system/$1.service" <<EOT
[Unit]
Description=$2
After=network-online.target $3
Wants=network-online.target

[Service]
User=$RUN_USER
ExecStart=$4
Restart=on-failure
RestartSec=5
TimeoutStopSec=60
${5:-}
$HARDEN

[Install]
WantedBy=multi-user.target
EOT
  }
  unit kmule-amuled   "KMule trial: aMule daemon" "" \
       "$PREFIX/amule/amuled -c $STATE/amule -o -d"
  unit kmule-amuleapi "KMule trial: aMule web UI and API" "kmule-amuled.service" \
       "$PREFIX/amule/amuleapi --config-dir=$STATE/amule --no-log-file" \
       "ExecStartPre=/bin/sleep 5
WorkingDirectory=$PREFIX/amule"
  unit kmule-mymule   "KMule trial: MyMule" "" \
       "$PREFIX/mymule/mymule daemon" "EnvironmentFile=$STATE/mymule.env"
  unit kmule-watch    "KMule trial: measurements" "kmule-amuleapi.service kmule-mymule.service" \
       "/usr/local/bin/kmule-trial watch"
  systemctl daemon-reload
  systemctl enable --now kmule-amuled kmule-mymule kmule-amuleapi kmule-watch >/dev/null 2>&1
  systemctl restart kmule-amuled kmule-mymule kmule-amuleapi kmule-watch
fi

IP=$(hostname -I 2>/dev/null | awk '{print $1}')
cat <<EOT

== Ready
  aMule  web UI: http://${IP:-<address>}:$AMULE_WEB    (password below)
  MyMule web UI: http://${IP:-<address>}:$MYMULE_WEB    (key below)
  Password / key: $KMULE_SECRET
  Downloads:      $DATA
  Shared folder:  $SHARE

  Forward these ports on the router to this machine:
    aMule : TCP $AMULE_TCP, UDP $AMULE_UDP, UDP $((AMULE_TCP + 3))
    MyMule: TCP $MYMULE_TCP, UDP $MYMULE_UDP

  Next:  kmule-trial status
         kmule-trial add links.txt
         kmule-trial report
EOT
