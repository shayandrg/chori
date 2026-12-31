package vpngate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/textproto"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// tlsRelay runs serve for every connection made with the returned function.
func tlsRelay(t *testing.T, serve func(*tls.Conn)) DialFunc {
	certs := httptest.NewTLSServer(http.NotFoundHandler())
	defer certs.Close()
	ln, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{Certificates: certs.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				serve(conn.(*tls.Conn))
			}()
		}
	}()
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", ln.Addr().String())
	}
}

func TestLoginEndsWhenARelayNeverStopsSending(t *testing.T) {
	dial := tlsRelay(t, func(conn *tls.Conn) {
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n")
		filler := bytes.Repeat([]byte("a: b\r\n"), 2000)
		for {
			if _, err := conn.Write(filler); err != nil {
				return
			}
		}
	})
	for _, method := range []Method{SSLVPN, SSTP} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		_, err := connect(ctx, dial, Endpoint{Host: "r", IP: "192.0.2.1", Method: method, Port: 443})
		cancel()
		if !errors.Is(err, errTooMuch) {
			t.Errorf("%s: %v", method, err)
		}
	}
}

func TestOnlyAFewOfARelaysNameServersAreUsed(t *testing.T) {
	one := netip.MustParseAddr("10.0.0.1")
	if got := nameServers(linkConfig{dns: []netip.Addr{one}}); len(got) != 1+len(publicDNS) || got[0] != one {
		t.Errorf("got %v", got)
	}
	if got := nameServers(linkConfig{dns: make([]netip.Addr, 5000)}); len(got) != relayDNS+len(publicDNS) {
		t.Errorf("%d servers", len(got))
	}
}

func TestAnOutageDoesNotFillTheLog(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	endpoints := make([]Endpoint, 300)
	for i := range endpoints {
		endpoints[i] = Endpoint{Host: "r", IP: "192.0.2.1", Method: SSLVPN, Port: 1 + i}
	}
	_, _, err := race(t.Context(), Options{
		Dial:  func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("no network") },
		OnLog: func(s string) { mu.Lock(); lines = append(lines, s); mu.Unlock() },
	}, endpoints)
	if !errors.Is(err, ErrNoRelay) {
		t.Fatal(err)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "300 servers") || !strings.Contains(lines[0], "no network") {
		t.Fatalf("%d lines, the first is %q", len(lines), lines[0])
	}
}

// fullCarrier blocks writes until it is closed, as a connection does when its
// send buffer is full.
type fullCarrier struct {
	closed chan struct{}
	once   sync.Once
}

func (c *fullCarrier) readPPP([]byte) (int, error) { <-c.closed; return 0, net.ErrClosed }
func (c *fullCarrier) writePPP(...[]byte) error    { <-c.closed; return net.ErrClosed }
func (c *fullCarrier) Close() error                { c.once.Do(func() { close(c.closed) }); return nil }

func TestPPPClosesWhileItsCarrierIsStuck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &pppLink{carrier: &fullCarrier{closed: make(chan struct{})}, stop: make(chan struct{}), authed: true}
		began := time.Now()
		p.Close()
		if took := time.Since(began); took > hangUpTime {
			t.Fatalf("took %s", took)
		}
	})
}

func TestRenewingOpenVPNKeysHasALimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, relay := net.Pipe()
		v := &openVPN{conn: client, r: bufio.NewReader(client), data: make(chan []byte), done: make(chan struct{})}
		defer v.Close()
		go v.receive()
		go func() { _, _ = io.Copy(io.Discard, relay) }()

		// A session ID, no acknowledgements, packet number 0, and then silence.
		reset := append([]byte{ovpnSoftReset<<3 | 1}, make([]byte, 8+1+4)...)
		if _, err := relay.Write(append([]byte{0, byte(len(reset))}, reset...)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(ovpnRenew - time.Second)
		select {
		case <-v.done:
			t.Fatalf("gave up too early: %v", v.err)
		default:
		}
		time.Sleep(2 * time.Second)
		select {
		case <-v.done:
			if !strings.Contains(v.err.Error(), "renew keys") {
				t.Fatal(v.err)
			}
		default:
			t.Fatal("still waiting for the relay")
		}
	})
}

// brokenConn fails to send once broken is set.
type brokenConn struct {
	net.Conn
	broken *atomic.Bool
}

func (c brokenConn) Write(b []byte) (int, error) {
	if c.broken.Load() {
		return 0, net.ErrClosed
	}
	return c.Conn.Write(b)
}

// answerSSTP logs a client in and calls last before the final answer.
func answerSSTP(conn *tls.Conn, last func()) {
	s := &sstp{conn: conn, r: bufio.NewReader(conn), stop: make(chan struct{})}
	head := textproto.NewReader(s.r)
	_, _ = head.ReadLine()
	_, _ = head.ReadMIMEHeader()
	_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
	p := &pppLink{carrier: s, buf: make([]byte, 4096)}
	if kind, _, err := s.packet(p.buf); err != nil || kind != sstpConnectRequest {
		return
	}
	_ = s.control(sstpConnectAck, 4, make([]byte, 4+32))
	for {
		proto, b, err := p.next()
		if err != nil {
			return
		}
		if b[0] != confReq {
			continue
		}
		id, options := b[1], b[4:]
		switch {
		case proto == pppLCP:
			_ = p.writePPP(pppFrame(pppLCP, confAck, id, options), pppFrame(pppLCP, confReq, 1, nil))
		case bytes.HasPrefix(options, []byte{optAddr, 6, 0, 0, 0, 0}):
			_ = p.writePPP(pppFrame(pppIPCP, confReq, 1, nil), pppFrame(pppIPCP, confNak, id, []byte{optAddr, 6, 10, 0, 0, 2}))
		default:
			last()
			_ = p.writePPP(pppFrame(pppIPCP, confAck, id, options))
		}
	}
}

func TestAnSSTPLoginThatFailsLastLeavesNothingRunning(t *testing.T) {
	var broken atomic.Bool
	dial := tlsRelay(t, func(conn *tls.Conn) { answerSSTP(conn, func() { broken.Store(true) }) })
	raw, err := dial(t.Context(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	defer context.AfterFunc(ctx, func() { raw.Close() })()
	if _, err := openSSTP(ctx, brokenConn{raw, &broken}, Endpoint{Host: "r"}); !errors.Is(err, net.ErrClosed) || !broken.Load() {
		t.Fatalf("got %v", err)
	}
	stacks := make([]byte, 1<<20)
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if !bytes.Contains(stacks[:runtime.Stack(stacks, true)], []byte("(*pppLink).echo")) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the link still sends echo requests")
		}
	}
}
