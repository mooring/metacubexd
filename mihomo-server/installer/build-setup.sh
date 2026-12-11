#!/bin/sh
# Build the Windows setup.exe: cross-compile mxserver.exe, fetch the
# mihomo Windows kernel + wintun.dll, stage the payload with the
# prebuilt UI, and compile the NSIS installer.
#
# Requires: Go, curl, python3, makensis (NSIS 3).
# Usage:    ./build-setup.sh [output setup.exe path]
set -eu
cd "$(dirname "$0")/.."   # mihomo-server/

MIHOMO_VERSION="${MIHOMO_VERSION:-v1.19.34}"
WINTUN_VERSION="${WINTUN_VERSION:-0.14.1}"
OUT="${1:-mxserver-setup.exe}"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$WORK/payload"

echo "== mxserver.exe"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build \
  -ldflags "-s -w" -buildvcs=false -trimpath \
  -o "$WORK/payload/mxserver.exe" .

echo "== mihomo.exe ($MIHOMO_VERSION)"
curl -fsSL -o "$WORK/mihomo.zip" \
  "https://github.com/MetaCubeX/mihomo/releases/download/$MIHOMO_VERSION/mihomo-windows-amd64-$MIHOMO_VERSION.zip"
python3 - "$WORK" <<'PY'
import sys, zipfile
work = sys.argv[1]
z = zipfile.ZipFile(f"{work}/mihomo.zip")
name = [n for n in z.namelist() if n.endswith(".exe")][0]
open(f"{work}/payload/mihomo.exe", "wb").write(z.read(name))
PY

echo "== wintun.dll ($WINTUN_VERSION)"
curl -fsSL -o "$WORK/wintun.zip" \
  "https://www.wintun.net/builds/wintun-$WINTUN_VERSION.zip"
python3 - "$WORK" <<'PY'
import sys, zipfile
work = sys.argv[1]
z = zipfile.ZipFile(f"{work}/wintun.zip")
open(f"{work}/payload/wintun.dll", "wb").write(z.read("wintun/bin/amd64/wintun.dll"))
PY

echo "== ui"
cp -r ui "$WORK/payload/ui"

echo "== setup.exe"
makensis -V2 -DPAYLOAD="$WORK/payload" -DOUTFILE="$OUT" installer/mxserver.nsi
ls -la "$OUT"
