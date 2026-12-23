package vpngate

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

const (
	socksTCP = 1
	socksUDP = 3

	socksOK          = 0
	socksFailure     = 1
	socksUnsupported = 7

	handshakeTime = 10 * time.Second
	openTime      = 25 * time.Second
	udpIdle       = 2 * time.Minute
)

// serveSOCKS answers SOCKS5 requests until ln closes. use returns the network
// to send them through.
func serveSOCKS(ln net.Listener, use func(context.Context) (*network, error)) {
	for {
		conn, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go func() {
			defer conn.Close()
			_ = handleSOCKS(conn, use)
		}()
	}
}

func handleSOCKS(conn net.Conn, use func(context.Context) (*network, error)) error {
	_ = conn.SetDeadline(time.Now().Add(handshakeTime))
	var b [256]byte
	if _, err := io.ReadFull(conn, b[:2]); err != nil {
		return err
	}
	if _, err := io.ReadFull(conn, b[:b[1]]); err != nil {
		return err
	}
	if _, err := conn.Write([]byte{5, 0}); err != nil { // no login
		return err
	}
	if _, err := io.ReadFull(conn, b[:3]); err != nil {
		return err
	}
	command := b[1]
	host, port, err := readSOCKSAddr(conn)
	if err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Time{})

	ctx, cancel := context.WithTimeout(context.Background(), openTime)
	defer cancel()
	n, err := use(ctx)
	if err != nil {
		return answerSOCKS(conn, socksFailure, nil)
	}
	switch command {
	case socksTCP:
		out, err := n.dialTCP(ctx, host, port)
		for err != nil && !n.alive() {
			// The relay went away meanwhile, and another may take over.
			if n, err = use(ctx); err == nil {
				out, err = n.dialTCP(ctx, host, port)
			} else {
				break
			}
		}
		if err != nil {
			return answerSOCKS(conn, socksFailure, nil)
		}
		defer out.Close()
		if err := answerSOCKS(conn, socksOK, nil); err != nil {
			return err
		}
		join(conn, out)
		return nil
	case socksUDP:
		return relayUDP(conn, n)
	}
	return answerSOCKS(conn, socksUnsupported, nil)
}

func readSOCKSAddr(r io.Reader) (host string, port uint16, err error) {
	var b [256]byte
	if _, err := io.ReadFull(r, b[:1]); err != nil {
		return "", 0, err
	}
	size := 4
	switch b[0] {
	case 1:
	case 4:
		size = 16
	case 3:
		if _, err := io.ReadFull(r, b[1:2]); err != nil {
			return "", 0, err
		}
		size = int(b[1])
	default:
		return "", 0, errors.New("SOCKS: unknown address type")
	}
	kind := b[0]
	if _, err := io.ReadFull(r, b[:size]); err != nil {
		return "", 0, err
	}
	if kind == 3 {
		host = string(b[:size])
	} else {
		a, _ := netip.AddrFromSlice(b[:size])
		host = a.Unmap().String()
	}
	if _, err := io.ReadFull(r, b[:2]); err != nil {
		return "", 0, err
	}
	return host, binary.BigEndian.Uint16(b[:]), nil
}

func answerSOCKS(w io.Writer, code byte, bound *net.UDPAddr) error {
	b := []byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0}
	if bound != nil {
		copy(b[4:], bound.IP.To4())
		binary.BigEndian.PutUint16(b[8:], uint16(bound.Port))
	}
	_, err := w.Write(b)
	return err
}

// join copies in both directions and passes on the end of each one.
func join(a, b net.Conn) {
	var wg sync.WaitGroup
	for _, pair := range [][2]net.Conn{{a, b}, {b, a}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := io.CopyBuffer(struct{ io.Writer }{pair[0]}, struct{ io.Reader }{pair[1]}, make([]byte, 64<<10))
			half, ok := pair[0].(interface{ CloseWrite() error })
			if err != nil || !ok || half.CloseWrite() != nil {
				a.Close()
				b.Close()
			}
		}()
	}
	wg.Wait()
}

// relayUDP serves one UDP association, which lasts as long as conn.
func relayUDP(conn net.Conn, n *network) error {
	local, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return answerSOCKS(conn, socksFailure, nil)
	}
	defer local.Close()
	out, err := n.listenUDP()
	if err != nil {
		return answerSOCKS(conn, socksFailure, nil)
	}
	defer out.Close()
	if err := answerSOCKS(conn, socksOK, local.LocalAddr().(*net.UDPAddr)); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(io.Discard, conn)
		local.Close()
		out.Close()
	}()

	var mu sync.Mutex
	var client netip.AddrPort
	go func() {
		defer conn.Close()
		buf := make([]byte, 64<<10)
		const head = 10
		for {
			_ = out.SetReadDeadline(time.Now().Add(udpIdle))
			size, from, err := out.ReadFrom(buf[head:])
			if err != nil {
				return
			}
			a, ok := from.(*net.UDPAddr)
			if !ok || a.IP.To4() == nil {
				continue
			}
			copy(buf, []byte{0, 0, 0, 1})
			copy(buf[4:], a.IP.To4())
			binary.BigEndian.PutUint16(buf[8:], uint16(a.Port))
			mu.Lock()
			to := client
			mu.Unlock()
			_, _ = local.WriteToUDPAddrPort(buf[:head+size], to)
		}
	}()

	buf := make([]byte, 64<<10)
	for {
		size, from, err := local.ReadFromUDPAddrPort(buf)
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil || size < 4 || buf[2] != 0 { // an ICMP error, or a fragment
			continue
		}
		mu.Lock()
		client = from
		mu.Unlock()
		packet := byteReader(buf[3:size])
		host, port, err := readSOCKSAddr(&packet)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), handshakeTime)
		addrs, err := n.lookup(ctx, host)
		cancel()
		if err != nil {
			continue
		}
		to, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(addrs[0].String(), strconv.Itoa(int(port))))
		if err == nil {
			_, _ = out.WriteTo(packet, to)
		}
	}
}

// byteReader reads from a slice and leaves the rest in it.
type byteReader []byte

func (r *byteReader) Read(b []byte) (int, error) {
	if len(*r) == 0 {
		return 0, io.EOF
	}
	n := copy(b, *r)
	*r = (*r)[n:]
	return n, nil
}
