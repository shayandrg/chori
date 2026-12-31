# Tor route (Windows, Linux and Android)

On Windows, run `./scripts/prepare_tor_windows.ps1` once before the build with
7-Zip on PATH. An offline build can pass `-Installer <path>` for the pinned
Tor Browser portable installer and `-SevenZip <path-to-7z.exe>`. The script
checks the SHA-256 digest and extracts the Tor client, the `lyrebird` bridge
client, Tor Browser's bridge list, local GeoIP files and notices into
`core/build/tor`. Windows release CI includes this runtime automatically.

On Linux and Android, the build scripts run `core/cmd/fetch-tor`, which checks
and unpacks the same version of the Tor Project's own bundle. A copy stays in
`core/build/tor-linux` or `core/build/tor-android` for offline builds.

## Scanning and connecting

**Routes > Tor > Rescan** measures every method and shows the fastest. It never
connects, disconnects or changes the route in use. Select the result to use it.

**Connect** with Tor selected scans only when there is no saved result, then
connects to the fastest method. Later connections start the saved method
without a scan, including after a restart. Clearing the result, or a scan in
which nothing worked, makes the next Connect scan again. Stopping a scan keeps
the earlier result.

Use **Settings > Advanced > Max Tor scans** to set 1 to 20 speed tests
(default 10). Every method that starts gets at least one test.

## Methods

| Method | Bridges |
| --- | --- |
| Direct | None |
| obfs4 | Tor Browser's list in `pt_config.json` |
| WebTunnel | Requested from Tor's bridge service through a CDN front, kept for 24 hours |
| Snowflake | Tor Browser's list in `pt_config.json` |

Each method runs its own Tor process with its own guards and state in
`%APPDATA%\Chori\tor*`, on Linux in `~/.config/chori-connect/tor*` and the VPN
service's own folder. Only Tor's public relay list is copied between them.

## How a scan works

Chori measures direct internet speed outside the tunnel, then starts all four
methods in parallel. Snowflake starts when another method has a relay list to
copy, or after 30 seconds. Direct Tor gets 65 seconds to start, bridges 100.
Methods that fail to start are skipped.

Speed tests then run one at a time, taking turns between methods, each on new
circuits through the selected exit server. The scan ends early when the best
speed matches the direct measurement and every method had a turn. The
direct test and each attempt sample up to about 10 MiB.

Connecting without a scan checks the exit server first and tries up to four
sets of circuits. The core log names each method's speed or failure.

The ordered relay IPs and flags describe the tested circuit at scan time. Chori
reads Tor's authenticated local control socket and country database. No relay
IPs are sent to an external location service. The circuit icon checks live
streams first and marks linked paths separately. If that route is not in use it
shows the scan snapshot. Tor can replace circuits at any time.

On Linux, Tor and its bridges connect through a password-protected SOCKS relay
inside the core. Neither can mark its own traffic as Chori's, so without the
relay the VPN would block it or send it into its own tunnel. The relay carries
UDP for Snowflake and looks up names outside the VPN.

There is no fallback to a direct exit on failure. Your routing rules still
apply, including direct exceptions. Use Global Proxy for all proxied
destinations. This route does not anonymize the entire device.

## Live tests

These need the internet and are skipped by default. From `core`:

- `CHORI_TEST_TOR=<path to tor or tor.exe> CHORI_LIVE_BRIDGES=1 go test ./pkg/torclient -run Live -v`
- `CHORI_TEST_EXIT=<exit link>` runs `TestLiveTorScanThenConnect` in
  `pkg/engine`. Build it with `go test -c` next to a copy of the `tor` folder.
