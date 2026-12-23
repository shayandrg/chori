package realcard

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"
)

// No interface has this LUID, so the test changes nothing on the PC.
const fakeCard = 0xfffffffffffffff

func TestLoopbackWorksWhileTheCardIsUp(t *testing.T) {
	Enter(fakeCard)
	defer Leave()

	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	conn, err := (&net.Dialer{Control: Control, Timeout: 2 * time.Second}).Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()

	server, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	pc, err := ListenUDP(context.Background(), netip.MustParseAddr("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := pc.WriteTo([]byte("hi"), server.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	_ = server.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, _, err := server.ReadFrom(make([]byte, 8)); n != 2 {
		t.Fatalf("got %d bytes, %v", n, err)
	}
}

func TestOwnAddressIsReachableWhileTheCardIsUp(t *testing.T) {
	Enter(fakeCard)
	defer Leave()
	all, err := currentRoutes()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 {
		t.Fatal("Windows lists no routes")
	}
	l, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		ip, ok := a.(*net.IPNet)
		if !ok || ip.IP.To4() == nil || ip.IP.IsLinkLocalUnicast() {
			continue
		}
		target := (&net.TCPAddr{IP: ip.IP, Port: l.Addr().(*net.TCPAddr).Port}).String()
		conn, err := (&net.Dialer{Control: Control, Timeout: 2 * time.Second}).Dial("tcp4", target)
		if err != nil {
			t.Errorf("%s: %v", target, err)
			continue
		}
		conn.Close()
	}
}
