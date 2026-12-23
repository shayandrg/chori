package engine

import (
	"net"
	"strings"
	"testing"
)

func TestPrivateIPv4(t *testing.T) {
	var addrs []net.Addr
	for _, cidr := range []string{"fe80::1/64", "169.254.3.4/16", "192.168.1.20/24", "10.0.0.5/8"} {
		ip, network, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		addrs = append(addrs, &net.IPNet{IP: ip, Mask: network.Mask})
	}
	if got := privateIPv4(addrs); got != "192.168.1.20" {
		t.Fatalf("got %q", got)
	}
	if got := privateIPv4(addrs[:2]); got != "" {
		t.Fatalf("got %q without a local network", got)
	}
}

func TestDefaultInterface(t *testing.T) {
	const table = `Iface	Destination	Gateway	Flags	RefCnt	Use	Metric	Mask	MTU	Window	IRTT
wlan0	00000000	0101A8C0	0003	0	0	600	00000000	0	0	0
eth0	00000000	0101A8C0	0003	0	0	100	00000000	0	0	0
docker0	000011AC	00000000	0001	0	0	0	0000FFFF	0	0	0
`
	if got := defaultInterface(strings.NewReader(table)); got != "eth0" {
		t.Fatalf("got %q", got)
	}
	if got := defaultInterface(strings.NewReader("")); got != "" {
		t.Fatalf("got %q", got)
	}
}
