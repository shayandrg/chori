package vpngate

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net"
	"sync/atomic"
)

// IKE payload types.
const (
	ikeSA       = 1
	ikeKE       = 4
	ikeID       = 5
	ikeHash     = 8
	ikeNonce    = 10
	ikeNotify   = 11
	ikeDelete   = 12
	ikeVendor   = 13
	ikeNATD     = 20
	ikeMain     = 2 // exchange types
	ikeInfo     = 5
	ikeQuick    = 32
	ikeHeader   = 28
	dpdRequest  = 36136
	dpdResponse = 36137

	// A relay keeps keys for as long as the client asks. They are not renewed
	// here: a session this old connects again.
	ipsecLifetime = 7 * 24 * 3600
)

var ikeVendors = []string{
	"4a131c81070358455c5728f20e95452f", // RFC 3947, ESP in UDP
	"90cb80913ebb696e086381b5ec427b1f", // its draft, for old relays
	"afcad71368a1f1c96b8696fc77570100", // dead peer detection
}

// ikeGroups are the MODP groups offered, the stronger first. Both use the
// generator 2.
var ikeGroups = map[uint16]*big.Int{14: modp(2048), 2: modp(1024)}

// modp computes the primes of RFC 2409 and RFC 3526 from their definition:
// 2^n - 2^(n-64) - 1 + 2^64 * (floor(2^(n-130) * pi) + c).
func modp(n uint) *big.Int {
	c := map[uint]int64{1024: 129093, 2048: 124476}[n]
	one := big.NewInt(1)
	p := new(big.Int).Lsh(one, n)
	p.Sub(p, new(big.Int).Lsh(one, n-64))
	p.Sub(p, one)
	mid := scaledPi(n - 130)
	mid.Add(mid, big.NewInt(c))
	return p.Add(p, mid.Lsh(mid, 64))
}

// scaledPi returns floor(2^bits * pi), by Machin's formula.
func scaledPi(bits uint) *big.Int {
	const guard = 64
	unit := new(big.Int).Lsh(big.NewInt(1), bits+guard)
	arctan := func(x int64) *big.Int { // of 1/x
		sum, term := new(big.Int), new(big.Int).Div(unit, big.NewInt(x))
		square := big.NewInt(x * x)
		for n := int64(1); term.Sign() != 0; n += 2 {
			part := new(big.Int).Div(term, big.NewInt(n))
			if n%4 == 1 {
				sum.Add(sum, part)
			} else {
				sum.Sub(sum, part)
			}
			term.Div(term, square)
		}
		return sum
	}
	pi := new(big.Int).Mul(arctan(5), big.NewInt(16))
	pi.Sub(pi, new(big.Int).Mul(arctan(239), big.NewInt(4)))
	return pi.Rsh(pi, guard)
}

// ipsec carries packets of UDP port 1701 in ESP, which itself travels in UDP
// so that it passes home routers. The keys come from IKE version 1 with the
// public pre-shared key.
type ipsec struct {
	conn net.Conn
	buf  []byte

	cookies    [16]byte
	keyD, keyA []byte
	key        cipher.Block
	iv         []byte // the last block of the first phase

	quickID   uint32
	confirm   []byte // the last message, repeated when the relay missed it
	in, out   espKeys
	inSPI     uint32
	outSPI    uint32
	sequence  atomic.Uint32
	connected bool
}

type espKeys struct {
	block cipher.Block
	mac   []byte
}

func openIPsec(conn net.Conn) (*ipsec, error) {
	s := &ipsec{conn: conn, buf: make([]byte, 4096)}
	_, _ = rand.Read(s.cookies[:8])
	r := newRepeater(s.writeIKE)
	defer r.close()
	if err := s.mainMode(r); err != nil {
		return nil, fmt.Errorf("IPsec: %w", err)
	}
	if err := s.quickMode(r); err != nil {
		return nil, fmt.Errorf("IPsec keys: %w", err)
	}
	return s, nil
}

func prf(key []byte, parts ...[]byte) []byte {
	mac := hmac.New(sha1.New, key)
	for _, p := range parts {
		mac.Write(p)
	}
	return mac.Sum(nil)
}

