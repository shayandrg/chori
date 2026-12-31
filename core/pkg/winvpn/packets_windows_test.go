package winvpn

import (
	"context"
	"encoding/binary"
	"net"
	"testing"

	"github.com/xtls/xray-core/common/buf"
	xnet "github.com/xtls/xray-core/common/net"
	"gvisor.dev/gvisor/pkg/tcpip/header"
)

// packetBridge has no tunnel. It returns the packets that go back to programs.
func packetBridge(t *testing.T) (*gvisorBridge, chan []byte) {
	t.Helper()
	packets := make(chan []byte, 16)
	b, err := newGVisorBridge(context.Background(), nil, nil, nil, func(l3 []byte) {
		packets <- append([]byte(nil), l3...)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b, packets
}

func TestHelpersKeepTheirQUICConnection(t *testing.T) {
	short := make([]byte, 32)
	short[0] = 0x43
	src := xnet.UDPDestination(xnet.ParseAddress("198.18.253.1"), 5000)
	dst := xnet.UDPDestination(xnet.ParseAddress("1.1.1.1"), 443)
	for name, c := range map[string]struct {
		pid   uint32
		reset bool
	}{"helper": {pidOwn, false}, "browser": {pidBrowser, true}} {
		b, packets := packetBridge(t)
		b.programs = fakePrograms(c.pid)
		carried := make(chan net.Conn, 1)
		b.udpHandler.handleConnection = func(conn net.Conn, _ xnet.Destination) { carried <- conn }
		b.udpHandler.HandlePacket(src, dst, short)
		b.udpHandler.mu.Lock()
		open := len(b.udpHandler.conns) == 1
		b.udpHandler.mu.Unlock()
		if open == c.reset || len(packets) == 1 != c.reset {
			t.Errorf("%s: carried=%v, %d packets back", name, open, len(packets))
		}
	}
}

func TestEmptyDatagramsAreNotRefused(t *testing.T) {
	b, packets := packetBridge(t)
	b.DeliverL3(buildValidTestIPv4UDP([4]byte{198, 18, 253, 1}, [4]byte{1, 1, 1, 1}, 5000, 4000, nil))
	if len(packets) > 0 {
		t.Fatalf("answered with %x", <-packets)
	}
}

func TestUDPChecksumIsNeverZero(t *testing.T) {
	b, packets := packetBridge(t)
	for _, addrs := range [][2]string{{"1.1.1.1", "198.18.253.1"}, {"2606:4700::1111", "fd63:686f:7269::1"}} {
		src, dst := xnet.UDPDestination(xnet.ParseAddress(addrs[0]), 443), xnet.UDPDestination(xnet.ParseAddress(addrs[1]), 5000)
		ip := header.IPv4MinimumSize
		if dst.Address.Family().IsIPv6() {
			ip = header.IPv6MinimumSize
		}
		sum := func(payload []byte) uint16 {
			if err := writeRawUDPPacket(b.stack, payload, src, dst); err != nil {
				t.Fatal(err)
			}
			return header.UDP((<-packets)[ip:]).Checksum()
		}
		// Adding the checksum of a packet to its zeros brings the next one to 0.
		payload := make([]byte, 2)
		binary.BigEndian.PutUint16(payload, sum(payload))
		if got := sum(payload); got != 0xffff {
			t.Errorf("%s: %#x", addrs[0], got)
		}
	}
}

func TestDownloadedPacketsReturnTheirBuffers(t *testing.T) {
	conn := testUDP(443)
	conn.handler = newUDPConnHandler(nil, func([]byte, xnet.Destination, xnet.Destination) error { return nil }, nil)
	b := buf.New()
	_, _ = b.WriteString("data")
	if err := conn.WriteMultiBuffer(buf.MultiBuffer{b}); err != nil {
		t.Fatal(err)
	}
	if b.Cap() != 0 {
		t.Error("the buffer was not released")
	}
}
