package winvpn

import (
	"encoding/binary"
	"net/netip"
	"testing"
)

func buildTestIPv4(srcIP, dstIP [4]byte, proto uint8, srcPort, dstPort uint16, payloadLen int) []byte {
	ip := make([]byte, 20+8+payloadLen)
	ip[0] = 0x45
	binary.BigEndian.PutUint16(ip[2:4], uint16(len(ip)))
	ip[8] = 64
	ip[9] = proto
	copy(ip[12:16], srcIP[:])
	copy(ip[16:20], dstIP[:])
	binary.BigEndian.PutUint16(ip[20:22], srcPort)
	binary.BigEndian.PutUint16(ip[22:24], dstPort)
	return ip
}

func TestForInternet(t *testing.T) {
	v4 := func(dst string) []byte {
		return buildTestIPv4([4]byte{198, 18, 253, 1}, netip.MustParseAddr(dst).As4(), ProtoUDP, 5000, 443, 0)
	}
	v6 := func(dst string) []byte {
		ip := make([]byte, 40)
		ip[0] = 0x60
		to := netip.MustParseAddr(dst).As16()
		copy(ip[24:40], to[:])
		return ip
	}
	for name, c := range map[string]struct {
		packet []byte
		want   bool
	}{
		"internet":       {v4("1.1.1.1"), true},
		"card DNS":       {v4(cardDNS.String()), true},
		"another subnet": {v4("10.9.8.7"), true},
		"broadcast":      {v4("255.255.255.255"), false},
		"card broadcast": {v4("198.18.253.3"), false},
		"mDNS":           {v4("224.0.0.251"), false},
		"IPv6":           {v6("2606:4700::1111"), true},
		"neighbors":      {v6("ff02::16"), false},
		"link-local":     {v6("fe80::1"), false},
		"cut short":      {v4("1.1.1.1")[:19], false},
		"empty":          {nil, false},
		"not IP":         {make([]byte, 60), false},
	} {
		if got := forInternet(c.packet); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}
