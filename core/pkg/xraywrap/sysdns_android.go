//go:build android

package xraywrap

import "github.com/choriconnect/chori-core/pkg/model"

// systemDirectDNS uses the OS resolver in every mode: the VPN service excludes
// the app itself, so Android resolves its lookups on the real network.
func systemDirectDNS(model.TunnelMode) []string {
	return []string{"localhost"}
}
