package socksrelay

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/net/proxy"
)

func listenLocal(context.Context) (net.PacketConn, error) {
	return net.ListenPacket("udp4", "127.0.0.1:0")
}

func noDial(context.Context, string) (net.Conn, error) { return nil, errors.New("offline") }

// associate asks for a UDP relay and returns the control connection, the reply
// code and the relay's address.
func associate(t *testing.T, s *Server) (net.Conn, byte, *net.UDPAddr) {
	t.Helper()
	c, err := net.Dial("tcp", s.Addr())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	login := append([]byte{5, 1, 2, 1, byte(len(User))}, User...)
	login = append(append(login, byte(len(s.Pass))), s.Pass...)
	_, _ = c.Write(append(login, 5, cmdUDP, 0, 1, 0, 0, 0, 0, 0, 0))
	reply := make([]byte, 14)
	if _, err := io.ReadFull(c, reply); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(reply[:4], []byte{5, 2, 1, 0}) {
		t.Fatalf("login answered %v", reply[:4])
	}
	return c, reply[5], &net.UDPAddr{IP: reply[8:12], Port: int(reply[12])<<8 | int(reply[13])}
}

func TestUDP(t *testing.T) {
	s, err := Start(noDial, listenLocal)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	echo, _ := listenLocal(context.Background())
	defer echo.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := echo.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = echo.WriteTo(buf[:n], from)
		}
	}()

	control, code, addr := associate(t, s)
	if code != 0 {
		t.Fatalf("refused with %d", code)
	}
	client, err := net.DialUDP("udp4", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	head := datagramHeader(echo.LocalAddr().(*net.UDPAddr).AddrPort())
	_, _ = client.Write([]byte("short"))
	_, _ = client.Write(append(head, "ping"...))
	buf := make([]byte, 2048)
	n, err := client.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	if want := append(head, "ping"...); !bytes.Equal(buf[:n], want) {
		t.Fatalf("got %v, want %v", buf[:n], want)
	}

	// Another program on this computer must not use the open relay.
	stranger, err := net.DialUDP("udp4", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer stranger.Close()
	_, _ = stranger.Write(append(head, "steal"...))
	_ = client.SetDeadline(time.Now().Add(300 * time.Millisecond))
	if n, err := client.Read(buf); err == nil {
		t.Fatalf("a stranger's datagram went through: %q", buf[:n])
	}

	_ = control.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		probe, err := net.ListenUDP("udp4", addr)
		if err == nil {
			_ = probe.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the relay stayed open after its client left")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestUDPNeedsAListener(t *testing.T) {
	s, err := Start(noDial, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, code, _ := associate(t, s); code != 7 {
		t.Fatalf("answered %d, want 7", code)
	}
}

func TestCloseEndsConnections(t *testing.T) {
	ours, theirs := net.Pipe()
	defer theirs.Close()
	s, err := Start(func(context.Context, string) (net.Conn, error) { return ours, nil }, listenLocal)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := proxy.SOCKS5("tcp", s.Addr(), &proxy.Auth{User: User, Password: s.Pass}, nil)
	conn, err := d.Dial("tcp", "192.0.2.1:443")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	udp, code, _ := associate(t, s)
	if code != 0 {
		t.Fatalf("refused with %d", code)
	}
	done := make(chan struct{})
	go func() { s.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hangs")
	}
	for _, c := range []net.Conn{conn, udp} {
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("connection survived Close: %v", err)
		}
	}
}

func TestDatagrams(t *testing.T) {
	for _, addr := range []string{"192.0.2.1:443", "[2001:db8::1]:3478"} {
		want := netip.MustParseAddrPort(addr)
		got, data, ok := parseDatagram(append(datagramHeader(want), 1, 2))
		if !ok || got != want || len(data) != 2 {
			t.Fatalf("%s: %v %v %v", addr, got, data, ok)
		}
	}
	for _, bad := range [][]byte{nil, {0, 0, 0}, {0, 0, 1, 1, 1, 2, 3, 4, 0, 1}, {0, 0, 0, 3, 1, 'a', 0, 1}, {0, 0, 0, 4, 1, 2, 3, 4, 0, 1}} {
		if _, _, ok := parseDatagram(bad); ok {
			t.Fatalf("accepted %v", bad)
		}
	}
}
