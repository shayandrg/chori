package winvpn

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/xtls/xray-core/common/buf"
	xnet "github.com/xtls/xray-core/common/net"
)

const question = "ID\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x01a\x02bc\x00\x00\x01\x00\x01"

func hedgedLookup(t *testing.T) (h *nameHedge, conn *udpConn, got chan string) {
	t.Helper()
	got = make(chan string, 4)
	conn = testUDP(53)
	conn.handler = newUDPConnHandler(nil, func(data []byte, _, _ xnet.Destination) error {
		got <- string(data)
		return nil
	}, nil)
	conn.egress <- []byte(question)
	return &nameHedge{}, conn, got
}

func TestTunnelAnswersNamesFirst(t *testing.T) {
	h, conn, got := hedgedLookup(t)
	h.broken.Store(time.Now().UnixMilli())
	h.hedge(t.Context(), conn, func() []string { t.Error("asked the real network"); return nil })
	if got, err := conn.readDatagram(t.Context(), false, time.Time{}); string(got) != question {
		t.Fatalf("the tunnel got %q %v", got, err)
	}
	if err := conn.WriteMultiBuffer(buf.MultiBuffer{buf.FromBytes([]byte("ID tunnel"))}); err != nil {
		t.Fatal(err)
	}
	if answer := <-got; answer != "ID tunnel" {
		t.Fatalf("got %q", answer)
	}
	time.Sleep(brokenNamesWait + 100*time.Millisecond)
	if wait := h.wait(time.Now()); wait != tunnelNamesWait {
		t.Errorf("a working tunnel gets only %v", wait)
	}
}

func TestBrokenTunnelDoesNotTakeNamesAway(t *testing.T) {
	h, conn, _ := hedgedLookup(t)
	if wait := h.wait(time.Now()); wait != tunnelNamesWait {
		t.Fatalf("the first lookup waits %v", wait)
	}
	asked := make(chan bool, 1)
	h.hedge(t.Context(), conn, func() []string { asked <- true; return nil })
	if _, err := conn.readDatagram(t.Context(), false, time.Time{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-asked:
	case <-time.After(tunnelNamesWait + time.Second):
		t.Fatal("nobody asked the real network")
	}
	if wait := h.wait(time.Now()); wait != brokenNamesWait {
		t.Errorf("the next lookup waits %v", wait)
	}
}

func TestAskServer(t *testing.T) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	go func() {
		b := make([]byte, 64)
		_, _, _ = pc.ReadFrom(b) // lost
		n, from, err := pc.ReadFrom(b)
		if err != nil {
			return
		}
		_, _ = pc.WriteTo([]byte("XX forged"), from)
		_, _ = pc.WriteTo(append(b[:n:n], " answer"...), from)
	}()
	server := addrPort(pc.LocalAddr())
	if got := askServer(context.Background(), []byte(question), server); string(got) != question+" answer" {
		t.Fatalf("got %q", got)
	}
}

func TestAsksIPv4(t *testing.T) {
	for q, want := range map[string]bool{
		question: true,
		question[:len(question)-3] + "\x1c\x00\x01": false, // AAAA
		question[:14]: false,
		"":            false,
	} {
		if got := asksIPv4([]byte(q)); got != want {
			t.Errorf("%q: got %v", q, got)
		}
	}
}

// Windows asks for the IPv6 and the IPv4 address over one socket.
func TestEveryQuestionOfASocketIsWatched(t *testing.T) {
	h, conn, got := hedgedLookup(t)
	h.broken.Store(time.Now().UnixMilli())
	v6 := "V6" + question[2:len(question)-3] + "\x1c\x00\x01"
	<-conn.egress
	conn.egress <- []byte(v6)
	conn.egress <- []byte(question)
	asked := make(chan bool, 2)
	h.hedge(t.Context(), conn, func() []string { asked <- true; return nil })
	for range 2 {
		if _, err := conn.readDatagram(t.Context(), false, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := conn.WriteMultiBuffer(buf.MultiBuffer{buf.FromBytes([]byte("V6 empty"))}); err != nil {
		t.Fatal(err)
	}
	<-got
	select {
	case <-asked:
	case <-time.After(brokenNamesWait + time.Second):
		t.Fatal("the second question was forgotten")
	}
	select {
	case <-asked:
		t.Fatal("an answered question was asked again")
	case <-time.After(brokenNamesWait):
	}
}

// Both servers use one port, and the first one never answers.
func TestADeadServerDoesNotStopNames(t *testing.T) {
	alive, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer alive.Close()
	port := addrPort(alive.LocalAddr()).Port()
	dead, err := net.ListenPacket("udp4", netip.AddrPortFrom(netip.MustParseAddr("127.0.0.2"), port).String())
	if err != nil {
		t.Skip(err)
	}
	defer dead.Close()
	go func() {
		b := make([]byte, 64)
		for {
			n, from, err := alive.ReadFrom(b)
			if err != nil {
				return
			}
			_, _ = alive.WriteTo(append(b[:n:n], " answer"...), from)
		}
	}()

	answers := make(chan string, 1)
	conn := testUDP(xnet.Port(port))
	conn.handler = newUDPConnHandler(nil, func(data []byte, _, _ xnet.Destination) error {
		answers <- string(data)
		return nil
	}, nil)
	life, end := context.WithCancel(context.Background())
	defer end()
	b := &gvisorBridge{life: life, nameServers: func() []string { return []string{"127.0.0.2", "127.0.0.1"} }}
	go b.relay(conn, nil, xnet.UDPDestination(xnet.ParseAddress(cardDNS.String()), xnet.Port(port)), false)
	conn.egress <- []byte(question)
	select {
	case got := <-answers:
		if got != question+" answer" {
			t.Fatalf("got %q", got)
		}
	case <-time.After(3 * directNameWait):
		t.Fatal("the second server was not asked in time")
	}
}
