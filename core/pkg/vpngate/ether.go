package vpngate

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"time"
)

// cable is a virtual Ethernet connection.
type cable interface {
	readFrame(buf []byte) (int, error)
	writeFrame(frames ...[]byte) error
	Close() error
}

type mac [6]byte

var broadcast = mac{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}

const (
	etherHeader = 14
	etherIPv4   = 0x0800
	etherARP    = 0x0806
)

// etherLink carries IP packets over an Ethernet cable: it gets an address with
// DHCP, finds the gateway with ARP and answers ARP requests for itself.
type etherLink struct {
	cable
	mac     mac
	cfg     linkConfig
	gateway netip.Addr
	server  netip.Addr // DHCP
	xid     [4]byte
	buf     []byte

	mu    sync.Mutex
	gwMAC mac

	stop chan struct{}
	once sync.Once
}

func newEtherLink(c cable) (*etherLink, error) {
	l := &etherLink{cable: c, stop: make(chan struct{}), buf: make([]byte, 2*maxFrame)}
	_, _ = rand.Read(l.mac[:])
	l.mac[0] = 0x5e // what SoftEther's own clients use
	_, _ = rand.Read(l.xid[:])
	lease, err := l.lease()
	if err != nil {
		l.Close()
		return nil, err
	}
	go l.renew(lease)
	return l, nil
}

func (l *etherLink) config() linkConfig { return l.cfg }

func (l *etherLink) Close() error {
	l.once.Do(func() { close(l.stop) })
	return l.cable.Close()
}

func (l *etherLink) Write(packets ...[]byte) error {
	l.mu.Lock()
	gw := l.gwMAC
	l.mu.Unlock()
	frames := make([][]byte, len(packets))
	for i, p := range packets {
		frames[i] = l.frame(gw, etherIPv4, p)
	}
	return l.writeFrame(frames...)
}

func (l *etherLink) frame(to mac, kind uint16, payload []byte) []byte {
	b := make([]byte, etherHeader, etherHeader+len(payload))
	copy(b, to[:])
	copy(b[6:], l.mac[:])
	binary.BigEndian.PutUint16(b[12:], kind)
	return append(b, payload...)
}

func (l *etherLink) Read(buf []byte) (int, error) {
	for {
		packet, err := l.next()
		if err != nil {
			return 0, err
		}
		if packet != nil && l.parseDHCP(packet) == nil {
			return copy(buf, packet), nil
		}
	}
}

// next reads one frame and returns the IP packet in it. ARP is handled here and
// gives nil, like everything else that is not for this link.
func (l *etherLink) next() ([]byte, error) {
	n, err := l.readFrame(l.buf)
	if err != nil {
		return nil, err
	}
	if n < etherHeader {
		return nil, nil
	}
	to, body := mac(l.buf[:6]), l.buf[etherHeader:n]
	if to != l.mac && to != broadcast {
		return nil, nil
	}
	switch binary.BigEndian.Uint16(l.buf[12:]) {
	case etherIPv4:
		return ipPacket(body), nil
	case etherARP:
		l.arp(body)
	}
	return nil, nil
}

// ipPacket cuts off what follows an IPv4 packet, and returns nil if b holds none.
func ipPacket(b []byte) []byte {
	if len(b) < 20 || b[0]>>4 != 4 {
		return nil
	}
	head, size := int(b[0]&15)*4, int(binary.BigEndian.Uint16(b[2:]))
	if head < 20 || size < head || size > len(b) {
		return nil
	}
	return b[:size]
}

func (l *etherLink) arp(b []byte) {
	if len(b) < 28 || binary.BigEndian.Uint16(b[2:]) != etherIPv4 {
		return
	}
	hardware, sender := mac(b[8:14]), netip.AddrFrom4([4]byte(b[14:18]))
	if sender == l.gateway {
		l.mu.Lock()
		l.gwMAC = hardware
		l.mu.Unlock()
	}
	if b[7] == 1 && l.cfg.addr.IsValid() && l.cfg.addr == netip.AddrFrom4([4]byte(b[24:28])) {
		_ = l.writeFrame(l.arpFrame(2, hardware, sender))
	}
}

func (l *etherLink) arpFrame(op byte, to mac, target netip.Addr) []byte {
	b := []byte{0, 1, 8, 0, 6, 4, 0, op}
	b = append(b, l.mac[:]...)
	b = append(b, l.cfg.addr.AsSlice()...)
	b = append(b, to[:]...)
	b = append(b, target.AsSlice()...)
	if op == 1 {
		to = broadcast
	}
	return l.frame(to, etherARP, b)
}

const (
	dhcpDiscover = 1
	dhcpOffer    = 2
	dhcpRequest  = 3
	dhcpAck      = 5
	dhcpNak      = 6
)

type dhcpReply struct {
	kind                 byte
	addr, router, server netip.Addr
	dns                  []netip.Addr
	lease                time.Duration
}

