package tun

import (
	"slices"
	"testing"

	"golang.org/x/sys/windows"
)

func TestOverlay(t *testing.T) {
	const ethernet = windows.IF_TYPE_ETHERNET_CSMACD
	for _, c := range []struct {
		systemInterface
		want bool
	}{
		{systemInterface{name: "Ethernet", kind: ethernet, hardware: true, gateway: true}, false},
		{systemInterface{name: "Wi-Fi", kind: windows.IF_TYPE_IEEE80211, hardware: true}, false},
		{systemInterface{name: "OpenVPN", kind: ethernet, hardware: true}, false},                     // a renamed network card
		{systemInterface{name: "Bluetooth Network Connection", kind: ethernet, gateway: true}, false}, // a tethered phone
		{systemInterface{name: "vEthernet (External Switch)", kind: ethernet, gateway: true}, false},  // Hyper-V owns the card
		{systemInterface{name: "ADSL", kind: windows.IF_TYPE_PPP, gateway: true}, false},              // PPPoE
		{systemInterface{name: "vEthernet (WSL)", kind: ethernet}, true},                              // leads to this PC
		{systemInterface{name: "Tailscale", kind: 53}, true},                                          // leads to a program
		{systemInterface{name: "OpenVPN TAP-Windows6", kind: ethernet, gateway: true}, true},          // the same
		{systemInterface{name: "Teredo Tunneling Pseudo-Interface", kind: windows.IF_TYPE_TUNNEL}, true},
	} {
		if got := c.overlay(); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestOverlaysLeaveOutTheCard(t *testing.T) {
	interfaces, err := systemInterfaces()
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(interfaces, func(i systemInterface) bool { return i.kind == windows.IF_TYPE_SOFTWARE_LOOPBACK })
	if at < 0 {
		t.Fatalf("no loopback in %+v", interfaces)
	}
	loopback := interfaces[at].luid
	for _, c := range []struct {
		card uint64
		want bool
	}{{0, true}, {loopback, false}} {
		luids, err := overlays(c.card)
		if err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(luids, loopback); got != c.want {
			t.Errorf("card %d: loopback listed = %v", c.card, got)
		}
	}
}
