package ipcountry

import (
	_ "embed"
	"net/netip"
	"strings"
	"sync"
)

// colos.txt has a line per country: its two letters, then the airport codes of
// Cloudflare's datacenters there.
//
//go:embed colos.txt
var colos string

var coloCountries = sync.OnceValue(func() map[string]string {
	countries := map[string]string{}
	for line := range strings.Lines(colos) {
		codes := strings.Fields(line)
		for _, code := range codes[1:] {
			countries[code] = codes[0]
		}
	}
	return countries
})

// OfColo returns the two letters of the country that Cloudflare's datacenter
// with this airport code is in, or nothing for an unknown code.
func OfColo(code string) string { return coloCountries()[code] }

// From https://www.cloudflare.com/ips-v4 and ips-v6
var cloudflareNets = []netip.Prefix{
	netip.MustParsePrefix("103.21.244.0/22"),
	netip.MustParsePrefix("103.22.200.0/22"),
	netip.MustParsePrefix("103.31.4.0/22"),
	netip.MustParsePrefix("104.16.0.0/13"),
	netip.MustParsePrefix("104.24.0.0/14"),
	netip.MustParsePrefix("108.162.192.0/18"),
	netip.MustParsePrefix("131.0.72.0/22"),
	netip.MustParsePrefix("141.101.64.0/18"),
	netip.MustParsePrefix("162.158.0.0/15"),
	netip.MustParsePrefix("172.64.0.0/13"),
	netip.MustParsePrefix("173.245.48.0/20"),
	netip.MustParsePrefix("188.114.96.0/20"),
	netip.MustParsePrefix("190.93.240.0/20"),
	netip.MustParsePrefix("197.234.240.0/22"),
	netip.MustParsePrefix("198.41.128.0/17"),
	netip.MustParsePrefix("2400:cb00::/32"),
	netip.MustParsePrefix("2405:8100::/32"),
	netip.MustParsePrefix("2405:b500::/32"),
	netip.MustParsePrefix("2606:4700::/32"),
	netip.MustParsePrefix("2803:f800::/32"),
	netip.MustParsePrefix("2a06:98c0::/29"),
	netip.MustParsePrefix("2c0f:f248::/32"),
}

// IsCloudflare says whether ip is an address of Cloudflare's network.
func IsCloudflare(ip string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	for _, net := range cloudflareNets {
		if net.Contains(addr.Unmap()) {
			return true
		}
	}
	return false
}
