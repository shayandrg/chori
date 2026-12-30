#!/usr/bin/env bash
# Runs the live VPN test through the installed helper, then checks that removing
# the helper leaves nothing behind. Meant for a throwaway Mac.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
TEST="$1"
HELPER="${2:-$ROOT/app/build/macos/Build/Products/Release/chori.app/Contents/Resources/core/chori-helper}"
LABEL=dev.choriconnect.helper
INSTALLED="/Library/PrivilegedHelperTools/$LABEL"

sudo "$HELPER" install "$(id -u)"
"$HELPER" installed
ls -l "$INSTALLED"

code=0
"$INSTALLED" run "$TEST" -test.run '^TestVPNLive$' -test.v -test.timeout 5m || code=$?
if [[ $code != 0 ]]; then
  sudo pfctl -a com.apple/000.dev.choriconnect -s rules || true
  netstat -rn -f inet | head -30 || true
  scutil --dns | head -30 || true
  sudo log show --last 3m --predicate 'eventMessage CONTAINS "choriconnect"' --style compact 2>/dev/null | tail -20 || true
fi

sudo "$HELPER" uninstall
for left in "$INSTALLED" "/Library/LaunchDaemons/$LABEL.plist" "/var/run/$LABEL".*; do
  if [[ -e "$left" ]]; then
    echo "Uninstalling left $left"
    code=1
  fi
done
if dscl . -read /Groups/_chori >/dev/null 2>&1 || [[ -n "$(sudo pfctl -q -a com.apple/000.dev.choriconnect -s rules 2>/dev/null)" ]]; then
  echo "Uninstalling left the group or the firewall rules"
  code=1
fi
exit "$code"
