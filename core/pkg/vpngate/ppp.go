package vpngate

import (
	"bytes"
	"crypto/des"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/md4"
)

// PPP protocol numbers.
const (
	pppIP   = 0x0021
	pppIPCP = 0x8021
	pppLCP  = 0xc021
	pppPAP  = 0xc023
	pppCHAP = 0xc223
)

// PPP control codes.
const (
	confReq     = 1
	confAck     = 2
	confNak     = 3
	confRej     = 4
	termReq     = 5
	termAck     = 6
	protoReject = 8
	echoReq     = 9
	echoReply   = 10
)

const (
	optMRU  = 1
	optAuth = 3
	// IPCP options
	optAddr = 3
	optDNS1 = 129
	optDNS2 = 131
)

var errRefused = errors.New("the relay refused the login")

// carrier transports PPP frames, without HDLC framing.
type carrier interface {
	readPPP(buf []byte) (int, error)
	writePPP(frames ...[]byte) error
	Close() error
}

// pppLink negotiates PPP over a carrier and then carries IP packets.
type pppLink struct {
	carrier
	cfg linkConfig
	buf []byte
	r   *repeater
	id  byte

	stop chan struct{}
	once sync.Once

	lcpDone, peerLCP bool
	authed           bool
	auth             uint16
	ipcpDone         bool
	peerIPCP         bool
	askDNS           bool
	dns              [2]netip.Addr
	addr             netip.Addr
}

func newPPPLink(c carrier, mtu int) (*pppLink, error) {
	p := &pppLink{
		carrier: c, cfg: linkConfig{mtu: mtu}, buf: make([]byte, 4096), stop: make(chan struct{}),
		askDNS: true, addr: netip.IPv4Unspecified(), dns: [2]netip.Addr{netip.IPv4Unspecified(), netip.IPv4Unspecified()},
	}
	if err := p.negotiate(); err != nil {
		p.Close()
		return nil, err
	}
	p.cfg.addr = p.addr
	for _, a := range p.dns {
		if !a.IsUnspecified() {
			p.cfg.dns = append(p.cfg.dns, a)
		}
	}
	go p.echo()
	return p, nil
}

func (p *pppLink) config() linkConfig { return p.cfg }

func (p *pppLink) Close() error {
	p.once.Do(func() {
		close(p.stop)
		if p.authed {
			// With a full send buffer the write below waits for linkTimeout.
			stuck := time.AfterFunc(hangUpTime, func() { p.carrier.Close() })
			defer stuck.Stop()
			// Otherwise the relay keeps the session for a while, and may refuse
			// the next one from the same address.
			_ = p.writePPP(pppFrame(pppLCP, termReq, 0, nil))
		}
	})
	return p.carrier.Close()
}

func (p *pppLink) Write(packets ...[]byte) error {
	frames := make([][]byte, len(packets))
	for i, b := range packets {
		frames[i] = append([]byte{0xff, 0x03, 0x00, pppIP}, b...)
	}
	return p.writePPP(frames...)
}

func (p *pppLink) Read(buf []byte) (int, error) {
	for {
		proto, body, err := p.next()
		if err != nil {
			return 0, err
		}
		if proto == pppIP {
			return copy(buf, body), nil
		}
		if err := p.control(proto, body); err != nil {
			return 0, err
		}
	}
}

// next returns the protocol and content of the next frame.
func (p *pppLink) next() (uint16, []byte, error) {
	for {
		n, err := p.readPPP(p.buf)
		if err != nil {
			return 0, nil, err
		}
		b := p.buf[:n]
		if len(b) >= 2 && b[0] == 0xff && b[1] == 0x03 {
			b = b[2:]
		}
		switch {
		case len(b) >= 1 && b[0]&1 == 1: // compressed to one byte
			return uint16(b[0]), b[1:], nil
		case len(b) >= 2:
			return binary.BigEndian.Uint16(b), b[2:], nil
		}
	}
}

func (p *pppLink) negotiate() error {
	p.r = newRepeater(func(b []byte) error { return p.writePPP(b) })
	defer p.r.close()
	err := p.askLCP()
	for err == nil && !(p.ipcpDone && p.peerIPCP) {
		var proto uint16
		var body []byte
		if proto, body, err = p.next(); err == nil && proto != pppIP {
			err = p.control(proto, body)
		}
	}
	return err
}

