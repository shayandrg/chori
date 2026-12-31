//go:build linux && !android

package portproc

import (
	"net"
	"net/netip"
	"os"
	"testing"
)

func TestOwnerFindsThisProgram(t *testing.T) {
	self, _ := os.Executable()
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	to := server.Addr().(*net.TCPAddr).AddrPort()

	conn, err := net.Dial("tcp4", to.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	loose, err := net.ListenUDP("udp", nil) // an IPv6 socket that also sends IPv4
	if err != nil {
		t.Fatal(err)
	}
	defer loose.Close()
	port := loose.LocalAddr().(*net.UDPAddr).AddrPort().Port()

	for _, c := range []struct {
		network  string
		from, to netip.AddrPort
		found    bool
	}{
		{"tcp", conn.LocalAddr().(*net.TCPAddr).AddrPort(), to, true},
		{"tcp", conn.LocalAddr().(*net.TCPAddr).AddrPort(), netip.MustParseAddrPort("192.0.2.1:443"), false},
		{"udp", netip.AddrPortFrom(netip.MustParseAddr("172.19.0.1"), port), netip.MustParseAddrPort("192.0.2.1:443"), true},
	} {
		s, found := Owner(c.network, c.from, c.to)
		if found != c.found || found && (s.Path != self || s.UID != os.Getuid()) {
			t.Errorf("%s %v > %v: got %+v, %v", c.network, c.from, c.to, s, found)
		}
	}
	if a, ok := procAddr("0000000000000000FFFF00000100007F:01BB"); !ok || a.String() != "127.0.0.1:443" {
		t.Errorf("IPv4 in an IPv6 socket became %v", a)
	}
}
