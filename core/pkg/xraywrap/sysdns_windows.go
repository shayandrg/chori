package xraywrap

import (
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/realcard"
)

// systemDirectDNS uses the OS resolver, except in VPN mode, where its queries
// would go back into the tunnel.
func systemDirectDNS(mode model.TunnelMode) []string {
	if mode != model.ModeTun {
		return []string{"localhost"}
	}
	return realcard.NameServers()
}
