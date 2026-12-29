#!/usr/bin/env bash
# Packs the app that build_macos.sh made into dist/chori-macos-<version>.dmg
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="${1:?usage: package_macos.sh <version>}"
OUT="$ROOT/dist/chori-macos-$VERSION.dmg"

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$ROOT/dist"
ditto "$ROOT/app/build/macos/Build/Products/Release/chori.app" "$WORK/chori.app"
ln -s /Applications "$WORK/Applications"

# Spotlight sometimes keeps the new image busy.
for try in 1 2 3 4 5; do
  hdiutil create -volname chori -srcfolder "$WORK" -fs HFS+ -format UDZO -ov "$OUT" && break
  [[ $try == 5 ]] && exit 1
  sleep 5
done
echo "==> Done: $OUT"
