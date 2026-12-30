#!/bin/sh
# Downloads the runtime assets that are not kept in git:
#   bin/mihomo  - mihomo release binary for this platform (via uname)
#   ui/         - fork UI bundle (mooring/metacubexd ui-v* release;
#                 upstream gh-pages UI lacks mxserver login/pages)
# Direct GitHub first, then public mirrors — direct github.com is
# unreachable from some networks. Downloads land in temp files and
# are verified before replacing anything, so a failed fetch never
# clobbers a working bin/mihomo.
set -e
cd "$(dirname "$0")"
MIHOMO_VERSION=${MIHOMO_VERSION:-v1.19.35}
case "$(uname -s)" in
  Darwin)  OS=darwin ;;
  FreeBSD) OS=freebsd ;;
  *)       OS=linux ;;
esac
case "$(uname -m)" in
  x86_64|amd64)  ARCH=amd64 ;;
  arm64|aarch64) ARCH=arm64 ;;
  *)             ARCH=amd64 ;;
esac
mkdir -p bin

fetch() { # fetch URL DEST — direct, then mirrors
  for u in "$1" "https://gh-proxy.com/$1" "https://ghproxy.net/$1"; do
    if curl -fsSL --connect-timeout 15 --max-time 1800 --speed-limit 1024 --speed-time 60 -o "$2" "$u"; then
      return 0
    fi
    echo "fetch failed: $u" >&2
  done
  return 1
}

assets="mihomo-${OS}-${ARCH}-${MIHOMO_VERSION}.gz"
if [ "$ARCH" = amd64 ]; then
  # Plain amd64 needs x86-64-v3 (AVX2); older CPUs need -compatible.
  assets="$assets mihomo-${OS}-amd64-compatible-${MIHOMO_VERSION}.gz"
fi
verified=0
for asset in $assets; do
  fetch "https://github.com/MetaCubeX/mihomo/releases/download/${MIHOMO_VERSION}/${asset}" bin/mihomo.gz.tmp || continue
  gunzip -c bin/mihomo.gz.tmp > bin/mihomo.tmp
  rm -f bin/mihomo.gz.tmp
  chmod +x bin/mihomo.tmp
  if ./bin/mihomo.tmp -v 2>/dev/null | grep -q " ${MIHOMO_VERSION} "; then
    verified=1
    break
  fi
  echo "$asset does not run/report ${MIHOMO_VERSION} on this CPU" >&2
done
if [ "$verified" -ne 1 ]; then
  echo "no usable mihomo ${MIHOMO_VERSION} asset; keeping existing bin/mihomo" >&2
  rm -f bin/mihomo.tmp
  exit 1
fi
mv -f bin/mihomo.tmp bin/mihomo

UI_VERSION=${UI_VERSION:-$(sed -n 's/.*"version": "\([0-9.]*\)".*/\1/p' ../packages/ui/package.json | head -1)}
fetch "https://github.com/mooring/metacubexd/releases/download/ui-v${UI_VERSION}/ui.zip" /tmp/metacubexd-ui.zip
rm -rf ui && mkdir ui
python3 -c "import zipfile; zipfile.ZipFile('/tmp/metacubexd-ui.zip').extractall('ui')"
echo "$UI_VERSION" > ui/ui-version.txt
echo "assets ready: bin/mihomo (${OS}/${ARCH} ${MIHOMO_VERSION}), ui/"
