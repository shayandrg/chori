package winvpn

import (
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
)

func TestOwnerOfFindsThisProcess(t *testing.T) {
	addr := func(a net.Addr) netip.AddrPort {
		ap := netip.MustParseAddrPort(a.String())
		return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	}
	check := func(name string, proto uint8, src, dst netip.AddrPort) {
		t.Helper()
		pid, ok := ownerOf(proto, src, dst)
		if !ok || pid != uint32(os.Getpid()) {
			t.Errorf("%s: got %d %v, want %d", name, pid, ok, os.Getpid())
		}
	}
	for _, family := range []struct{ name, listen string }{{"4", "127.0.0.1:0"}, {"6", "[::1]:0"}} {
		l, err := net.Listen("tcp"+family.name, family.listen)
		if err != nil {
			t.Logf("no IPv%s here: %v", family.name, err)
			continue
		}
		defer l.Close()
		conn, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		check("tcp"+family.name, ProtoTCP, addr(conn.LocalAddr()), addr(conn.RemoteAddr()))
		pc, err := net.ListenPacket("udp"+family.name, family.listen)
		if err != nil {
			t.Fatal(err)
		}
		defer pc.Close()
		check("udp"+family.name, ProtoUDP, addr(pc.LocalAddr()), netip.AddrPort{})
	}

	// Go listens on both families here, and Windows lists that under IPv6 only.
	both, err := net.ListenPacket("udp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer both.Close()
	port := addr(both.LocalAddr()).Port()
	check("udp on both families", ProtoUDP, netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), port), netip.AddrPort{})

	if pid, ok := ownerOf(ProtoUDP, netip.MustParseAddrPort("127.0.0.1:1"), netip.AddrPort{}); ok {
		t.Errorf("port 1 belongs to %d", pid)
	}
	self, _ := os.Executable()
	if got := programPath(uint32(os.Getpid())); !strings.EqualFold(got, self) {
		t.Errorf("programPath = %q, want %q", got, self)
	}
}

func TestAnUnreadableTableIsNotAVirtualMachine(t *testing.T) {
	broken := tcp4
	broken.class = 99
	if _, err := broken.read(); err == nil {
		t.Fatal("Windows knows this table")
	}
	src := netip.MustParseAddrPort("127.0.0.1:1")
	if pid, known := ownerIn([]socketTable{broken}, src, src); pid != 0 || !known {
		t.Errorf("got %d %v", pid, known)
	}
}
