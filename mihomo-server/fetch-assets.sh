#!/bin/sh
# Downloads the runtime assets that are not kept in git:
#   bin/mihomo  - mihomo release binary for this platform (via uname)
#   ui/         - MetaCubeXD prebuilt UI (gh-pages build)
set -e
cd "$(dirname "$0")"
MIHOMO_VERSION=${MIHOMO_VERSION:-v1.19.34}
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
curl -sL "https://github.com/MetaCubeX/mihomo/releases/download/${MIHOMO_VERSION}/mihomo-${OS}-${ARCH}-${MIHOMO_VERSION}.gz" | gunzip > bin/mihomo
chmod +x bin/mihomo
curl -sL 'https://github.com/MetaCubeX/metacubexd/archive/refs/heads/gh-pages.zip' -o /tmp/metacubexd-ui.zip
rm -rf ui /tmp/mxd-ui && mkdir ui
python3 -c "import zipfile; zipfile.ZipFile('/tmp/metacubexd-ui.zip').extractall('/tmp/mxd-ui')"
cp -r /tmp/mxd-ui/metacubexd-gh-pages/. ui/
echo "assets ready: bin/mihomo (${OS}/${ARCH}), ui/"
