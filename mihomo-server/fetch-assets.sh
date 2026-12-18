#!/bin/sh
# Downloads the runtime assets that are not kept in git:
#   bin/mihomo  - mihomo release binary for this platform (via uname)
#   ui/         - MetaCubeXD prebuilt UI (gh-pages build)
# Direct GitHub first, then public mirrors — direct github.com is
# unreachable from some networks. Downloads land in temp files and
# are verified before replacing anything, so a failed fetch never
# clobbers a working bin/mihomo.
set -e
cd "$(dirname "$0")"
MIHOMO_VERSION=${MIHOMO_VERSION:-v1.19.35}
case "$(uname -s)" in
  Darwin) OS=darwin ;;
  *)      OS=linux ;;
esac
case "$(uname -m)" in
  x86_64)        ARCH=amd64 ;;
  arm64|aarch64) ARCH=arm64 ;;
  *)             ARCH=amd64 ;;
esac
mkdir -p bin

fetch() { # fetch URL DEST — direct, then mirrors
  for u in "$1" "https://ghproxy.net/$1" "https://gh-proxy.com/$1"; do
    if curl -fsSL --connect-timeout 15 --max-time 300 -o "$2" "$u"; then
      return 0
    fi
    echo "fetch failed: $u" >&2
  done
  return 1
}

asset="mihomo-${OS}-${ARCH}-${MIHOMO_VERSION}.gz"
fetch "https://github.com/MetaCubeX/mihomo/releases/download/${MIHOMO_VERSION}/${asset}" bin/mihomo.gz.tmp
gunzip -c bin/mihomo.gz.tmp > bin/mihomo.tmp
rm -f bin/mihomo.gz.tmp
chmod +x bin/mihomo.tmp
if ! ./bin/mihomo.tmp -v 2>/dev/null | grep -q " ${MIHOMO_VERSION} "; then
  echo "downloaded mihomo does not report ${MIHOMO_VERSION}; keeping existing bin/mihomo" >&2
  rm -f bin/mihomo.tmp
  exit 1
fi
mv -f bin/mihomo.tmp bin/mihomo

fetch 'https://github.com/MetaCubeX/metacubexd/archive/refs/heads/gh-pages.zip' /tmp/metacubexd-ui.zip
rm -rf ui /tmp/mxd-ui && mkdir ui
python3 -c "import zipfile; zipfile.ZipFile('/tmp/metacubexd-ui.zip').extractall('/tmp/mxd-ui')"
cp -r /tmp/mxd-ui/metacubexd-gh-pages/. ui/
echo "assets ready: bin/mihomo (${OS}/${ARCH} ${MIHOMO_VERSION}), ui/"
