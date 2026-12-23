package winvpn

import "net/netip"

const (
	ProtoICMPv4 uint8 = 1
	ProtoTCP    uint8 = 6
	ProtoUDP    uint8 = 17
)

var broadcastIPv4 = netip.MustParseAddr("255.255.255.255")

// forInternet leaves out what Windows sends on every card, such as neighbor
// discovery and name broadcasts.
func forInternet(l3 []byte) bool {
	var dst netip.Addr
	switch {
	case len(l3) >= 20 && l3[0]>>4 == 4:
		dst = netip.AddrFrom4([4]byte(l3[16:20]))
	case len(l3) >= 40 && l3[0]>>4 == 6:
		dst = netip.AddrFrom16([16]byte(l3[24:40]))
	default:
		return false
	}
	return !dst.IsMulticast() && !dst.IsUnspecified() && !dst.IsLinkLocalUnicast() &&
		!dst.IsLoopback() && dst != broadcastIPv4 && dst != cardBroadcast
}
