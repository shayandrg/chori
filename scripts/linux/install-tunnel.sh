#!/bin/sh
# Stage units for the Debian package, or install a standalone bundle once.
set -eu
name=chori-tunnel
core=/opt/chori/chori-core
case "${1:-}" in
  --package)
    rules="$2/usr/share/polkit-1/rules.d"
    pkla="$2/var/lib/polkit-1/localauthority/10-vendor.d"
    units="${2:?missing Debian staging directory}/usr/lib/systemd/system"
    ;;
  --dev|--standalone)
    [ "$1" != --dev ] || name=chori-dev-tunnel
    rules=/etc/polkit-1/rules.d
    pkla=/etc/polkit-1/localauthority/50-local.d
    units=/etc/systemd/system
    core=/usr/local/lib/$name/chori-core
    src=$(dirname "$(readlink -f "$0")")/chori-core
    install -d -m 0755 "/usr/local/lib/$name"
    install -o root -g root -m 0755 "$src" "$core.new"
    mv -f "$core.new" "$core"
    # These routes run from the service in VPN mode, so their programs go along.
    for helper in aether/aether psiphon/psiphon-tunnel-core tor/tor tor/lyrebird tor/libcrypto.so.3 \
      tor/libssl.so.3 tor/libevent-2.1.so.7 tor/pt_config.json tor/geoip tor/geoip6; do
      install -d -m 0755 "/usr/local/lib/$name/$(dirname "$helper")"
      install -o root -g root -m 0755 "$(dirname "$src")/$helper" "/usr/local/lib/$name/$helper.new"
      mv -f "/usr/local/lib/$name/$helper.new" "/usr/local/lib/$name/$helper"
    done
    ;;
  *) echo "Usage: sudo $0 --dev|--standalone" >&2; exit 2 ;;
esac
table=chori_dns
[ "$name" != chori-dev-tunnel ] || table=chori_dev_dns
mkdir -p "$rules" "$pkla"
# Only the dedicated service account can manage resolved link settings.
cat > "$rules/49-$name.rules" <<RULE
polkit.addRule(function(action, subject) {
    if (subject.user === "$name" &&
        (action.id === "org.freedesktop.resolve1.set-dns-servers" ||
         action.id === "org.freedesktop.resolve1.set-domains" ||
         action.id === "org.freedesktop.resolve1.revert")) {
        return polkit.Result.YES;
    }
});
RULE
# polkit before 0.106, as in Ubuntu 22.04, ignores the rules file above.
cat > "$pkla/49-$name.pkla" <<PKLA
[chori VPN DNS]
Identity=unix-user:$name
Action=org.freedesktop.resolve1.set-dns-servers;org.freedesktop.resolve1.set-domains;org.freedesktop.resolve1.revert
ResultAny=yes
ResultInactive=yes
ResultActive=yes
PKLA
install -d -m 0755 "$units"
cat > "$units/$name.socket" <<UNIT
[Unit]
Description=chori VPN control socket

[Socket]
ListenStream=/run/$name.sock
SocketUser=root
SocketGroup=sudo
SocketMode=0660
Accept=yes
MaxConnections=1
RemoveOnStop=yes

[Install]
WantedBy=sockets.target
UNIT

cat > "$units/$name@.service" <<UNIT
[Unit]
Description=chori VPN session
PartOf=$name.socket

[Service]
ExecStart=$core --addr 127.0.0.1:0 --watch-stdin
Environment=CHORI_DNS_TABLE=$table
StandardInput=socket
StandardOutput=socket
StandardError=journal
User=$name
StateDirectory=$name
StateDirectoryMode=0700
Environment=XDG_CONFIG_HOME=/var/lib/$name
Environment=HOME=/var/lib/$name
AmbientCapabilities=CAP_NET_ADMIN
CapabilityBoundingSet=CAP_NET_ADMIN
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
TimeoutStopSec=10
UNIT
if [ "$1" != --package ]; then
  # D-Bus must be able to resolve this identity to authorize resolved calls.
  echo "u $name - 'chori VPN' /var/lib/$name /usr/sbin/nologin" | systemd-sysusers -
  systemctl daemon-reload
  systemctl enable --now "$name.socket"
fi
