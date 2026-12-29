package realcard

import (
	"net"
	"net/netip"
	"testing"
)

func TestReadsTheRoutesOfThisMac(t *testing.T) {
	all, err := readRoutes()
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := best(all, netip.MustParseAddr("127.0.0.1"), 0); !ok || r.index != loopbackIndex {
		t.Errorf("127.0.0.1 leads to %+v, %v", r, ok)
	}
	out := Index(netip.MustParseAddr("1.1.1.1"))
	if out == 0 {
		t.Skip("this Mac is offline")
	}
	card, err := net.InterfaceByIndex(int(out))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("1.1.1.1 leads to %s", card.Name)
	Enter(uint64(out))
	defer Leave()
	if other := Index(netip.MustParseAddr("1.1.1.1")); other == out {
		t.Errorf("%s was chosen although it is chori's card", card.Name)
	}
}
