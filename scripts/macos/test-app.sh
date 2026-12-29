#!/usr/bin/env bash
# Installs the disk image like a user would, opens the app, takes pictures and
# quits it. Meant for a throwaway Mac.
set -euo pipefail

DMG="$1"
SCREENS="$2"
APP=/Applications/chori.app
CORE="$APP/Contents/Resources/core"
mkdir -p "$SCREENS"

wait_for() { # <seconds> <command...>
  local left="$1"
  shift
  until "$@"; do
    ((left--)) || return 1
    sleep 1
  done
}
core_runs() { pgrep -f "$CORE/chori-core" >/dev/null; }
all_gone() { ! pgrep -f "$APP/" >/dev/null; }
shot() { screencapture -x "$SCREENS/$1.png" || echo "No picture of $1"; }

hdiutil attach "$DMG" -nobrowse -mountpoint /tmp/chori-dmg
[[ -L /tmp/chori-dmg/Applications ]]
ditto /tmp/chori-dmg/chori.app "$APP"
hdiutil detach /tmp/chori-dmg
codesign --verify --deep --strict "$APP"

for program in "$APP/Contents/MacOS/chori" "$CORE"/{chori-core,chori-helper,aether/aether,psiphon/psiphon-tunnel-core,tor/tor,tor/lyrebird}; do
  lipo "$program" -verify_arch arm64 x86_64 || { echo "$program is not universal"; exit 1; }
done

open "$APP"
wait_for 40 core_runs || { shot not-started; echo "The core did not start"; exit 1; }
sleep 12
shot 1-open
pgrep -fl "$APP/"
[[ -f "$HOME/Library/Application Support/ChoriConnect/state.json" ]] || echo "No saved state yet"

osascript -e 'tell application "chori" to quit'
wait_for 30 all_gone || { shot still-running; echo "chori did not quit"; exit 1; }

# After a login the app connects without a window.
open "$APP" --args --startup
wait_for 40 core_runs || { shot hidden-not-started; echo "The core did not start without a window"; exit 1; }
sleep 5
shot 2-started-hidden
open "$APP"
sleep 4
shot 3-opened-again
osascript -e 'tell application "chori" to quit'
wait_for 30 all_gone || { echo "chori did not quit the second time"; exit 1; }
