package psiphonclient

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// relay is a loopback SOCKS5 server that Psiphon dials out through. Its
// connections belong to chori-core, so they stay outside the VPN on every
// platform, and connections to Fastly go to an edge that works here.
type relay struct {
	ln    net.Listener
	pass  string
	dial  DialFunc
	edges *edgeScan
	ctx   context.Context
	stop  context.CancelFunc
	wg    sync.WaitGroup
}

type DialFunc func(ctx context.Context, addr string) (net.Conn, error)

const relayUser = "chori"

// startRelay scans for Fastly edges in the background when Psiphon has a
// fastlyHost to reach through them.
func startRelay(opts Options, fastlyHost string) (*relay, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	r := &relay{ln: ln, pass: rand.Text(), dial: opts.Dial}
	r.ctx, r.stop = context.WithCancel(context.Background())
	if fastlyHost != "" {
		r.edges = &edgeScan{
			ctx:        r.ctx,
			dial:       opts.Dial,
			host:       fastlyHost,
			candidates: fastlyCandidates,
			onLog:      opts.OnLog,
		}
		r.edges.start()
	}
	r.wg.Add(1)
	go r.accept()
	return r, nil
}

func (r *relay) url() string {
	return "socks5://" + relayUser + ":" + r.pass + "@" + r.ln.Addr().String()
}

func (r *relay) close() {
	r.stop()
	_ = r.ln.Close()
	r.wg.Wait()
}

func (r *relay) accept() {
	defer r.wg.Done()
	for {
		conn, err := r.ln.Accept()
		if err != nil {
			return
		}
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			r.serve(conn)
		}()
	}
}

func (r *relay) serve(client net.Conn) {
	defer client.Close()
	unhook := context.AfterFunc(r.ctx, func() { _ = client.Close() })
	defer unhook()

	_ = client.SetDeadline(time.Now().Add(10 * time.Second))
	addr, err := r.handshake(client)
	if err != nil {
		return
	}
	_ = client.SetDeadline(time.Time{})

	ctx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
	defer cancel()
	server, err := r.connect(ctx, addr)
	if err != nil {
		_, _ = client.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer server.Close()
	unhookServer := context.AfterFunc(r.ctx, func() { _ = server.Close() })
	defer unhookServer()
	if _, err := client.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		pipe(server, client)
	}()
	pipe(client, server)
	<-done
}

// pipe copies until src ends, then lets dst finish what it still sends.
func pipe(dst, src net.Conn) {
	_, err := io.Copy(dst, src)
	if half, ok := dst.(interface{ CloseWrite() error }); ok && err == nil {
		_ = half.CloseWrite()
		return
	}
	_ = dst.Close()
	_ = src.Close()
}

func (r *relay) connect(ctx context.Context, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if r.edges != nil && isFastly(host) {
		if edge := r.edges.pick(ctx); edge != "" {
			conn, err := r.dial(ctx, net.JoinHostPort(edge, port))
			if err != nil {
				r.edges.drop(edge)
			}
			return conn, err
		}
	}
	return r.dial(ctx, addr)
}

func isFastly(host string) bool {
	return strings.HasSuffix(strings.ToLower(host), ".fastly.net")
}

var errSOCKS = errors.New("unsupported SOCKS request")

func (r *relay) handshake(c net.Conn) (string, error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(c, head); err != nil || head[0] != 5 {
		return "", errSOCKS
	}
	methods := make([]byte, head[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return "", err
	}
	if !strings.ContainsRune(string(methods), 2) {
		_, _ = c.Write([]byte{5, 0xff})
		return "", errSOCKS
	}
	if _, err := c.Write([]byte{5, 2}); err != nil {
		return "", err
	}
	if _, err := io.ReadFull(c, head[:1]); err != nil || head[0] != 1 {
		return "", errSOCKS
	}
	user, err := readShort(c)
	if err != nil {
		return "", err
	}
	pass, err := readShort(c)
	if err != nil {
		return "", err
	}
	if user != relayUser || pass != r.pass {
		_, _ = c.Write([]byte{1, 1})
		return "", errSOCKS
	}
	if _, err := c.Write([]byte{1, 0}); err != nil {
		return "", err
	}

	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil {
		return "", err
	}
	if req[1] != 1 {
		_, _ = c.Write([]byte{5, 7, 0, 1, 0, 0, 0, 0, 0, 0})
		return "", errSOCKS
	}
	var host string
	switch req[3] {
	case 1, 4:
		ip := make(net.IP, net.IPv4len)
		if req[3] == 4 {
			ip = make(net.IP, net.IPv6len)
		}
		if _, err := io.ReadFull(c, ip); err != nil {
			return "", err
		}
		host = ip.String()
	case 3:
		if host, err = readShort(c); err != nil {
			return "", err
		}
	default:
		return "", errSOCKS
	}
	port := make([]byte, 2)
	if _, err := io.ReadFull(c, port); err != nil {
		return "", err
	}
	return net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port)))), nil
}

// readShort reads a string that starts with its length in one byte.
func readShort(c net.Conn) (string, error) {
	n := make([]byte, 1)
	if _, err := io.ReadFull(c, n); err != nil {
		return "", err
	}
	b := make([]byte, n[0])
	_, err := io.ReadFull(c, b)
	return string(b), err
}
