#!/usr/bin/env bash
# Builds KMule for Windows on any machine with Go: one kmule.exe with the web
# interface inside, and a zip with the notes beside it. Nothing is published.
#
#   ./scripts/build-windows.sh            # amd64
#   GOARCH=arm64 ./scripts/build-windows.sh
#
# Costruisce KMule per Windows su qualsiasi macchina con Go: un solo kmule.exe
# con l'interfaccia web dentro, e uno zip con le note accanto. Non pubblica nulla.
set -euo pipefail
cd "$(dirname "$0")/.."
arch="${GOARCH:-amd64}"
out="dist/kmule-windows-$arch"
rm -rf "$out" "$out.zip"
mkdir -p "$out"
# -trimpath and an empty build id keep the folders of the build machine out
# of the program.
CGO_ENABLED=0 GOOS=windows GOARCH="$arch" go build -trimpath -buildvcs=false \
  -ldflags "-s -w -buildid=" -o "$out/kmule.exe" ./cmd/kmule
cp windows/README.txt windows/LEGGIMI.txt LICENSE THIRD_PARTY.txt "$out/"
if command -v zip >/dev/null; then (cd dist && zip -qr "kmule-windows-$arch.zip" "kmule-windows-$arch"); echo "dist/kmule-windows-$arch.zip"
else echo "$out (zip is not installed: the folder is the package)"; fi
