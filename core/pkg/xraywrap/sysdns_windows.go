package xraywrap

import (
	"net"
	"sort"
	"strings"
	"unsafe"

	"github.com/choriconnect/chori-core/pkg/model"
	"golang.org/x/sys/windows"
)

// windowsSystemDNSServers returns the DNS servers Windows has configured on the
// physical adapter that carries the default route, so they can be queried
// directly while the VPN capture is up. The capture also grabs the DNS Client
// service's own queries, which is why the OS resolver itself cannot be used then.
func windowsSystemDNSServers() []string {
	var bestIdx uint32
	_ = windows.GetBestInterfaceEx(&windows.SockaddrInet4{Addr: [4]byte{1, 1, 1, 1}}, &bestIdx)

	size := uint32(15 * 1024)
	var buf []byte
	for range 3 {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0,
			(*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return nil
		}
		buf = nil
	}
	if buf == nil {
		return nil
	}

	var candidates []*windows.IpAdapterAddresses
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		if a.OperStatus != windows.IfOperStatusUp || a.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK ||
			a.FirstGatewayAddress == nil || a.FirstDnsServerAddress == nil {
			continue
		}
		name := strings.ToLower(windows.UTF16PtrToString(a.Description) + " " + windows.UTF16PtrToString(a.FriendlyName))
		if strings.Contains(name, "wintun") || strings.Contains(name, "chori") {
			continue
		}
		candidates = append(candidates, a)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if (candidates[i].IfIndex == bestIdx) != (candidates[j].IfIndex == bestIdx) {
			return candidates[i].IfIndex == bestIdx
		}
		return candidates[i].Ipv4Metric < candidates[j].Ipv4Metric
	})

	for _, a := range candidates {
		var v4, v6 []string
		for d := a.FirstDnsServerAddress; d != nil; d = d.Next {
			ip := d.Address.IP()
			if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
				continue
			}
			if ip.To4() != nil {
				v4 = append(v4, ip.String())
			} else if ip.IsGlobalUnicast() && !isSiteLocalV6(ip) {
				v6 = append(v6, ip.String())
			}
		}
		if len(v4) > 0 {
			return v4
		}
		if len(v6) > 0 {
			return v6
		}
	}
	return nil
}

// isSiteLocalV6 reports the deprecated fec0::/10 range Windows fills in as a
// placeholder when no IPv6 DNS server is configured.
func isSiteLocalV6(ip net.IP) bool {
	return len(ip) == net.IPv6len && ip[0] == 0xfe && ip[1]&0xc0 == 0xc0
}

// systemDirectDNS uses the OS resolver, except in VPN mode, where the capture
// would send its queries back into the tunnel.
func systemDirectDNS(mode model.TunnelMode) []string {
	if mode != model.ModeTun {
		return []string{"localhost"}
	}
	return windowsSystemDNSServers()
}
