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
app_runs() { pgrep -f "$APP/Contents/MacOS/chori" >/dev/null; }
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

explain() {
  shot "failed-${1// /-}"
  echo "$1"
  log show --last 2m --style compact --predicate 'process == "chori"' 2>/dev/null | grep -iE "exception|flutter|selector|error" | tail -40 || true
  local pid
  pid="$(pgrep -f "$APP/Contents/MacOS/chori" | head -1)" && sample "$pid" 2 2>/dev/null | head -60
  exit 1
}

open "$APP"
wait_for 20 app_runs || explain "chori did not start"
sleep 10
shot 1-first-open
osascript -e 'tell application "chori" to quit'
wait_for 30 all_gone || explain "chori did not quit"

# The core only starts behind the code screen. This account does not exist.
DATA="$HOME/Library/Application Support/ChoriConnect"
mkdir -p "$DATA"
cp "$(dirname "$0")/activation.json" "$DATA/activation.json"
open "$APP"
wait_for 40 core_runs || explain "The core did not start"
sleep 12
shot 2-home
pgrep -fl "$APP/"
osascript -e 'tell application "chori" to quit'
wait_for 30 all_gone || explain "chori did not quit with a core"

# After a login the app connects without a window.
open "$APP" --args --startup
wait_for 40 core_runs || explain "The core did not start without a window"
sleep 5
shot 3-started-hidden
open "$APP"
sleep 4
shot 4-opened-again
osascript -e 'tell application "chori" to quit'
wait_for 30 all_gone || explain "chori did not quit after a hidden start"