type ikePayload struct {
	kind byte
	body []byte
}

func ikePayloads(payloads ...ikePayload) []byte {
	var b []byte
	for i, p := range payloads {
		next := byte(0)
		if i+1 < len(payloads) {
			next = payloads[i+1].kind
		}
		b = append(b, next, 0)
		b = binary.BigEndian.AppendUint16(b, uint16(4+len(p.body)))
		b = append(b, p.body...)
	}
	return b
}

func parsePayloads(kind byte, b []byte) []ikePayload {
	var out []ikePayload
	for kind != 0 && len(b) >= 4 {
		size := int(binary.BigEndian.Uint16(b[2:]))
		if size < 4 || size > len(b) {
			break
		}
		out = append(out, ikePayload{kind, b[4:size]})
		kind, b = b[0], b[size:]
	}
	return out
}

func find(payloads []ikePayload, kind byte) []byte {
	for _, p := range payloads {
		if p.kind == kind {
			return p.body
		}
	}
	return nil
}

func (s *ipsec) message(exchange byte, id uint32, payloads ...ikePayload) []byte {
	b := append(make([]byte, 0, 512), s.cookies[:]...)
	b = append(b, payloads[0].kind, 0x10, exchange, 0)
	b = binary.BigEndian.AppendUint32(b, id)
	b = binary.BigEndian.AppendUint32(b, 0)
	b = append(b, ikePayloads(payloads...)...)
	binary.BigEndian.PutUint32(b[24:], uint32(len(b)))
	return b
}

// seal encrypts a message in place and returns the next IV.
func (s *ipsec) seal(b, iv []byte) ([]byte, []byte) {
	for (len(b)-ikeHeader)%aes.BlockSize != 0 {
		b = append(b, 0)
	}
	b[19] = 1 // encrypted
	binary.BigEndian.PutUint32(b[24:], uint32(len(b)))
	cipher.NewCBCEncrypter(s.key, iv).CryptBlocks(b[ikeHeader:], b[ikeHeader:])
	return b, bytes.Clone(b[len(b)-aes.BlockSize:])
}

func (s *ipsec) unseal(b, iv []byte) ([]ikePayload, []byte) {
	body := b[ikeHeader:]
	if b[19]&1 == 0 || len(body) == 0 || len(body)%aes.BlockSize != 0 {
		return nil, iv
	}
	next := bytes.Clone(body[len(body)-aes.BlockSize:])
	plain := make([]byte, len(body))
	cipher.NewCBCDecrypter(s.key, iv).CryptBlocks(plain, body)
	return parsePayloads(b[16], plain), next
}

// startIV is the IV for the first message of an exchange after the first phase.
func (s *ipsec) startIV(id uint32) []byte {
	sum := sha1.Sum(binary.BigEndian.AppendUint32(bytes.Clone(s.iv), id))
	return sum[:aes.BlockSize]
}

// Port 4500 carries both IKE and ESP. Four zero bytes mark IKE.
func (s *ipsec) writeIKE(b []byte) error {
	_, err := s.conn.Write(append(make([]byte, 4, 4+len(b)), b...))
	return err
}

// readIKE returns the next message of an exchange with this relay.
func (s *ipsec) readIKE(exchange byte) ([]byte, error) {
	for {
		n, err := s.conn.Read(s.buf)
		if err != nil {
			return nil, err
		}
		if b := s.ikeMessage(s.buf[:n]); b != nil {
			if b[18] == exchange {
				return b, nil
			}
			if b[18] == ikeInfo && !s.connected {
				return nil, errRefused
			}
		}
	}
}

func (s *ipsec) ikeMessage(b []byte) []byte {
	if len(b) < 4+ikeHeader || binary.BigEndian.Uint32(b) != 0 {
		return nil
	}
	b = b[4:]
	size := int(binary.BigEndian.Uint32(b[24:]))
	if size < ikeHeader || size > len(b) || !bytes.Equal(b[:8], s.cookies[:8]) {
		return nil
	}
	return b[:size]
}

func attribute(kind, val uint16) []byte {
	return binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(nil, 0x8000|kind), val)
}

