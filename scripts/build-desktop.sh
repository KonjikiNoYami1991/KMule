#!/usr/bin/env bash
# Builds the desktop client on any machine with Go 1.26 or later, with no C
# compiler: one package per system. Nothing is published.
#
#   ./scripts/build-desktop.sh                     # Windows x64
#   ./scripts/build-desktop.sh darwin/arm64        # Mac with Apple Silicon
#   ./scripts/build-desktop.sh windows/amd64 linux/amd64 darwin/amd64
#
# Costruisce il client desktop su qualsiasi macchina con Go 1.26 o più
# recente, senza compilatore C: un pacchetto per sistema. Non pubblica nulla.
set -euo pipefail
cd "$(dirname "$0")/.."
version="$(sed -n 's/^const Version = "\(.*\)"/\1/p' internal/engine/engine.go)"
[ $# -gt 0 ] || set -- windows/amd64
trap 'rm -f desktop/rsrc_windows_*.syso' EXIT
for target in "$@"; do
  os="${target%/*}"; arch="${target#*/}"
  name="kmule-desktop-$os-$arch"; out="dist/$name"
  rm -rf "$out" "$out.zip" "$out.tar.gz"; mkdir -p "$out"
  flags="-s -w -buildid="; exe="$out/kmule-desktop"
  case "$os" in
    windows) flags="$flags -H windowsgui"; exe="$exe.exe"
      (cd desktop && KMULE_ARCH="$arch" go run ./build/tool syso build/icon.png "$version" "rsrc_windows_$arch.syso") ;;
    darwin) app="$out/KMule.app/Contents"; mkdir -p "$app/MacOS" "$app/Resources"; exe="$app/MacOS/kmule-desktop"
      sed "s/@VERSION@/$version/" desktop/build/Info.plist >"$app/Info.plist"
      (cd desktop && go run ./build/tool icns build/icon.png - "../$app/Resources/kmule.icns") ;;
  esac
  # -trimpath and an empty build id keep the folders of the build machine
  # out of the program. purego: macOS and Linux libraries are found when the
  # program starts, so no system needs to be at hand here.
  (cd desktop && CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -tags "purego production" -trimpath -buildvcs=false -ldflags "$flags" -o "../$exe" .)
  cp desktop/build/README.txt desktop/build/LEGGIMI.txt LICENSE THIRD_PARTY.txt "$out/"
  [ "$os" = windows ] || cp desktop/build/GPL-3.0.txt "$out/" # purego, Apache 2.0: see THIRD_PARTY.txt
  if [ "$os" = linux ]; then tar -C dist -czf "$out.tar.gz" --owner=0 --group=0 --numeric-owner "$name"; echo "$out.tar.gz"
  elif command -v zip >/dev/null; then (cd dist && zip -qr "$name.zip" "$name"); echo "$out.zip"
  else echo "$out (zip is not installed: the folder is the package)"; fi
done
