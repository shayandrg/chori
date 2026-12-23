// Package vpngatetest is a stand-in for a VPN Gate relay. It speaks SoftEther's
// protocol and has a small internet of its own behind it.
package vpngatetest

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

var (
	gateway    = [4]byte{10, 211, 254, 254}
	clientAddr = [4]byte{10, 211, 1, 7}
	gatewayMAC = []byte{0x5e, 1, 2, 3, 4, 5}
)

// NameAddr is what every name resolves to behind the relay.
const NameAddr = "198.51.100.80"

type Relay struct {
	// Sessions counts the logins so far.
	Sessions atomic.Int32
	// Offline makes the relay lose its internet access.
	Offline atomic.Bool
	// Abandoned counts connections that were still open when their session
	// ended, so that the other side never learned about it.
	Abandoned atomic.Int32
	// Delay is how long the relay waits, in nanoseconds, before it answers.
	Delay atomic.Int64

	ln   net.Listener
	dial func(addr string) (net.Conn, error)
	mu   sync.Mutex
	open map[net.Conn]bool
	done bool
}

// New starts a relay. dial opens what its clients connect to.
func New(t testing.TB, dial func(addr string) (net.Conn, error)) *Relay {
	certs := httptest.NewTLSServer(http.NotFoundHandler())
	defer certs.Close()
	ln, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{Certificates: certs.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	r := &Relay{ln: ln, dial: dial, open: map[net.Conn]bool{}}
	t.Cleanup(r.Close)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go r.serve(conn)
		}
	}()
	return r
}

// Close drops every session and stops answering.
func (r *Relay) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done = true
	r.ln.Close()
	for conn := range r.open {
		conn.Close()
	}
}

// Dial connects to the relay whose IP address is asked for.
func Dial(relays map[string]*Relay) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		r := relays[host]
		if r == nil || network != "tcp4" {
			return nil, errors.New("connection refused")
		}
		return (&net.Dialer{}).DialContext(ctx, network, r.ln.Addr().String())
	}
}

func (r *Relay) serve(conn net.Conn) {
	time.Sleep(time.Duration(r.Delay.Load()))
	r.mu.Lock()
	r.open[conn] = true
	if r.done {
		conn.Close()
	}
	r.mu.Unlock()
	defer func() {
		conn.Close()
		r.mu.Lock()
		delete(r.open, conn)
		r.mu.Unlock()
	}()

	in := bufio.NewReader(conn)
	for _, step := range []struct{ path, name string }{
		{"/vpnsvc/connect.cgi", "random"}, {"/vpnsvc/vpn.cgi", "session_key"},
	} {
		req, err := http.ReadRequest(in)
		if err != nil || req.URL.Path != step.path {
			return
		}
		_, _ = io.Copy(io.Discard, req.Body)
		answer := message(step.name, make([]byte, 20))
		fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(answer), answer)
	}
	r.Sessions.Add(1)

	c := &cable{conn: conn}
	var open atomic.Int32
	inside := newInternet(r, c, &open)
	defer func() {
		time.Sleep(200 * time.Millisecond) // for what arrived last
		r.Abandoned.Add(open.Load())
		inside.Close()
	}()
	for {
		var count [4]byte
		if _, err := io.ReadFull(in, count[:]); err != nil {
			return
		}
		n := binary.BigEndian.Uint32(count[:])
		alive := n == 0xffffffff // a keepalive has a length and filler
		if alive {
			n = 1
		}
		for range n {
			frame, err := readFrame(in)
			if err != nil {
				return
			}
			if !alive {
				c.handle(frame, inside)
			}
		}
	}
}

// message builds a SoftEther message with one value.
func message(name string, val []byte) []byte {
	be := binary.BigEndian
	b := be.AppendUint32(nil, 1)
	b = append(be.AppendUint32(b, uint32(len(name)+1)), name...)
	b = be.AppendUint32(be.AppendUint32(b, 1), 1)
	return append(be.AppendUint32(b, uint32(len(val))), val...)
}

func readFrame(r io.Reader) ([]byte, error) {
	var size [4]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return nil, err
	}
	frame := make([]byte, binary.BigEndian.Uint32(size[:]))
	_, err := io.ReadFull(r, frame)
	return frame, err
}

type cable struct {
	conn   net.Conn
	mu     sync.Mutex
	client []byte // hardware address
}

func (c *cable) send(kind uint16, payloads ...[]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := binary.BigEndian.AppendUint32(nil, uint32(len(payloads)))
	for _, p := range payloads {
		b = binary.BigEndian.AppendUint32(b, uint32(14+len(p)))
		b = append(append(b, c.client...), gatewayMAC...)
		b = append(binary.BigEndian.AppendUint16(b, kind), p...)
	}
	_, _ = c.conn.Write(b)
}

