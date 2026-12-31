// Package vpngate connects to the public VPN Gate relays without an OS network
// adapter. Every relay runs SoftEther VPN Server, which speaks several VPN
// protocols; each has a client here that carries IP packets, and a TCP/IP stack
// inside the process turns those packets into a local SOCKS5 address.
package vpngate

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync/atomic"
	"time"
)

// Method is one protocol a relay can be reached with.
type Method string

const (
	SSLVPN     Method = "ssl"         // SoftEther's own protocol, inside HTTPS
	SSTP       Method = "sstp"        // Microsoft's PPP over HTTPS
	OpenVPNTCP Method = "openvpn-tcp" //
	OpenVPNUDP Method = "openvpn-udp" //
	L2TP       Method = "l2tp"        // L2TP over IPsec
)

// Methods lists every protocol, the least likely to be filtered first.
var Methods = []Method{SSLVPN, SSTP, OpenVPNTCP, OpenVPNUDP, L2TP}

func (m Method) String() string {
	switch m {
	case SSLVPN:
		return "SSL-VPN"
	case SSTP:
		return "SSTP"
	case OpenVPNTCP:
		return "OpenVPN TCP"
	case OpenVPNUDP:
		return "OpenVPN UDP"
	case L2TP:
		return "L2TP/IPsec"
	}
	return string(m)
}

// Every relay accepts this public account.
const (
	userName = "vpn"
	password = "vpn"
	ipsecKey = "vpn"
	hubName  = "VPNGATE"
	// Relays drop an OpenVPN client after 10 seconds of silence, and a PPP one
	// after 20.
	keepalive = 3 * time.Second
	// A relay that says nothing for this long is gone.
	linkTimeout = 35 * time.Second
	// A login takes a few kilobytes.
	loginLimit = 1 << 20
)

var errTooMuch = errors.New("the relay sent too much during the login")

// DialFunc connects outside a running VPN. network is tcp4 or udp4.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Endpoint is one way into one relay.
type Endpoint struct {
	Host    string // for example vpn311904526.opengw.net
	IP      string
	Country string // two letters
	Method  Method
	Port    int // unused by L2TP, which has fixed ports
}

func (e Endpoint) String() string {
	return fmt.Sprintf("%s over %s", e.Host, e.Method)
}

func (e Endpoint) addr() string { return net.JoinHostPort(e.IP, fmt.Sprint(e.Port)) }

// link carries IP packets to and from a relay. Read and Write may run at the
// same time, and Close ends both.
type link interface {
	Read(buf []byte) (int, error)
	Write(packets ...[]byte) error // together, where the protocol allows it
	Close() error
	config() linkConfig
}

// linkConfig is what the relay assigned.
type linkConfig struct {
	addr netip.Addr
	dns  []netip.Addr
	mtu  int
}

// Packets inside TCP can be larger than those in a single datagram, which has
// to fit the smallest network on the way.
const (
	streamMTU   = 1400
	datagramMTU = 1300
)

// ErrUnreachable says that the relay's port did not open, so its other
// protocols on that port will not work either.
var ErrUnreachable = errors.New("the relay is unreachable")

// TCP reports whether the method shares the relay's TCP port.
func (m Method) TCP() bool { return m == SSLVPN || m == SSTP || m == OpenVPNTCP }

// connect opens a link to a relay. Cancelling ctx ends the attempt, but not a
// link that was returned.
func connect(ctx context.Context, dial DialFunc, e Endpoint) (link, error) {
	open := map[Method]func(context.Context, net.Conn, Endpoint) (link, error){
		SSLVPN:     openSoftEther,
		SSTP:       openSSTP,
		OpenVPNTCP: openOpenVPN,
		OpenVPNUDP: openOpenVPN,
		L2TP:       openL2TP,
	}[e.Method]
	if open == nil {
		return nil, fmt.Errorf("unknown VPN Gate method %q", e.Method)
	}
	network, addr := "tcp4", e.addr()
	switch e.Method {
	case OpenVPNUDP:
		network = "udp4"
	case L2TP:
		// IKE normally starts on port 500 and moves here to pass routers.
		// Relays also accept a start on this port, which needs one socket less.
		network, addr = "udp4", net.JoinHostPort(e.IP, "4500")
	}
	conn, err := dial(ctx, network, addr)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	// The protocol clients block in reads, so cancelling has to close the socket.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	idle := &idleConn{Conn: conn}
	l, err := open(ctx, idle, e)
	if !stop() && err == nil {
		l.Close()
		err = ctx.Err()
	}
	if err != nil {
		conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	idle.connected.Store(true)
	return l, nil
}

// idleConn fails a read after linkTimeout of silence, so a relay that vanished
// ends its link. Until connected it also limits what a relay can send, because
// the replies to a login are collected in memory.
type idleConn struct {
	net.Conn
	connected atomic.Bool
	received  atomic.Int64
}

func (c *idleConn) Read(b []byte) (int, error) {
	_ = c.SetReadDeadline(time.Now().Add(linkTimeout))
	n, err := c.Conn.Read(b)
	if !c.connected.Load() && c.received.Add(int64(n)) > loginLimit {
		return 0, errTooMuch
	}
	return n, err
}

func (c *idleConn) Write(b []byte) (int, error) {
	_ = c.SetWriteDeadline(time.Now().Add(linkTimeout))
	return c.Conn.Write(b)
}
