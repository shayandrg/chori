package warpclient

import (
	crand "crypto/rand"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/netip"
	"sync"
	"time"
)

const (
	relayWave     = 48 // connections opened at once
	relayWaveTime = time.Second
	// How long the connection in use gets to answer a handshake.
	relayPatience = 700 * time.Millisecond
	// Aether sends its last handshake packet five seconds into an attempt.
	relayGiveUp = 6 * time.Second
	maxDatagram = 65535
)

// WireGuard's first two messages have fixed sizes.
const (
	initType, initSize   = 1, 148
	replyType, replySize = 2, 92
)

// relay stands between Aether and Cloudflare for WireGuard. Some networks drop
// most new WireGuard connections at random, whatever the gateway, and leave the
// others alone for good. Aether needs two that pass in a row, so relay opens
// many at once, keeps the first one answered and sends everything through it.
type relay struct {
	mark    int
	gateway func() string
	local   *net.UDPConn

	mu       sync.Mutex
	client   netip.AddrPort // Aether's socket, a new one for each attempt
	up       net.Conn       // the connection that got through
	hello    []byte         // the latest handshake packet
	helloAt  time.Time
	answered time.Time
	racing   bool
	closed   bool
}

func newRelay(mark int, gateway func() string) (*relay, error) {
	local, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, err
	}
	_ = local.SetReadBuffer(1 << 20)
	r := &relay{mark: mark, gateway: gateway, local: local}
	go r.fromAether()
	return r, nil
}

func (r *relay) addr() string { return r.local.LocalAddr().String() }

// endpoint is the gateway in use, empty before one has answered.
func (r *relay) endpoint() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.up == nil {
		return ""
	}
	return r.up.RemoteAddr().String()
}

func (r *relay) close() {
	r.mu.Lock()
	r.closed = true
	up := r.up
	r.mu.Unlock()
	r.local.Close()
	if up != nil {
		up.Close()
	}
}

func (r *relay) fromAether() {
	buf := make([]byte, maxDatagram)
	for {
		n, from, err := r.local.ReadFromUDPAddrPort(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil { // Windows reports a closed peer socket here
			continue
		}
		hello := n == initSize && buf[0] == initType
		r.mu.Lock()
		r.client = from
		up := r.up
		if hello {
			r.hello, r.helloAt = append([]byte(nil), buf[:n]...), time.Now()
			if !r.racing {
				r.racing = true
				go r.race(up, r.helloAt)
			}
		}
		r.mu.Unlock()
		if up != nil {
			_, _ = up.Write(buf[:n])
		}
	}
}

// race finds a connection that gets an answer, unless current still does.
func (r *relay) race(current net.Conn, asked time.Time) {
	defer func() {
		r.mu.Lock()
		r.racing = false
		r.mu.Unlock()
	}()
	if current != nil {
		time.Sleep(relayPatience)
		r.mu.Lock()
		alive := r.answered.After(asked)
		r.mu.Unlock()
		if alive {
			return
		}
	}
	for {
		r.mu.Lock()
		hello, over := r.hello, r.closed || time.Since(r.helloAt) > relayGiveUp
		r.mu.Unlock()
		began := time.Now()
		if over || r.wave(hello, current) {
			return
		}
		// Without a network every dial fails at once.
		time.Sleep(relayWaveTime - time.Since(began))
	}
}

// wave sends hello over many new connections and keeps the first one answered.
func (r *relay) wave(hello []byte, old net.Conn) bool {
	type answer struct {
		conn  net.Conn
		reply []byte
	}
	answers := make(chan answer, relayWave)
	deadline := time.Now().Add(relayWaveTime)
	var wg sync.WaitGroup
	for range relayWave {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, err := (&net.Dialer{Control: markSocket(r.mark)}).Dial("udp", r.gateway())
			if err != nil {
				return
			}
			// A connection that starts with WireGuard's own packet is dropped
			// far more often than one that starts with noise.
			for range 2 + rand.Intn(3) {
				noise := make([]byte, 40+rand.Intn(260))
				_, _ = crand.Read(noise)
				_, _ = conn.Write(noise)
			}
			_, _ = conn.Write(hello)
			_ = conn.SetReadDeadline(deadline)
			buf := make([]byte, 2048)
			for time.Now().Before(deadline) {
				n, err := conn.Read(buf)
				if err != nil {
					break
				}
				if n == replySize && buf[0] == replyType {
					answers <- answer{conn, buf[:n]}
					return
				}
			}
			conn.Close()
		}()
	}
	go func() { wg.Wait(); close(answers) }()

	first, ok := <-answers
	go func() {
		for late := range answers {
			late.conn.Close()
		}
	}()
	if !ok {
		return false
	}
	_ = first.conn.SetReadDeadline(time.Time{})
	if udp, ok := first.conn.(*net.UDPConn); ok {
		_ = udp.SetReadBuffer(1 << 20)
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		first.conn.Close()
		return true
	}
	r.up, r.answered = first.conn, time.Now()
	client := r.client
	r.mu.Unlock()
	if old != nil {
		old.Close()
	}
	_, _ = r.local.WriteToUDPAddrPort(first.reply, client)
	go r.toAether(first.conn)
	return true
}

func (r *relay) toAether(up net.Conn) {
	buf := make([]byte, maxDatagram)
	for {
		n, err := up.Read(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil { // an ICMP error, the connection itself is still open
			time.Sleep(10 * time.Millisecond)
			continue
		}
		r.mu.Lock()
		if n == replySize && buf[0] == replyType {
			r.answered = time.Now()
		}
		client := r.client
		r.mu.Unlock()
		_, _ = r.local.WriteToUDPAddrPort(buf[:n], client)
	}
}

var (
	wireGuardNets  = []string{"188.114.96", "188.114.97", "188.114.98", "188.114.99", "162.159.192", "162.159.195"}
	wireGuardPorts = []int{500, 854, 894, 1701, 2408, 3138, 3476, 3581, 4500, 7559, 8742, 8854}
)

// randomWireGuardGateway returns one of the gateways. Each has an IPv6 address
// too, which ends in its IPv4 one.
func randomWireGuardGateway(ipv6 bool) string {
	host := fmt.Sprintf("%s.%d", wireGuardNets[rand.Intn(len(wireGuardNets))], 1+rand.Intn(254))
	if ipv6 {
		host = netip.MustParseAddr(fmt.Sprintf("2606:4700:d%d::%s", rand.Intn(2), host)).String()
	}
	return net.JoinHostPort(host, fmt.Sprint(wireGuardPorts[rand.Intn(len(wireGuardPorts))]))
}
