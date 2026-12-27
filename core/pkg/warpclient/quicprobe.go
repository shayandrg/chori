package warpclient

import (
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"math/rand"
	"net"
	"net/netip"
	"slices"
	"time"
)

const (
	quicProbeSize = 1200 // servers ignore smaller first packets
	quicProbeTime = 2500 * time.Millisecond
	quicProbeGap  = 600 * time.Millisecond
	quicVersion2  = 0x6b3343cf
)

var http3Ports = []uint16{443, 500, 1701, 4500, 4443, 8443, 8095}

// http3Gateways6 returns the IPv6 gateways of WARP over HTTP/3, port by port.
func http3Gateways6() []string {
	var addrs []string
	for _, port := range http3Ports {
		for _, host := range []string{"2606:4700:103::1", "2606:4700:103::2"} {
			addrs = append(addrs, netip.AddrPortFrom(netip.MustParseAddr(host), port).String())
		}
	}
	return addrs
}

// findQUICGateways returns those of addrs that answer, fastest first. If none
// does it returns all of them, because a filter may drop only the question.
func findQUICGateways(ctx context.Context, addrs []string, mark int) []string {
	ctx, cancel := context.WithTimeout(ctx, quicProbeTime)
	defer cancel()
	answers := make(chan string, len(addrs))
	for _, addr := range addrs {
		go func() {
			if !quicAnswers(ctx, addr, mark) {
				addr = ""
			}
			answers <- addr
		}()
	}
	var found []string
	for range addrs {
		addr := <-answers
		if addr == "" {
			continue
		}
		if found = append(found, addr); len(found) == 1 {
			time.AfterFunc(quicProbeGap, cancel)
		}
	}
	if len(found) == 0 {
		found = slices.Clone(addrs)
		rand.Shuffle(len(found), func(i, j int) { found[i], found[j] = found[j], found[i] })
	}
	return found
}

// quicAnswers asks addr for a QUIC version it does not speak. A server answers
// that with the versions it has, before any handshake.
func quicAnswers(ctx context.Context, addr string, mark int) bool {
	conn, err := (&net.Dialer{Control: markSocket(mark)}).DialContext(ctx, "udp", addr)
	if err != nil {
		return false
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	question := quicQuestion()
	buf := make([]byte, 2048)
	for ctx.Err() == nil {
		_, _ = conn.Write(question)
		_ = conn.SetReadDeadline(time.Now().Add(quicProbeGap))
		n, err := conn.Read(buf)
		if err == nil && isVersionList(buf[:n]) {
			return true
		}
		if err != nil && !isTimeout(err) { // unreachable, or closed above
			select {
			case <-ctx.Done():
			case <-time.After(quicProbeGap):
			}
		}
	}
	return false
}

func isTimeout(err error) bool {
	e, ok := err.(net.Error)
	return ok && e.Timeout()
}

// quicQuestion is an Initial packet of QUIC version 2 with random contents.
func quicQuestion() []byte {
	p := make([]byte, quicProbeSize)
	_, _ = crand.Read(p)
	p[0] = 0xc3
	binary.BigEndian.PutUint32(p[1:], quicVersion2)
	p[5], p[14] = 8, 8 // the lengths of the two connection IDs
	p[23] = 0          // no token
	binary.BigEndian.PutUint16(p[24:], 0x4000|uint16(len(p)-26))
	return p
}

// isVersionList reports whether p is a Version Negotiation packet.
func isVersionList(p []byte) bool {
	return len(p) > 6 && p[0]&0x80 != 0 && binary.BigEndian.Uint32(p[1:]) == 0
}
