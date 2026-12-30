#!/usr/bin/env bash
# Docker entry point: configures on first start, then runs both engines and the
# measurements in one container. If any of them exits, the container exits, so
# that Docker restarts it.
set -euo pipefail
PREFIX=/opt/kmule-trial
STATE=/var/lib/kmule-trial

"$PREFIX/install.sh" --configure-only
as_user() { setpriv --reuid kmule --regid kmule --init-groups "$@"; }

set -a; . "$STATE/mymule.env"; set +a
as_user "$PREFIX/amule/amuled" -c "$STATE/amule" -o -d &
as_user "$PREFIX/mymule/mymule" daemon &
sleep 5
(cd "$PREFIX/amule" && as_user ./amuleapi --config-dir="$STATE/amule" --no-log-file) &
as_user /usr/local/bin/kmule-trial watch &

trap 'kill -TERM $(jobs -p) 2>/dev/null; wait; exit 0' TERM INT
wait -n || true
kill -TERM $(jobs -p) 2>/dev/null || true
wait
exit 1