func (c *cable) handle(frame []byte, inside *channel.Endpoint) {
	c.mu.Lock()
	c.client = append([]byte(nil), frame[6:12]...)
	c.mu.Unlock()
	body := frame[14:]
	switch binary.BigEndian.Uint16(frame[12:]) {
	case 0x0806:
		answer := append([]byte{0, 1, 8, 0, 6, 4, 0, 2}, gatewayMAC...)
		answer = append(append(answer, gateway[:]...), body[8:18]...)
		c.send(0x0806, answer)
	case 0x0800:
		if body[9] == 17 && binary.BigEndian.Uint16(body[22:]) == 67 {
			c.send(0x0800, dhcpAnswer(body[28:]))
			return
		}
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(body)})
		inside.InjectInbound(ipv4.ProtocolNumber, pkt)
		pkt.DecRef()
	}
}

func dhcpAnswer(request []byte) []byte {
	b := append([]byte(nil), request[:240]...)
	b[0] = 2
	copy(b[16:], clientAddr[:])
	kind := byte(2)        // an offer
	if request[242] == 3 { // the first option is the type
		kind = 5
	}
	b = append(b, 53, 1, kind, 54, 4)
	b = append(append(b, gateway[:]...), 3, 4)
	b = append(append(b, gateway[:]...), 6, 4)
	b = append(append(b, gateway[:]...), 51, 4, 0, 0, 14, 16, 255)

	packet := make([]byte, header.IPv4MinimumSize+header.UDPMinimumSize, 600)
	header.IPv4(packet).Encode(&header.IPv4Fields{
		TotalLength: uint16(len(packet) + len(b)), TTL: 64, Protocol: uint8(udp.ProtocolNumber),
		SrcAddr: tcpip.AddrFrom4(gateway), DstAddr: tcpip.AddrFrom4([4]byte{255, 255, 255, 255}),
	})
	header.UDP(packet[header.IPv4MinimumSize:]).Encode(&header.UDPFields{
		SrcPort: 67, DstPort: 68, Length: uint16(header.UDPMinimumSize + len(b)),
	})
	return append(packet, b...)
}

// newInternet accepts every TCP connection and answers every DNS question.
func newInternet(r *Relay, c *cable, open *atomic.Int32) *channel.Endpoint {
	ep := channel.New(8192, 1500, "") // more than a full TCP window
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	sack := tcpip.TCPSACKEnabled(true)
	s.SetTransportProtocolOption(tcp.ProtocolNumber, &sack)
	recovery := tcpip.TCPRecovery(0)
	s.SetTransportProtocolOption(tcp.ProtocolNumber, &recovery)
	_ = s.CreateNIC(1, ep)
	_ = s.SetPromiscuousMode(1, true)
	_ = s.SetSpoofing(1, true)
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	s.SetTransportProtocolHandler(tcp.ProtocolNumber, tcp.NewForwarder(s, 0, 128, func(req *tcp.ForwarderRequest) {
		id := req.ID()
		out, err := r.dial(net.JoinHostPort(id.LocalAddress.String(), fmt.Sprint(id.LocalPort)))
		if err != nil || r.Offline.Load() {
			req.Complete(true)
			return
		}
		var wq waiter.Queue
		tep, tcpErr := req.CreateEndpoint(&wq)
		req.Complete(tcpErr != nil)
		if tcpErr != nil {
			out.Close()
			return
		}
		conn := gonet.NewTCPConn(&wq, tep)
		open.Add(1)
		go func() {
			_, _ = io.Copy(out, conn)
			open.Add(-1)
			out.Close()
		}()
		go func() { _, _ = io.Copy(conn, out); conn.Close() }()
	}).HandlePacket)
	s.SetTransportProtocolHandler(udp.ProtocolNumber, udp.NewForwarder(s, func(req *udp.ForwarderRequest) bool {
		var wq waiter.Queue
		uep, err := req.CreateEndpoint(&wq)
		if err != nil {
			return true
		}
		conn := gonet.NewUDPConn(&wq, uep)
		go func() {
			defer conn.Close()
			b := make([]byte, 1500)
			n, err := conn.Read(b)
			if err == nil && !r.Offline.Load() {
				_, _ = conn.Write(answerName(b[:n], req.ID().LocalPort))
			}
		}()
		return true
	}).HandlePacket)
	go func() {
		for {
			var packets [][]byte
			for pkt := ep.ReadContext(context.Background()); pkt != nil; pkt = ep.Read() {
				packets = append(packets, pkt.ToView().AsSlice())
				pkt.DecRef()
				if len(packets) == 64 {
					break
				}
			}
			if packets == nil {
				s.Close()
				return
			}
			c.send(0x0800, packets...)
		}
	}()
	return ep
}

// answerName answers a DNS question, and repeats anything sent to other ports.
func answerName(q []byte, port uint16) []byte {
	if port != 53 || len(q) < 12 {
		return q
	}
	end := 12
	for end < len(q) && q[end] != 0 {
		end += int(q[end]) + 1
	}
	end = min(end+5, len(q))
	b := append([]byte(nil), q[:end]...)
	copy(b[2:], []byte{0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0})
	b = append(b, 0xc0, 12, 0, 1, 0, 1, 0, 0, 1, 0, 0, 4)
	return append(b, net.ParseIP(NameAddr).To4()...)
}
