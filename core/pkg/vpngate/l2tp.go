package vpngate

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"net"
	"sync"
)

// L2TP control messages.
const (
	l2tpStartRequest   = 1
	l2tpStartReply     = 2
	l2tpStartConnected = 3
	l2tpStop           = 4
	l2tpCallRequest    = 10
	l2tpCallReply      = 11
	l2tpCallConnected  = 12
	l2tpCallEnd        = 14
)

// L2TP attributes.
const (
	l2tpTunnel  = 9
	l2tpSession = 14
)

type l2tp struct {
	s *ipsec
	r *repeater

	id              uint16 // of the tunnel and the session, for the relay to use
	tunnel, session uint16 // the relay's own

	once     sync.Once
	mu       sync.Mutex
	next     uint16 // control message to send
	received uint16 // the next one expected
	last     uint16 // number after the last request that needs an answer
}

// openL2TP runs PPP over L2TP, protected by IPsec.
func openL2TP(_ context.Context, conn net.Conn, _ Endpoint) (link, error) {
	s, err := openIPsec(conn)
	if err != nil {
		return nil, err
	}
	l := &l2tp{s: s, id: uint16(1 + mrand.IntN(65535))}
	l.r = newRepeater(s.writeUDP)
	if err := l.call(); err != nil {
		l.Close()
		return nil, fmt.Errorf("L2TP: %w", err)
	}
	p, err := newPPPLink(l, datagramMTU)
	if err != nil {
		return nil, fmt.Errorf("L2TP: %w", err)
	}
	return p, nil
}

func (l *l2tp) Close() error {
	l.once.Do(func() {
		l.r.close()
		if l.tunnel != 0 {
			_ = l.s.writeUDP(l.message(0, avp{0, num(l2tpStop)}, avp{l2tpTunnel, num(l.id)}, avp{1, num(1)})) // a normal end
		}
	})
	return l.s.conn.Close()
}

type avp struct {
	kind uint16
	val  []byte
}

// message builds a control message. Without attributes it only acknowledges.
func (l *l2tp) message(session uint16, attrs ...avp) []byte {
	be := binary.BigEndian
	b := []byte{0xc8, 2, 0, 0}
	b = be.AppendUint16(b, l.tunnel)
	b = be.AppendUint16(b, session)
	l.mu.Lock()
	b = be.AppendUint16(b, l.next)
	b = be.AppendUint16(b, l.received)
	if len(attrs) > 0 {
		l.next++
		l.last = l.next
	}
	l.mu.Unlock()
	for _, a := range attrs {
		b = be.AppendUint16(b, 0x8000|uint16(6+len(a.val)))
		b = be.AppendUint16(b, 0)
		b = be.AppendUint16(b, a.kind)
		b = append(b, a.val...)
	}
	be.PutUint16(b[2:], uint16(len(b)))
	return b
}

func num(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }

// call opens a tunnel and a session in it.
func (l *l2tp) call() error {
	err := l.r.ask(l.message(0, avp{0, num(l2tpStartRequest)}, avp{2, []byte{1, 0}}, // protocol version
		avp{3, []byte{0, 0, 0, 3}}, avp{7, []byte("PC")}, avp{l2tpTunnel, num(l.id)}, avp{10, num(8)})) // framing, name, window
	for err == nil {
		var data []byte
		var kind, assigned uint16
		if data, kind, assigned, err = l.read(); data != nil || err != nil {
			continue
		}
		switch {
		case kind == l2tpStartReply && l.tunnel == 0:
			if l.tunnel = assigned; assigned == 0 {
				return errors.New("no tunnel")
			}
			err = l.r.ask(l.message(0, avp{0, num(l2tpStartConnected)}),
				l.message(0, avp{0, num(l2tpCallRequest)}, avp{l2tpSession, num(l.id)}, avp{15, []byte{0, 0, 0, 1}})) // serial number
		case kind == l2tpCallReply && l.session == 0:
			if l.session = assigned; assigned == 0 {
				return errors.New("no session")
			}
			return l.r.ask(l.message(l.session, avp{0, num(l2tpCallConnected)},
				avp{24, []byte{0x05, 0xf5, 0xe1, 0}}, avp{19, []byte{0, 0, 0, 1}})) // speed, framing
		}
	}
	return err
}

// read handles one packet. It returns the PPP frame in it, or the type of the
// control message and the identifier the relay assigned.
func (l *l2tp) read() (frame []byte, kind, assigned uint16, err error) {
	b, err := l.s.readUDP()
	if err != nil {
		return nil, 0, 0, err
	}
	r := reader{b: b}
	flags := r.u16()
	if flags&0x4000 != 0 {
		if size := int(r.u16()) - 4; size >= 0 && size <= len(r.b) {
			r.b = r.b[:size]
		}
	}
	r.u16() // tunnel
	r.u16() // session
	var ns, nr uint16
	if flags&0x0800 != 0 {
		ns, nr = r.u16(), r.u16()
	}
	if flags&0x0200 != 0 {
		r.take(int(r.u16()))
	}
	if r.bad || flags&15 != 2 {
		return nil, 0, 0, nil
	}
	if flags&0x8000 == 0 {
		return r.b, 0, 0, nil
	}

	l.mu.Lock()
	if nr == l.last && l.session != 0 {
		// Only the last request of the call goes without a reply of its own.
		defer l.r.answered()
	}
	fresh := ns == l.received
	if fresh && len(r.b) > 0 {
		l.received++
	}
	l.mu.Unlock()
	if len(r.b) == 0 {
		return nil, 0, 0, nil
	}
	if err := l.s.writeUDP(l.message(0)); err != nil || !fresh {
		return nil, 0, 0, err
	}
	for !r.bad && len(r.b) >= 6 {
		size, vendor, attr := int(r.u16()&0x3ff), r.u16(), r.u16()
		val := r.take(size - 6)
		if vendor != 0 || len(val) != 2 {
			continue
		}
		switch attr {
		case 0:
			kind = binary.BigEndian.Uint16(val)
		case l2tpTunnel, l2tpSession:
			assigned = binary.BigEndian.Uint16(val)
		}
	}
	if kind == l2tpStop || kind == l2tpCallEnd {
		return nil, 0, 0, errors.New("the relay ended the session")
	}
	return nil, kind, assigned, nil
}

func (l *l2tp) readPPP(buf []byte) (int, error) {
	for {
		frame, _, _, err := l.read()
		if err != nil {
			return 0, err
		}
		if len(frame) > 0 {
			return copy(buf, frame), nil
		}
	}
}

func (l *l2tp) writePPP(frames ...[]byte) error {
	for _, f := range frames {
		b := binary.BigEndian.AppendUint16([]byte{0, 2}, l.tunnel)
		b = binary.BigEndian.AppendUint16(b, l.session)
		if err := l.s.writeUDP(append(b, f...)); err != nil {
			return err
		}
	}
	return nil
}
