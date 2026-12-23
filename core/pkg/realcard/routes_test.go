package realcard

import (
	"net/netip"
	"testing"
)

func TestBestNeverPicksTheCard(t *testing.T) {
	const card, ethernet, wifi, wsl = 1, 2, 3, 4
	at := func(luid uint64, prefix string, metric uint32) route {
		return route{luid: luid, index: uint32(luid) * 10, prefix: netip.MustParsePrefix(prefix), metric: metric}
	}
	routes := []route{
		at(card, "0.0.0.0/1", 0), at(card, "128.0.0.0/1", 0), at(card, "::/1", 0), at(card, "8000::/1", 0),
		at(wifi, "0.0.0.0/0", 50), at(ethernet, "0.0.0.0/0", 20),
		at(ethernet, "192.168.1.0/24", 266), at(wsl, "172.20.0.0/20", 271),
	}
	for dst, want := range map[string]uint64{
		"1.1.1.1":        ethernet,
		"203.0.113.9":    ethernet,
		"192.168.1.1":    ethernet,
		"172.20.1.1":     wsl,
		"::ffff:1.1.1.1": ethernet,
		"2606:4700::1":   0, // no IPv6 on this PC
	} {
		got, ok := best(routes, netip.MustParseAddr(dst), card)
		if ok != (want != 0) || got.luid != want {
			t.Errorf("%s: got %+v %v, want card %d", dst, got, ok, want)
		}
	}
}