func lifetime(kind uint16) []byte {
	b := binary.BigEndian.AppendUint16(nil, kind)
	return binary.BigEndian.AppendUint32(append(b, 0, 4), ipsecLifetime)
}

// proposal builds the body of an SA payload with one proposal.
func proposal(proto byte, spi []byte, transform byte, options ...[]byte) []byte {
	var list []byte
	for i, attrs := range options {
		next := byte(3)
		if i == len(options)-1 {
			next = 0
		}
		list = append(list, next, 0)
		list = binary.BigEndian.AppendUint16(list, uint16(8+len(attrs)))
		list = append(list, byte(i+1), transform, 0, 0)
		list = append(list, attrs...)
	}
	b := []byte{0, 0, 0, 1, 0, 0, 0, 1, 0, 0}
	b = binary.BigEndian.AppendUint16(b, uint16(8+len(spi)+len(list)))
	b = append(b, 1, proto, byte(len(spi)), byte(len(options)))
	return append(append(b, spi...), list...)
}

// chosen returns the SPI and an attribute of the transform the relay accepted.
func chosen(sa []byte, kind uint16) (spi []byte, val uint16) {
	r := reader{b: sa}
	r.take(8 + 6)
	size := int(r.u8())
	r.take(1)
	spi = r.take(size)
	r.take(8)
	for !r.bad && len(r.b) >= 4 {
		k, v := r.u16(), r.u16()
		if k&0x8000 == 0 {
			r.take(int(v))
		} else if k == 0x8000|kind {
			return spi, v
		}
	}
	return spi, 0
}

func (s *ipsec) mainMode(r *repeater) error {
	offer := func(group uint16) []byte {
		// AES, 128 bits, SHA1, a pre-shared key, a group and the lifetime
		return bytes.Join([][]byte{attribute(1, 7), attribute(14, 128), attribute(2, 2),
			attribute(3, 1), attribute(4, group), attribute(11, 1), lifetime(12)}, nil)
	}
	sa := proposal(1, nil, 1, offer(14), offer(2))
	first := []ikePayload{{ikeSA, sa}}
	for _, v := range ikeVendors {
		id, _ := hex.DecodeString(v)
		first = append(first, ikePayload{ikeVendor, id})
	}
	if err := r.ask(s.message(ikeMain, 0, first...)); err != nil {
		return err
	}
	var prime *big.Int
	for prime == nil {
		b, err := s.readIKE(ikeMain)
		if err != nil {
			return err
		}
		if body := find(parsePayloads(b[16], b[ikeHeader:]), ikeSA); body != nil {
			_, group := chosen(body, 4)
			if prime = ikeGroups[group]; prime == nil {
				return errors.New("no common algorithm")
			}
			copy(s.cookies[8:], b[8:16])
		}
	}

	size := (prime.BitLen() + 7) / 8
	private, err := rand.Int(rand.Reader, prime)
	if err != nil {
		return err
	}
	public := new(big.Int).Exp(big.NewInt(2), private, prime).FillBytes(make([]byte, size))
	nonce, nat := make([]byte, 20), make([]byte, 2*sha1.Size)
	_, _ = rand.Read(nonce)
	// These should be hashes of both addresses. Wrong ones make the relay see a
	// router in between and use ESP in UDP, the only kind possible here.
	_, _ = rand.Read(nat)
	if err := r.ask(s.message(ikeMain, 0, ikePayload{ikeKE, public}, ikePayload{ikeNonce, nonce},
		ikePayload{ikeNATD, nat[:sha1.Size]}, ikePayload{ikeNATD, nat[sha1.Size:]})); err != nil {
		return err
	}
	var peerPublic, peerNonce []byte
	for peerPublic == nil {
		b, err := s.readIKE(ikeMain)
		if err != nil {
			return err
		}
		p := parsePayloads(b[16], b[ikeHeader:])
		peerPublic, peerNonce = bytes.Clone(find(p, ikeKE)), bytes.Clone(find(p, ikeNonce))
	}
	if len(peerPublic) > size || peerNonce == nil {
		return errors.New("malformed key")
	}
	shared := new(big.Int).Exp(new(big.Int).SetBytes(peerPublic), private, prime).FillBytes(make([]byte, size))

	secret := prf([]byte(ipsecKey), nonce, peerNonce)
	s.keyD = prf(secret, shared, s.cookies[:], []byte{0})
	s.keyA = prf(secret, s.keyD, shared, s.cookies[:], []byte{1})
	keyE := prf(secret, s.keyA, shared, s.cookies[:], []byte{2})
	if s.key, err = aes.NewCipher(keyE[:16]); err != nil {
		return err
	}
	sum := sha1.Sum(append(bytes.Clone(public), peerPublic...))

	id := []byte{1, 0, 0, 0, 0, 0, 0, 0} // an IPv4 address, unspecified
	proof := prf(secret, public, peerPublic, s.cookies[:], sa, id)
	b, iv := s.seal(s.message(ikeMain, 0, ikePayload{ikeID, id}, ikePayload{ikeHash, proof}), sum[:aes.BlockSize])
	if err := r.ask(b); err != nil {
		return err
	}
	for {
		b, err := s.readIKE(ikeMain)
		if err != nil {
			return err
		}
		if b[19]&1 == 0 {
			continue // a repeated message
		}
		p, next := s.unseal(b, iv)
		want := prf(secret, peerPublic, public, s.cookies[8:], s.cookies[:8], sa, find(p, ikeID))
		if !hmac.Equal(find(p, ikeHash), want) {
			return errors.New("the relay has another key")
		}
		s.iv = next
		r.answered()
		return nil
	}
}

