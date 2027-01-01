#!/usr/bin/env bash
# Writes THIRD_PARTY.txt: the licences of everything that ends up inside
# KMule's programs. Run it again when desktop/go.mod changes. Needs Go 1.26.
#
# Scrive THIRD_PARTY.txt: le licenze di tutto ciò che finisce dentro i
# programmi di KMule. Va rilanciato quando cambia desktop/go.mod.
set -euo pipefail
cd "$(dirname "$0")/../desktop"
out=../THIRD_PARTY.txt
list() { for os in windows darwin linux; do
  CGO_ENABLED=0 GOOS=$os GOARCH=amd64 go list -tags "purego production" -deps \
    -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' .
done | grep -v '^kmule ' | sort -u; }
part() { printf '\n%s\n%s\n%s\n\n' "$(printf '=%.0s' {1..72})" "$1" "$(printf '=%.0s' {1..72})"; cat "$2"; }
{
  echo "Third-party software in KMule's programs / Software di terzi nei programmi di KMule"
  echo
  echo "KMule itself is under the GNU GPL, version 2 or later: see LICENSE."
  echo "The server (kmule) contains only the Go standard library and runtime."
  echo "The desktop client (kmule-desktop) also contains the libraries below."
  echo
  echo "The macOS and Linux desktop clients contain purego, which is under the"
  echo "Apache License 2.0. That licence goes with version 3 of the GPL, not with"
  echo "version 2, so those two programs as a whole are distributed under the GNU"
  echo "GPL, version 3: see GPL-3.0.txt (in the repository: desktop/build/)."
  part "Go standard library and runtime (every program)" "$(go env GOROOT)/LICENSE"
  list | while read -r path version dir; do
    part "$path $version" "$dir/LICENSE"
    [ ! -f "$dir/NOTICE" ] || part "$path $version, NOTICE" "$dir/NOTICE"
    if [ "$path" = github.com/wailsapp/wails/v3 ]; then
      for d in internal/webview2/webviewloader internal/go-common-file-dialog; do part "$path $version, $d" "$dir/$d/LICENSE"; done
    fi
  done
} >"$out"
echo "THIRD_PARTY.txt: $(grep -c '^====' "$out" | awk '{print $1/2}') notices"