// lease gets an address and then the gateway's hardware address.
func (l *etherLink) lease() (time.Duration, error) {
	r := newRepeater(func(b []byte) error { return l.writeFrame(b) })
	defer r.close()
	err := r.ask(l.dhcpFrame(dhcpDiscover, dhcpReply{}))
	var requested bool
	var lease time.Duration
	for err == nil && l.gwMAC == (mac{}) {
		var packet []byte
		if packet, err = l.next(); packet == nil {
			continue
		}
		m := l.parseDHCP(packet)
		switch {
		case m == nil:
		case m.kind == dhcpOffer && !requested:
			requested = true
			err = r.ask(l.dhcpFrame(dhcpRequest, *m))
		case m.kind == dhcpNak:
			return 0, errors.New("the relay refused to give an address")
		case m.kind == dhcpAck && !l.cfg.addr.IsValid():
			if !m.router.IsValid() {
				return 0, errors.New("the relay has no gateway")
			}
			l.cfg = linkConfig{addr: m.addr, dns: m.dns, mtu: streamMTU}
			l.gateway, l.server, lease = m.router, m.server, m.lease
			err = r.ask(l.arpFrame(1, mac{}, l.gateway))
		}
	}
	return lease, err
}

func (l *etherLink) renew(lease time.Duration) {
	t := time.NewTicker(max(lease/2, time.Minute))
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
			_ = l.writeFrame(l.dhcpFrame(dhcpRequest, dhcpReply{addr: l.cfg.addr, server: l.server}))
		}
	}
}

func (l *etherLink) dhcpFrame(kind byte, want dhcpReply) []byte {
	b := make([]byte, 236, 300)
	b[0], b[1], b[2] = 1, 1, 6 // request, Ethernet, address length
	copy(b[4:], l.xid[:])
	b[10] = 0x80 // answer by broadcast
	copy(b[28:], l.mac[:])
	b = append(b, 99, 130, 83, 99) // options follow
	b = append(b, 53, 1, kind)
	b = append(b, 61, 7, 1)
	b = append(b, l.mac[:]...)
	if want.addr.IsValid() {
		b = append(b, 50, 4)
		b = append(b, want.addr.AsSlice()...)
	}
	if want.server.IsValid() {
		b = append(b, 54, 4)
		b = append(b, want.server.AsSlice()...)
	}
	b = append(b, 12, 2, 'P', 'C')
	b = append(b, 55, 3, 1, 3, 6) // mask, router, DNS
	b = append(b, 255)
	b = append(b, make([]byte, max(0, 300-len(b)))...)
	return l.frame(broadcast, etherIPv4, udpPacket(
		netip.AddrPortFrom(netip.IPv4Unspecified(), 68),
		netip.AddrPortFrom(netip.AddrFrom4([4]byte{255, 255, 255, 255}), 67), b))
}

// parseDHCP returns the DHCP reply in packet, or nil if it is something else.
func (l *etherLink) parseDHCP(packet []byte) *dhcpReply {
	head := int(packet[0]&15) * 4
	if packet[9] != 17 || len(packet) < head+8+240 {
		return nil
	}
	b := packet[head:]
	if binary.BigEndian.Uint16(b) != 67 || binary.BigEndian.Uint16(b[2:]) != 68 {
		return nil
	}
	b = b[8:]
	if b[0] != 2 || !bytes.Equal(b[4:8], l.xid[:]) || !bytes.Equal(b[28:34], l.mac[:]) {
		return nil
	}
	r := &dhcpReply{addr: netip.AddrFrom4([4]byte(b[16:20]))}
	for b = b[240:]; len(b) >= 2 && b[0] != 255; {
		if b[0] == 0 {
			b = b[1:]
			continue
		}
		size := int(b[1])
		if len(b) < 2+size {
			break
		}
		val := b[2 : 2+size]
		switch {
		case b[0] == 53 && size == 1:
			r.kind = val[0]
		case b[0] == 3 && size >= 4:
			r.router = netip.AddrFrom4([4]byte(val[:4]))
		case b[0] == 54 && size == 4:
			r.server = netip.AddrFrom4([4]byte(val))
		case b[0] == 51 && size == 4:
			r.lease = time.Duration(binary.BigEndian.Uint32(val)) * time.Second
		case b[0] == 6:
			for ; len(val) >= 4; val = val[4:] {
				r.dns = append(r.dns, netip.AddrFrom4([4]byte(val[:4])))
			}
		}
		b = b[2+size:]
	}
	return r
}

func udpPacket(from, to netip.AddrPort, payload []byte) []byte {
	b := make([]byte, 28, 28+len(payload))
	b[0], b[8], b[9] = 0x45, 64, 17
	binary.BigEndian.PutUint16(b[2:], uint16(28+len(payload)))
	copy(b[12:], from.Addr().AsSlice())
	copy(b[16:], to.Addr().AsSlice())
	binary.BigEndian.PutUint16(b[10:], checksum(b[:20]))
	binary.BigEndian.PutUint16(b[20:], from.Port())
	binary.BigEndian.PutUint16(b[22:], to.Port())
	// The UDP checksum stays zero, which means there is none.
	binary.BigEndian.PutUint16(b[24:], uint16(8+len(payload)))
	return append(b, payload...)
}

func checksum(b []byte) uint16 {
	var sum uint32
	for ; len(b) >= 2; b = b[2:] {
		sum += uint32(binary.BigEndian.Uint16(b))
	}
	for sum > 0xffff {
		sum = sum>>16 + sum&0xffff
	}
	return ^uint16(sum)
}