func (s *ipsec) quickMode(r *repeater) error {
	var random [8]byte
	_, _ = rand.Read(random[:])
	s.quickID, s.inSPI = binary.BigEndian.Uint32(random[:]), binary.BigEndian.Uint32(random[4:])|1<<16
	spi := binary.BigEndian.AppendUint32(nil, s.inSPI)
	nonce := make([]byte, 20)
	_, _ = rand.Read(nonce)

	offer := func(mode uint16) []byte {
		// the lifetime, ESP in UDP, HMAC-SHA1 and a key of 128 bits
		return bytes.Join([][]byte{attribute(1, 1), lifetime(2), attribute(4, mode), attribute(5, 2), attribute(6, 128)}, nil)
	}
	peer := net.IPv4zero.To4()
	if a, ok := s.conn.RemoteAddr().(*net.UDPAddr); ok && a.IP.To4() != nil {
		peer = a.IP.To4()
	}
	port := []byte{1, 17, 1701 >> 8, 1701 & 0xff} // an IPv4 address, UDP
	payloads := []ikePayload{
		{ikeSA, proposal(3, spi, 12, offer(4), offer(61444))}, // the mode of the RFC and of its draft
		{ikeNonce, nonce},
		{ikeID, append(bytes.Clone(port), 0, 0, 0, 0)},
		{ikeID, append(bytes.Clone(port), peer...)},
	}
	id := binary.BigEndian.AppendUint32(nil, s.quickID)
	hash := prf(s.keyA, id, ikePayloads(payloads...))
	b, iv := s.seal(s.message(ikeQuick, s.quickID, append([]ikePayload{{ikeHash, hash}}, payloads...)...), s.startIV(s.quickID))
	if err := r.ask(b); err != nil {
		return err
	}
	for {
		b, err := s.readIKE(ikeQuick)
		if err != nil {
			return err
		}
		if binary.BigEndian.Uint32(b[20:]) != s.quickID {
			continue
		}
		p, next := s.unseal(b, iv)
		peerSPI, _ := chosen(find(p, ikeSA), 4)
		peerNonce := find(p, ikeNonce)
		if len(peerSPI) != 4 || peerNonce == nil {
			return errors.New("malformed answer")
		}
		if s.in, err = s.espKeys(spi, nonce, peerNonce); err != nil {
			return err
		}
		if s.out, err = s.espKeys(peerSPI, nonce, peerNonce); err != nil {
			return err
		}
		s.outSPI = binary.BigEndian.Uint32(peerSPI)
		done := prf(s.keyA, []byte{0}, id, nonce, peerNonce)
		s.confirm, _ = s.seal(s.message(ikeQuick, s.quickID, ikePayload{ikeHash, done}), next)
		s.connected = true
		r.answered()
		return s.writeIKE(s.confirm)
	}
}

