#!/usr/bin/env bash
# Builds chori.app for Apple silicon and Intel. Needs a Mac with Xcode.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CORE_DIR="$ROOT/core"
APP_DIR="$ROOT/app"
export MACOSX_DEPLOYMENT_TARGET=12.0

join() { # <file>: makes <file> from <file>.arm64 and <file>.x86_64
  lipo -create -output "$1" "$1.arm64" "$1.x86_64"
  rm "$1.arm64" "$1.x86_64"
}

echo "==> Building Go core for macOS..."
cd "$CORE_DIR"
mkdir -p build
for name in chori-core chori-helper; do
  for arch in arm64 x86_64; do
    goarch=$arch
    [[ $arch == x86_64 ]] && goarch=amd64
    CGO_ENABLED=1 GOOS=darwin GOARCH=$goarch CC="clang -arch $arch" \
      go build -trimpath -ldflags="-s -w" -o "build/$name.$arch" "./cmd/$name"
  done
  join "build/$name"
done

echo "==> Building Flutter macOS release (chori)..."
cd "$APP_DIR"
flutter pub get
flutter build macos --release --dart-define-from-file="$ROOT/private/build.json" "$@"

APP="$APP_DIR/build/macos/Build/Products/Release/chori.app"
DEST="$APP/Contents/Resources/core"
rm -rf "$DEST"
mkdir -p "$DEST"
cp "$CORE_DIR/build/chori-core" "$CORE_DIR/build/chori-helper" "$DEST/"
(
  cd "$CORE_DIR"
  go run ./cmd/fetch-aether macos "$DEST"
  go run ./cmd/build-psiphon macos "$DEST"
  go run ./cmd/fetch-tor macos "$DEST"
)
find "$DEST" -name '*.arm64' | while read -r part; do join "${part%.arm64}"; done

echo "==> Signing..."
find "$DEST" -type f | while read -r file; do
  if file -b "$file" | grep -q Mach-O; then
    chmod 0755 "$file"
    codesign --force --sign - "$file"
  fi
done
codesign --force --sign - --entitlements "$APP_DIR/macos/Runner/Release.entitlements" "$APP"
codesign --verify --deep --strict "$APP"
echo "==> Done: $APP"