func pppFrame(proto uint16, code, id byte, data []byte) []byte {
	b := []byte{0xff, 0x03, byte(proto >> 8), byte(proto), code, id}
	b = binary.BigEndian.AppendUint16(b, uint16(4+len(data)))
	return append(b, data...)
}

func (p *pppLink) ask(proto uint16, code byte, data []byte) error {
	p.id++
	return p.r.ask(pppFrame(proto, code, p.id, data))
}

func (p *pppLink) askLCP() error {
	return p.ask(pppLCP, confReq, binary.BigEndian.AppendUint16([]byte{optMRU, 4}, uint16(p.cfg.mtu)))
}

func (p *pppLink) askIPCP() error {
	data := append([]byte{optAddr, 6}, p.addr.AsSlice()...)
	if p.askDNS {
		data = append(append(data, optDNS1, 6), p.dns[0].AsSlice()...)
		data = append(append(data, optDNS2, 6), p.dns[1].AsSlice()...)
	}
	return p.ask(pppIPCP, confReq, data)
}

func (p *pppLink) control(proto uint16, b []byte) error {
	if len(b) < 4 {
		return nil
	}
	code, id, size := b[0], b[1], int(binary.BigEndian.Uint16(b[2:]))
	if size < 4 || size > len(b) {
		return nil
	}
	data := b[4:size]
	switch proto {
	case pppLCP:
		return p.lcp(code, id, data)
	case pppCHAP:
		return p.chap(code, id, data)
	case pppPAP:
		if code == confAck {
			return p.loggedIn()
		}
		return errRefused
	case pppIPCP:
		return p.ipcp(code, id, data)
	}
	return p.writePPP(pppFrame(pppLCP, protoReject, id, append(binary.BigEndian.AppendUint16(nil, proto), b...)))
}

type pppOption struct {
	kind byte
	val  []byte
}

func pppOptions(b []byte) []pppOption {
	var out []pppOption
	for len(b) >= 2 && int(b[1]) >= 2 && int(b[1]) <= len(b) {
		out = append(out, pppOption{b[0], b[2:b[1]]})
		b = b[b[1]:]
	}
	return out
}

func (o pppOption) append(b []byte) []byte {
	return append(append(b, o.kind, byte(2+len(o.val))), o.val...)
}

func (p *pppLink) lcp(code, id byte, data []byte) error {
	switch code {
	case confReq:
		var nak, rej []byte
		for _, o := range pppOptions(data) {
			switch {
			case o.kind == optMRU || o.kind == 5: // 5 is a magic number
			case o.kind != optAuth:
				rej = o.append(rej)
			case bytes.Equal(o.val, []byte{pppCHAP >> 8, pppCHAP & 0xff, 0x81}):
				p.auth = pppCHAP
			case bytes.Equal(o.val, []byte{pppPAP >> 8, pppPAP & 0xff}):
				p.auth = pppPAP
			default:
				nak = pppOption{optAuth, []byte{pppCHAP >> 8, pppCHAP & 0xff, 0x81}}.append(nak)
			}
		}
		switch {
		case rej != nil:
			return p.writePPP(pppFrame(pppLCP, confRej, id, rej))
		case nak != nil:
			return p.writePPP(pppFrame(pppLCP, confNak, id, nak))
		}
		p.peerLCP = true
		if err := p.writePPP(pppFrame(pppLCP, confAck, id, data)); err != nil {
			return err
		}
		return p.linkUp()
	case confAck:
		if !p.lcpDone {
			p.lcpDone = true
			p.r.answered()
		}
		return p.linkUp()
	case confNak, confRej:
		// The relay wants another packet size. Its default will do.
		return p.ask(pppLCP, confReq, nil)
	case termReq:
		_ = p.writePPP(pppFrame(pppLCP, termAck, id, nil))
		if !p.authed {
			return fmt.Errorf("%w (hung up, auth %x)", errRefused, p.auth)
		}
		return errors.New("the relay ended the session")
	case echoReq:
		if len(data) < 4 {
			return nil
		}
		reply := bytes.Clone(data)
		clear(reply[:4])
		return p.writePPP(pppFrame(pppLCP, echoReply, id, reply))
	}
	return nil
}