func (s *ipsec) espKeys(spi, nonce, peerNonce []byte) (espKeys, error) {
	k1 := prf(s.keyD, []byte{3}, spi, nonce, peerNonce)
	k2 := prf(s.keyD, k1, []byte{3}, spi, nonce, peerNonce)
	all := append(k1, k2...)
	block, err := aes.NewCipher(all[:16])
	return espKeys{block, all[16:36]}, err
}

const espMAC = 12

// writeUDP sends a packet from port 1701 to port 1701.
func (s *ipsec) writeUDP(payload []byte) error {
	b := make([]byte, 8+aes.BlockSize, 8+aes.BlockSize+8+len(payload)+aes.BlockSize+2+espMAC)
	binary.BigEndian.PutUint32(b, s.outSPI)
	binary.BigEndian.PutUint32(b[4:], s.sequence.Add(1))
	iv := b[8:]
	_, _ = rand.Read(iv)
	b = append(b, 1701>>8, 1701&0xff, 1701>>8, 1701&0xff)
	b = binary.BigEndian.AppendUint16(b, uint16(8+len(payload)))
	b = append(append(b, 0, 0), payload...)
	pad := byte(0)
	for (len(b)-8+2)%aes.BlockSize != 0 {
		pad++
		b = append(b, pad)
	}
	b = append(b, pad, 17)
	cipher.NewCBCEncrypter(s.out.block, iv).CryptBlocks(b[8+aes.BlockSize:], b[8+aes.BlockSize:])
	_, err := s.conn.Write(append(b, prf(s.out.mac, b)[:espMAC]...))
	return err
}

// readUDP returns the payload of the next packet. It answers what the relay
// sends over IKE in between.
func (s *ipsec) readUDP() ([]byte, error) {
	for {
		n, err := s.conn.Read(s.buf)
		if err != nil {
			return nil, err
		}
		b := s.buf[:n]
		if msg := s.ikeMessage(b); msg != nil {
			if err := s.control(msg); err != nil {
				return nil, err
			}
			continue
		}
		const head = 8 + aes.BlockSize
		if len(b) < head+aes.BlockSize+espMAC || (len(b)-head-espMAC)%aes.BlockSize != 0 ||
			binary.BigEndian.Uint32(b) != s.inSPI {
			continue
		}
		b, mac := b[:len(b)-espMAC], b[len(b)-espMAC:]
		if !hmac.Equal(prf(s.in.mac, b)[:espMAC], mac) {
			continue
		}
		body := b[head:]
		cipher.NewCBCDecrypter(s.in.block, b[8:head]).CryptBlocks(body, body)
		end := len(body) - 2 - int(body[len(body)-2])
		if end < 8 || body[len(body)-1] != 17 {
			continue
		}
		return body[8:end], nil
	}
}

func (s *ipsec) control(b []byte) error {
	id := binary.BigEndian.Uint32(b[20:])
	switch b[18] {
	case ikeQuick:
		if id == s.quickID {
			return s.writeIKE(s.confirm)
		}
	case ikeInfo:
		p, _ := s.unseal(b, s.startIV(id))
		if find(p, ikeDelete) != nil {
			return errors.New("the relay ended the session")
		}
		n := bytes.Clone(find(p, ikeNotify))
		if len(n) < 8 || binary.BigEndian.Uint16(n[6:]) != dpdRequest {
			return nil
		}
		binary.BigEndian.PutUint16(n[6:], dpdResponse)
		var random [4]byte
		_, _ = rand.Read(random[:])
		id := binary.BigEndian.Uint32(random[:])
		hash := prf(s.keyA, random[:], ikePayloads(ikePayload{ikeNotify, n}))
		reply, _ := s.seal(s.message(ikeInfo, id, ikePayload{ikeHash, hash}, ikePayload{ikeNotify, n}), s.startIV(id))
		return s.writeIKE(reply)
	}
	return nil
}
