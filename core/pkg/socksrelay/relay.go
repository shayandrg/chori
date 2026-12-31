// Package socksrelay is a loopback SOCKS5 server for the helper programs that
// carry a tunnel. What they send leaves from chori-core's own sockets, which
// stay outside the VPN on every platform.
package socksrelay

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

type DialFunc func(ctx context.Context, addr string) (net.Conn, error)

// ListenFunc opens a socket that sends UDP to any address.
type ListenFunc func(ctx context.Context) (net.PacketConn, error)

type Server struct {
	Pass string

	ln     net.Listener
	dial   DialFunc
	listen ListenFunc
	ctx    context.Context
	stop   context.CancelFunc
	wg     sync.WaitGroup
}

const User = "chori"

const (
	cmdConnect = 1
	cmdUDP     = 3
)

// Start runs a relay. Without listen it carries TCP only.
func Start(dial DialFunc, listen ListenFunc) (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{Pass: rand.Text(), ln: ln, dial: dial, listen: listen}
	s.ctx, s.stop = context.WithCancel(context.Background())
	s.wg.Add(1)
	go s.accept()
	return s, nil
}

func (s *Server) Addr() string { return s.ln.Addr().String() }

func (s *Server) URL() string {
	return "socks5://" + User + ":" + s.Pass + "@" + s.Addr()
}

func (s *Server) Close() {
	if s == nil {
		return
	}
	s.stop()
	_ = s.ln.Close()
	s.wg.Wait()
}

func (s *Server) accept() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.serve(conn)
		}()
	}
}

func (s *Server) serve(client net.Conn) {
	defer client.Close()
	unhook := context.AfterFunc(s.ctx, func() { _ = client.Close() })
	defer unhook()

	_ = client.SetDeadline(time.Now().Add(10 * time.Second))
	cmd, addr, err := s.handshake(client)
	if err != nil {
		return
	}
	_ = client.SetDeadline(time.Time{})
	if cmd == cmdUDP {
		s.serveUDP(client)
		return
	}

	ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
	defer cancel()
	server, err := s.dial(ctx, addr)
	if err != nil {
		_, _ = client.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer server.Close()
	unhookServer := context.AfterFunc(s.ctx, func() { _ = server.Close() })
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

var errSOCKS = errors.New("unsupported SOCKS request")

func (s *Server) handshake(c net.Conn) (cmd byte, addr string, err error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(c, head); err != nil || head[0] != 5 {
		return 0, "", errSOCKS
	}
	methods := make([]byte, head[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return 0, "", err
	}
	if !strings.ContainsRune(string(methods), 2) {
		_, _ = c.Write([]byte{5, 0xff})
		return 0, "", errSOCKS
	}
	if _, err := c.Write([]byte{5, 2}); err != nil {
		return 0, "", err
	}
	if _, err := io.ReadFull(c, head[:1]); err != nil || head[0] != 1 {
		return 0, "", errSOCKS
	}
	user, err := readShort(c)
	if err != nil {
		return 0, "", err
	}
	pass, err := readShort(c)
	if err != nil {
		return 0, "", err
	}
	if user != User || pass != s.Pass {
		_, _ = c.Write([]byte{1, 1})
		return 0, "", errSOCKS
	}
	if _, err := c.Write([]byte{1, 0}); err != nil {
		return 0, "", err
	}

	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil {
		return 0, "", err
	}
	var host string
	switch req[3] {
	case 1, 4:
		ip := make(net.IP, net.IPv4len)
		if req[3] == 4 {
			ip = make(net.IP, net.IPv6len)
		}
		if _, err := io.ReadFull(c, ip); err != nil {
			return 0, "", err
		}
		host = ip.String()
	case 3:
		if host, err = readShort(c); err != nil {
			return 0, "", err
		}
	default:
		return 0, "", errSOCKS
	}
	port := make([]byte, 2)
	if _, err := io.ReadFull(c, port); err != nil {
		return 0, "", err
	}
	// Closing with the address unread would reset the connection and lose this.
	if req[1] != cmdConnect && (req[1] != cmdUDP || s.listen == nil) {
		_, _ = c.Write([]byte{5, 7, 0, 1, 0, 0, 0, 0, 0, 0})
		return 0, "", errSOCKS
	}
	return req[1], net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port)))), nil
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