// linkUp starts the login when both sides have agreed on the options.
func (p *pppLink) linkUp() error {
	if !p.lcpDone || !p.peerLCP || p.authed {
		return nil
	}
	switch p.auth {
	case 0:
		return p.loggedIn()
	case pppPAP:
		data := append([]byte{byte(len(userName))}, userName...)
		data = append(append(data, byte(len(password))), password...)
		return p.ask(pppPAP, 1, data)
	}
	return nil // the relay sends a challenge
}

func (p *pppLink) loggedIn() error {
	if p.authed {
		return nil
	}
	p.authed = true
	return p.askIPCP()
}

func (p *pppLink) chap(code, id byte, data []byte) error {
	switch code {
	case 1: // challenge
		if len(data) < 17 || data[0] != 16 {
			return errors.New("PPP: malformed challenge")
		}
		var peer [16]byte
		_, _ = rand.Read(peer[:])
		answer := msCHAPv2([16]byte(data[1:17]), peer, userName, password)
		resp := append([]byte{49}, peer[:]...)
		resp = append(resp, make([]byte, 8)...)
		resp = append(append(resp, answer[:]...), 0)
		return p.writePPP(pppFrame(pppCHAP, 2, id, append(resp, userName...)))
	case 3:
		return p.loggedIn()
	case 4:
		return fmt.Errorf("%w (%q)", errRefused, data)
	}
	return nil
}

func (p *pppLink) ipcp(code, id byte, data []byte) error {
	switch code {
	case confReq:
		var rej []byte
		for _, o := range pppOptions(data) {
			if o.kind != optAddr {
				rej = o.append(rej)
			}
		}
		if rej != nil {
			return p.writePPP(pppFrame(pppIPCP, confRej, id, rej))
		}
		p.peerIPCP = true
		return p.writePPP(pppFrame(pppIPCP, confAck, id, data))
	case confAck:
		if p.addr.IsUnspecified() {
			return errors.New("the relay gave no address")
		}
		p.ipcpDone = true
		p.r.answered()
	case confNak:
		for _, o := range pppOptions(data) {
			if len(o.val) != 4 {
				continue
			}
			a := netip.AddrFrom4([4]byte(o.val))
			switch o.kind {
			case optAddr:
				p.addr = a
			case optDNS1:
				p.dns[0] = a
			case optDNS2:
				p.dns[1] = a
			}
		}
		return p.askIPCP()
	case confRej:
		if !p.askDNS {
			return errors.New("the relay gave no address")
		}
		p.askDNS = false
		return p.askIPCP()
	}
	return nil
}

func (p *pppLink) echo() {
	t := time.NewTicker(keepalive)
	defer t.Stop()
	for id := byte(100); ; id++ {
		select {
		case <-p.stop:
			return
		case <-t.C:
			_ = p.writePPP(pppFrame(pppLCP, echoReq, id, make([]byte, 4)))
		}
	}
}

// msCHAPv2 computes the NT response of RFC 2759.
func msCHAPv2(challenge, peer [16]byte, user, pass string) [24]byte {
	h := sha1.New()
	h.Write(peer[:])
	h.Write(challenge[:])
	h.Write([]byte(user))
	digest := h.Sum(nil)[:8]

	var wide []byte
	for _, c := range utf16.Encode([]rune(pass)) {
		wide = binary.LittleEndian.AppendUint16(wide, c)
	}
	m := md4.New()
	m.Write(wide)
	key := append(m.Sum(nil), 0, 0, 0, 0, 0)
	var out [24]byte
	for i := range 3 {
		block, err := des.NewCipher(desKey(key[7*i : 7*i+7]))
		if err != nil {
			panic(fmt.Sprint("DES key: ", err)) // the size is fixed
		}
		block.Encrypt(out[8*i:], digest)
	}
	return out
}

// desKey spreads 56 bits over 8 bytes, leaving the parity bits zero.
func desKey(b []byte) []byte {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	out := make([]byte, 8)
	for i := range out {
		out[i] = byte(v>>(49-7*i)) << 1
	}
	return out
}
