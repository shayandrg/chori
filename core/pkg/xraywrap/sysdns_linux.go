//go:build linux && !android

package xraywrap

import (
	"os"

	"github.com/choriconnect/chori-core/pkg/model"
)

// systemDirectDNS uses the OS resolver, except in VPN mode: the TUN setup
// points the system's DNS at the tunnel, so the upstream servers are read
// instead. systemd-resolved keeps them in its own resolv.conf; the one in /etc
// then only names its 127.0.0.53 stub.
func systemDirectDNS(mode model.TunnelMode) []string {
	if mode != model.ModeTun {
		return []string{"localhost"}
	}
	for _, path := range []string{"/run/systemd/resolve/resolv.conf", "/etc/resolv.conf"} {
		if data, err := os.ReadFile(path); err == nil {
			if servers := parseResolvConfServers(data); len(servers) > 0 {
				return servers
			}
		}
	}
	return nil
}
