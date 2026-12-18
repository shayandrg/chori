//go:build !windows && !linux

package xraywrap

import "github.com/choriconnect/chori-core/pkg/model"

// systemDirectDNS uses the OS resolver outside VPN mode. These platforms have
// no VPN mode here, so a VPN lookup falls back to the tunnel DNS.
func systemDirectDNS(mode model.TunnelMode) []string {
	if mode != model.ModeTun {
		return []string{"localhost"}
	}
	return nil
}
