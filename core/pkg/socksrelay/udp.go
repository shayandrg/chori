package socksrelay

import (
	"context"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"
)

// A client that crashed may leave its control connection open.
const udpIdle = 5 * time.Minute

// serveUDP relays datagrams until the client closes its control connection.
func (s *Server) serveUDP(client net.Conn) {
	refuse := func() { _, _ = client.Write([]byte{5, 1, 0, 1, 0, 0, 0, 0, 0, 0}) }
	in, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		refuse()
		return
	}
	defer in.Close()
	out, err := s.listen(s.ctx)
	if err != nil {
		refuse()
		return
	}
	defer out.Close()
	port := in.LocalAddr().(*net.UDPAddr).Port
	if _, err := client.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, byte(port >> 8), byte(port)}); err != nil {
		return
	}

	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	unhook := context.AfterFunc(ctx, func() {
		_ = client.Close()
		_ = in.Close()
		_ = out.Close()
	})
	defer unhook()
	idle := time.AfterFunc(udpIdle, cancel)
	defer idle.Stop()

	peers := make(chan netip.AddrPort, 1)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer cancel()
		var peer netip.AddrPort
		buf := make([]byte, 64<<10)
		for {
			n, from, err := in.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			if !peer.IsValid() {
				peer = from
				peers <- from
			}
			to, data, ok := parseDatagram(buf[:n])
			if from != peer || !ok {
				continue
			}
			idle.Reset(udpIdle)
			_, _ = out.WriteTo(data, net.UDPAddrFromAddrPort(to))
		}
	}()
	go func() {
		defer wg.Done()
		defer cancel()
		var peer netip.AddrPort
		buf := make([]byte, 64<<10)
		for {
			n, addr, err := out.ReadFrom(buf)
			if err != nil {
				return
			}
			from, ok := addr.(*net.UDPAddr)
			if !ok {
				continue
			}
			if !peer.IsValid() {
				select {
				case peer = <-peers:
				default:
					continue // nobody asked for this
				}
			}
			idle.Reset(udpIdle)
			_, _ = in.WriteToUDPAddrPort(append(datagramHeader(from.AddrPort()), buf[:n]...), peer)
		}
	}()
	_, _ = io.Copy(io.Discard, client)
	cancel()
	wg.Wait()
}

// parseDatagram splits a SOCKS5 datagram. Names and fragments are refused.
func parseDatagram(b []byte) (to netip.AddrPort, data []byte, ok bool) {
	if len(b) < 4 || b[2] != 0 {
		return to, nil, false
	}
	size := 4
	switch b[3] {
	case 1:
	case 4:
		size = 16
	default:
		return to, nil, false
	}
	b = b[4:]
	if len(b) < size+2 {
		return to, nil, false
	}
	ip, _ := netip.AddrFromSlice(b[:size])
	return netip.AddrPortFrom(ip.Unmap(), uint16(b[size])<<8|uint16(b[size+1])), b[size+2:], true
}

func datagramHeader(from netip.AddrPort) []byte {
	ip := from.Addr().Unmap()
	kind := byte(4)
	if ip.Is4() {
		kind = 1
	}
	head := append([]byte{0, 0, 0, kind}, ip.AsSlice()...)
	return append(head, byte(from.Port()>>8), byte(from.Port()))
}
