#!/bin/sh
# Stage units for the Debian package, or install a standalone bundle once.
set -eu
name=chori-tunnel
core=/opt/chori/chori-core
case "${1:-}" in
  --package)
    units="${2:?missing Debian staging directory}/usr/lib/systemd/system"
    ;;
  --dev|--standalone)
    [ "$1" != --dev ] || name=chori-dev-tunnel
    units=/etc/systemd/system
    core=/usr/local/lib/$name/chori-core
    src=$(dirname "$(readlink -f "$0")")/chori-core
    install -d -m 0755 "/usr/local/lib/$name"
    install -o root -g root -m 0755 "$src" "$core.new"
    mv -f "$core.new" "$core"
    ;;
  *) echo "Usage: sudo $0 --dev|--standalone" >&2; exit 2 ;;
esac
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
StandardInput=socket
StandardOutput=socket
StandardError=journal
DynamicUser=yes
User=$name
StateDirectory=$name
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
  systemctl daemon-reload
  systemctl enable --now "$name.socket"
fi
