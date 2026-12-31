package winvpn

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
)

type fakeApps struct{ err error }

func (f fakeApps) Selected(path string) (bool, error) {
	return strings.Contains(path, "browser"), f.err
}

const (
	pidGone = iota
	pidOwn
	pidBrowser
	pidGame
	pidUnknown
)

func fakePrograms(pid uint32) programs {
	return programs{
		owner: func(uint8, netip.AddrPort, netip.AddrPort) (uint32, bool) { return pid, pid != pidUnknown },
		own:   func(pid uint32) bool { return pid == pidOwn },
		path: func(pid uint32) string {
			return map[uint32]string{pidBrowser: `C:\browser.exe`, pidGame: `C:\game.exe`}[pid]
		},
	}
}

var testFrom = netip.MustParseAddrPort("198.18.253.1:5000")

func testUDP(port xnet.Port) *udpConn {
	return &udpConn{
		handler: newUDPConnHandler(nil, nil, nil),
		egress:  make(chan []byte, 64),
		done:    make(chan struct{}),
		src:     xnet.UDPDestination(xnet.ParseAddress("198.18.253.1"), 5000),
		dst:     xnet.UDPDestination(xnet.ParseAddress("1.1.1.1"), port),
	}
}

func TestJudge(t *testing.T) {
	any, selected, direct := flow{verdict: tunnel, tag: TagAny}, flow{verdict: tunnel, tag: TagSelected}, flow{verdict: relay}
	own, dropped := flow{verdict: relay, own: true}, flow{}
	for _, c := range []struct {
		name string
		pid  uint32
		port xnet.Port
		apps Apps
		up   bool
		want flow
	}{
		{"whole PC", pidGame, 443, nil, true, any},
		{"whole PC, no tunnel", pidGame, 443, nil, false, dropped},
		{"whole PC, no tunnel, DNS", pidGame, 53, nil, false, dropped},
		{"whole PC, chori", pidOwn, 443, nil, true, own},
		{"whole PC, no tunnel, chori", pidOwn, 443, nil, false, own},
		{"chori", pidOwn, 443, fakeApps{}, true, own},
		{"selected", pidBrowser, 443, fakeApps{}, true, selected},
		{"selected, no tunnel", pidBrowser, 443, fakeApps{}, false, dropped},
		{"selected, no tunnel, DNS", pidBrowser, 53, fakeApps{}, false, dropped},
		{"selected, no firewall rule", pidBrowser, 443, fakeApps{errors.New("no rule")}, true, dropped},
		{"other", pidGame, 443, fakeApps{}, true, any},
		{"other, DNS", pidGame, 53, fakeApps{}, true, flow{verdict: tunnel, tag: TagAny, names: true}},
		{"selected, DNS", pidBrowser, 53, fakeApps{}, true, any},
		{"whole PC, DNS", pidGame, 53, nil, true, any},
		{"other, no tunnel", pidGame, 443, fakeApps{}, false, direct},
		{"other, no tunnel, DNS", pidGame, 53, fakeApps{}, false, direct},
		{"process is gone", pidGone, 443, fakeApps{}, true, dropped},
		{"process is gone, DNS", pidGone, 53, fakeApps{}, true, any},
		{"process is gone, no tunnel", pidGone, 443, fakeApps{}, false, dropped},
	} {
		if got := fakePrograms(c.pid).judge(context.Background(), testUDP(c.port), testFrom, xnet.UDPDestination(xnet.ParseAddress("1.1.1.1"), c.port), c.apps, c.up); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestOnePacketFromAClosedSocketGoesNowhere(t *testing.T) {
	conn := testUDP(443)
	conn.egress <- []byte("secret")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if got := fakePrograms(pidUnknown).judge(ctx, conn, testFrom, conn.dst, fakeApps{}, true); got.verdict != drop {
		t.Fatalf("got %+v", got)
	}
}

type tcpConn struct {
	net.Conn
	from net.Addr
}

func (c tcpConn) RemoteAddr() net.Addr { return c.from }

// What was sent over a connection before its reset can still be read here.
func TestAResetConnectionIsNoVirtualMachine(t *testing.T) {
	dst := xnet.TCPDestination(xnet.ParseAddress("1.1.1.1"), 443)
	for name, c := range map[string]struct {
		conn tcpConn
		want flow
	}{
		"open":  {tcpConn{from: net.TCPAddrFromAddrPort(testFrom)}, flow{verdict: relay}},
		"reset": {tcpConn{}, flow{verdict: drop}},
	} {
		if got := fakePrograms(pidUnknown).judge(context.Background(), c.conn, testFrom, dst, fakeApps{}, false); got != c.want {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}

func TestVirtualMachinesKeepTheirNetwork(t *testing.T) {
	conn := testUDP(443)
	go func() {
		conn.egress <- []byte("first")
		time.Sleep(2 * forwardedAfter)
		conn.egress <- []byte("second")
	}()
	if got := fakePrograms(pidUnknown).judge(context.Background(), conn, testFrom, conn.dst, fakeApps{}, true); got != (flow{verdict: tunnel, tag: TagAny}) {
		t.Fatalf("got %+v", got)
	}
	buf := make([]byte, 16)
	if n, err := conn.Read(buf); err != nil || string(buf[:n]) != "second" {
		t.Fatalf("got %q %v", buf[:n], err)
	}
}

func TestALateOwnerIsStillFound(t *testing.T) {
	conn := testUDP(443)
	conn.egress <- []byte("hello")
	var asked atomic.Int32
	p := fakePrograms(pidBrowser)
	p.owner = func(uint8, netip.AddrPort, netip.AddrPort) (uint32, bool) { return pidBrowser, asked.Add(1) > 1 }
	if got := p.judge(context.Background(), conn, testFrom, conn.dst, fakeApps{}, true); got.tag != TagSelected {
		t.Fatalf("got %+v", got)
	}
	buf := make([]byte, 16)
	if n, _ := conn.Read(buf); string(buf[:n]) != "hello" {
		t.Fatalf("the first packet was lost, got %q", buf[:n])
	}
}

func TestResetKeepsOwnConnections(t *testing.T) {
	h := newUDPConnHandler(func(net.Conn, xnet.Destination) {}, nil, nil)
	src := xnet.UDPDestination(xnet.ParseAddress("198.18.253.1"), 5000)
	helper, app := xnet.UDPDestination(xnet.ParseAddress("1.1.1.1"), 443), xnet.UDPDestination(xnet.ParseAddress("8.8.8.8"), 443)
	h.HandlePacket(src, helper, []byte{1})
	h.HandlePacket(src, app, []byte{1})
	h.conns[udpFlowKey{src, helper}].own.Store(true)
	h.reset(nil)
	if len(h.conns) != 1 || h.conns[udpFlowKey{src, helper}] == nil {
		t.Fatalf("left: %v", h.conns)
	}
}

func TestRelayCarriesBothWays(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 5)
		_, _ = c.Read(buf)
		_, _ = c.Write(append([]byte("got "), buf...))
	}()
	app, card := net.Pipe()
	defer app.Close()
	go relayDirect(context.Background(), card, netip.MustParseAddrPort(l.Addr().String()), xnet.Network_TCP)
	_ = app.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = app.Write([]byte("hello"))
	buf := make([]byte, 16)
	if n, err := app.Read(buf); string(buf[:n]) != "got hello" {
		t.Fatalf("got %q %v", buf[:n], err)
	}
}

func TestRelayCarriesDatagrams(t *testing.T) {
	server, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		buf := make([]byte, 16)
		n, from, err := server.ReadFrom(buf)
		if err == nil {
			_, _ = server.WriteTo(append([]byte("got "), buf[:n]...), from)
		}
	}()
	answers := make(chan string, 1)
	conn := testUDP(443)
	conn.handler = newUDPConnHandler(nil, func(data []byte, _, _ xnet.Destination) error {
		answers <- string(data)
		return nil
	}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go relayDirect(ctx, conn, netip.MustParseAddrPort(server.LocalAddr().String()), xnet.Network_UDP)
	conn.egress <- []byte("hello")
	select {
	case got := <-answers:
		if got != "got hello" {
			t.Fatalf("got %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no answer")
	}
}

// A helper such as WARP connects before the card takes the routes. Its open
// connection has to go on from the same address, or the network may drop it.
func TestHelperConnectionKeepsItsPort(t *testing.T) {
	server, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	helper, err := net.ListenPacket("udp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer helper.Close()
	port := helper.LocalAddr().(*net.UDPAddr).Port
	buf := make([]byte, 64)
	from := func(want string) net.Addr {
		t.Helper()
		_ = server.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, addr, err := server.ReadFrom(buf)
		if err != nil || string(buf[:n]) != want || addr.(*net.UDPAddr).Port != port {
			t.Fatalf("got %q from %v, %v", buf[:n], addr, err)
		}
		return addr
	}
	_, _ = helper.WriteTo([]byte("A before"), server.LocalAddr())
	from("A before")

	answers := make(chan string, 1)
	conn := testUDP(443)
	conn.src.Port = xnet.Port(port)
	conn.own.Store(true)
	conn.handler = newUDPConnHandler(nil, func(data []byte, _, _ xnet.Destination) error {
		answers <- string(data)
		return nil
	}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		relayDirect(ctx, conn, netip.MustParseAddrPort(server.LocalAddr().String()), xnet.Network_UDP)
	}()
	conn.egress <- []byte("A with the VPN")
	_, _ = server.WriteTo([]byte("answer"), from("A with the VPN"))
	select {
	case got := <-answers:
		if got != "answer" {
			t.Fatalf("got %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the answer did not come back over the card")
	}

	// Without the card the helper's own socket gets the answers again.
	cancel()
	<-ended
	_, _ = helper.WriteTo([]byte("A after"), server.LocalAddr())
	_, _ = server.WriteTo([]byte("direct"), from("A after"))
	_ = helper.SetReadDeadline(time.Now().Add(3 * time.Second))
	if n, _, err := helper.ReadFrom(buf); err != nil || string(buf[:n]) != "direct" {
		t.Fatalf("got %q, %v", buf[:n], err)
	}
}

func TestMovedHelperConnectionsStartWithSTUN(t *testing.T) {
	for _, c := range []struct {
		name  string
		first byte
		own   bool
		want  int
	}{
		{"helper, connection under way", 0x41, true, 2},
		{"helper, new connection", 0xc3, true, 0},
		{"helper, its own STUN request", 0x00, true, 0},
		{"another program", 0x41, false, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			server, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			// Its port on this address is taken, so the connection has to move.
			taken, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer taken.Close()
			conn := testUDP(443)
			conn.src.Port = xnet.Port(taken.LocalAddr().(*net.UDPAddr).Port)
			conn.own.Store(c.own)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go relayDirect(ctx, conn, netip.MustParseAddrPort(server.LocalAddr().String()), xnet.Network_UDP)
			conn.egress <- []byte{c.first, 1}
			conn.egress <- []byte{c.first, 2}

			_ = server.SetReadDeadline(time.Now().Add(3 * time.Second))
			buf := make([]byte, 64)
			for i := range c.want + 2 {
				n, _, err := server.ReadFrom(buf)
				if err != nil {
					t.Fatal(err)
				}
				if i < c.want {
					if n != 20 || string(buf[:8]) != "\x00\x01\x00\x00\x21\x12\xa4\x42" {
						t.Fatalf("packet %d is not a STUN request: %x", i, buf[:n])
					}
				} else if n != 2 || buf[0] != c.first || int(buf[1]) != i-c.want+1 {
					t.Fatalf("packet %d: got %x", i, buf[:n])
				}
			}
		})
	}
}
