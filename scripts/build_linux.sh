#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CORE_DIR="$ROOT/core"
APP_DIR="$ROOT/app"

echo "==> Building Go core for Linux..."
cd "$CORE_DIR"
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o build/chori-core ./cmd/chori-core

echo "==> Building Flutter Linux release (chori)..."
cd "$APP_DIR"
flutter pub get
flutter build linux --release --dart-define-from-file="$ROOT/private/build.json" "$@"

BUNDLE_DIR="$APP_DIR/build/linux/x64/release/bundle"
cp "$CORE_DIR/build/chori-core" "$BUNDLE_DIR/chori-core"
(cd "$CORE_DIR" && go run ./cmd/fetch-aether linux "$BUNDLE_DIR" && go run ./cmd/build-psiphon linux "$BUNDLE_DIR" && go run ./cmd/fetch-tor linux "$BUNDLE_DIR")
install -m 0755 "$ROOT/scripts/linux/install-tunnel.sh" "$BUNDLE_DIR/install-tunnel.sh"
# Generate the five AppIndicator icons from the same logo as the Flutter UI.
python3 - "$BUNDLE_DIR/data/tray" <<'PY'
from pathlib import Path
import sys
from PIL import Image, ImageDraw

out = Path(sys.argv[1])
out.mkdir(exist_ok=True)
logo = Image.open("assets/chori-logo.png").convert("RGBA").resize((96, 96))
for badge, color in dict(off=None, finding="#FFC247", vpn="#30D891",
                         proxy="#52ACFF", blocked="#FF5757").items():
    icon = logo.copy()
    if color:
        ImageDraw.Draw(icon).ellipse((54, 54, 94, 94), color, "#161820", 5)
    icon.save(out / f"chori-{badge}.png")
PY
echo "==> Done: $BUNDLE_DIR/chori"
