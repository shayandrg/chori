package vpngate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// OpenVPN packet types.
const (
	ovpnSoftReset   = 3
	ovpnControl     = 4
	ovpnAck         = 5
	ovpnData        = 6
	ovpnClientReset = 7
	ovpnServerReset = 8
)

const (
	ovpnChunk     = 1100 // TLS bytes in one control packet
	ovpnResend    = 1500 * time.Millisecond
	ovpnAskConfig = 3 * time.Second
	ovpnRenew     = 30 * time.Second
	ovpnMaxPacket = 4096
)

var (
	ovpnPing = []byte{0x2a, 0x18, 0x7b, 0xf3, 0x64, 0x1e, 0xb4, 0xcb, 0x07, 0xed, 0x2d, 0x0a, 0x98, 0x1f, 0xc7, 0x48}

	errOVPNPacket = errors.New("OpenVPN: malformed packet")
)

// openVPN is a client for the cipher every relay is set to: AES-128-CBC with
// SHA1. TLS runs inside a control channel and yields the keys for the data.
type openVPN struct {
	conn   net.Conn
	r      *bufio.Reader // TCP only, where packets have a length in front
	id     [8]byte
	peer   [8]byte
	cfg    linkConfig
	data   chan []byte
	keys   [8]atomic.Pointer[ovpnKeys] // by key number
	sendID atomic.Uint32               // number of the key to send with

	writeMu  sync.Mutex
	mu       sync.Mutex
	channels [8]*ovpnChannel
	done     chan struct{}
	once     sync.Once
	err      error // why it closed, set before done
}

func openOpenVPN(ctx context.Context, conn net.Conn, e Endpoint) (link, error) {
	v := &openVPN{conn: conn, data: make(chan []byte, 256), done: make(chan struct{}), cfg: linkConfig{mtu: datagramMTU}}
	if e.Method == OpenVPNTCP {
		v.r = bufio.NewReaderSize(conn, 64<<10)
		v.cfg.mtu = streamMTU
	}
	_, _ = rand.Read(v.id[:])
	go v.receive()
	if err := v.start(ctx); err != nil {
		v.fail(err)
		return nil, fmt.Errorf("OpenVPN: %w", v.err)
	}
	go v.keepAlive()
	return v, nil
}

func (v *openVPN) start(ctx context.Context) error {
	c := v.channel(0)
	if err := c.send(ovpnClientReset, nil); err != nil {
		return err
	}
	select {
	case <-c.open:
	case <-v.done:
		return v.err
	}
	conn, err := v.negotiate(ctx, c)
	if err != nil {
		return err
	}
	return v.configure(conn)
}

func (v *openVPN) config() linkConfig { return v.cfg }

func (v *openVPN) Close() error {
	v.fail(net.ErrClosed)
	return nil
}

func (v *openVPN) fail(err error) {
	v.once.Do(func() {
		v.err = err
		close(v.done)
		v.conn.Close()
	})
}

func (v *openVPN) Read(buf []byte) (int, error) {
	select {
	case b := <-v.data:
		return copy(buf, b), nil
	case <-v.done:
		return 0, v.err
	}
}

func (v *openVPN) Write(packets ...[]byte) error {
	id := byte(v.sendID.Load())
	keys := v.keys[id].Load()
	sealed := make([][]byte, len(packets))
	for i, p := range packets {
		sealed[i] = keys.seal(id, p)
	}
	return v.writePacket(sealed...)
}

func (v *openVPN) keepAlive() {
	t := time.NewTicker(keepalive)
	defer t.Stop()
	for {
		select {
		case <-v.done:
			return
		case <-t.C:
			_ = v.Write(ovpnPing)
		}
	}
}

func (v *openVPN) writePacket(packets ...[]byte) error {
	if v.r != nil {
		var b []byte
		for _, p := range packets {
			b = append(binary.BigEndian.AppendUint16(b, uint16(len(p))), p...)
		}
		packets = [][]byte{b}
	}
	v.writeMu.Lock()
	defer v.writeMu.Unlock()
	for _, p := range packets {
		if _, err := v.conn.Write(p); err != nil {
			return err
		}
	}
	return nil
}

func (v *openVPN) readPacket(buf []byte) ([]byte, error) {
	if v.r == nil {
		n, err := v.conn.Read(buf)
		return buf[:n], err
	}
	var size [2]byte
	if _, err := io.ReadFull(v.r, size[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(size[:]))
	if n == 0 || n > len(buf) {
		return nil, errOVPNPacket
	}
	_, err := io.ReadFull(v.r, buf[:n])
	return buf[:n], err
}

func (v *openVPN) receive() {
	buf := make([]byte, ovpnMaxPacket)
	for {
		b, err := v.readPacket(buf)
		if err != nil {
			v.fail(err)
			return
		}
		if len(b) == 0 {
			continue
		}
		op, key := b[0]>>3, b[0]&7
		if op != ovpnData {
			v.control(op, key, b[1:])
			continue
		}
		k := v.keys[key].Load()
		if k == nil {
			continue
		}
		packet := k.open(b[1:])
		if packet == nil || bytes.Equal(packet, ovpnPing) {
			continue
		}
		select {
		case v.data <- packet:
		case <-v.done:
			return
		}
	}
}

func (v *openVPN) channel(id byte) *ovpnChannel {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.channels[id] == nil {
		v.channels[id] = &ovpnChannel{
			v: v, id: id, open: make(chan struct{}), in: make(chan []byte, 256),
			waiting: map[uint32]chan struct{}{}, early: map[uint32][]byte{},
		}
	}
	return v.channels[id]
}

func (v *openVPN) control(op, key byte, b []byte) {
	r := reader{b: b}
	from := r.take(8)
	acks := make([]uint32, r.u8())
	for i := range acks {
		acks[i] = r.u32()
	}
	if len(acks) > 0 && !bytes.Equal(r.take(8), v.id[:]) || r.bad {
		return
	}
	var fresh bool
	switch op {
	case ovpnServerReset:
		v.mu.Lock()
		if v.peer == [8]byte{} {
			v.peer = [8]byte(from)
		}
		v.mu.Unlock()
	case ovpnSoftReset:
		// The relay wants new keys. They get the next key number.
		v.mu.Lock()
		if old := v.channels[key]; old == nil || old.established.Load() && uint32(key) != v.sendID.Load() {
			v.channels[key], fresh = nil, true
		}
		v.mu.Unlock()
	}
	c := v.channel(key)
	for _, id := range acks {
		c.acked(id)
	}
	if op == ovpnAck {
		return
	}
	id := r.u32()
	if r.bad {
		return
	}
	ack := v.controlPacket(ovpnAck, key, []uint32{id})
	_ = v.writePacket(ack)
	c.receive(op, id, bytes.Clone(r.b))
	if fresh {
		go v.renew(c)
	}
}

// renew negotiates new keys while the old ones still carry data.
func (v *openVPN) renew(c *ovpnChannel) {
	ctx, cancel := context.WithTimeout(context.Background(), ovpnRenew)
	defer cancel()
	// Nothing but the end of the link interrupts a wait on a control channel.
	stop := context.AfterFunc(ctx, func() { v.fail(errors.New("renew keys: no answer")) })
	defer stop()
	err := c.send(ovpnSoftReset, nil)
	if err == nil {
		_, err = v.negotiate(ctx, c)
	}
	if err != nil {
		v.fail(fmt.Errorf("renew keys: %w", err))
	}
}

func (v *openVPN) controlPacket(op, key byte, acks []uint32) []byte {
	b := append([]byte{op<<3 | key}, v.id[:]...)
	b = append(b, byte(len(acks)))
	for _, id := range acks {
		b = binary.BigEndian.AppendUint32(b, id)
	}
	if len(acks) > 0 {
		v.mu.Lock()
		b = append(b, v.peer[:]...)
		v.mu.Unlock()
	}
	return b
}

// negotiate runs TLS over a control channel and installs the keys from it.
func (v *openVPN) negotiate(ctx context.Context, c *ovpnChannel) (*tls.Conn, error) {
	cfg := relayTLS()
	// Post-quantum keys would spread the first message over several packets.
	cfg.CurvePreferences = []tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521}
	conn := tls.Client(c, cfg)
	if err := conn.HandshakeContext(ctx); err != nil {
		return nil, fmt.Errorf("TLS: %w", err)
	}

	var secret [48 + 32 + 32]byte // a master secret and two random values
	_, _ = rand.Read(secret[:])
	msg := append([]byte{0, 0, 0, 0, 2}, secret[:]...)
	proto := "UDPv4"
	if v.r != nil {
		proto = "TCPv4_CLIENT"
	}
	for _, s := range []string{
		"V4,dev-type tun,link-mtu 1500,tun-mtu 1500,proto " + proto + ",cipher AES-128-CBC,auth SHA1,keysize 128,key-method 2,tls-client",
		userName, password, "",
	} {
		msg = binary.BigEndian.AppendUint16(msg, uint16(len(s)+1))
		msg = append(append(msg, s...), 0)
	}
	if _, err := conn.Write(msg); err != nil {
		return nil, err
	}

	var reply [5 + 32 + 32]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return nil, fmt.Errorf("keys: %w", err)
	}
	if reply[4] != 2 {
		return nil, errors.New("keys: unknown method")
	}
	for i := range 4 { // options, user, password and peer info
		var size [2]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return nil, fmt.Errorf("keys: field %d: %w", i, err)
		}
		if _, err := io.CopyN(io.Discard, conn, int64(binary.BigEndian.Uint16(size[:]))); err != nil {
			return nil, fmt.Errorf("keys: field %d: %w", i, err)
		}
	}
	v.mu.Lock()
	peer := v.peer
	v.mu.Unlock()
	master := tls10PRF(secret[:48], "OpenVPN master secret", 48, secret[48:80], reply[5:37])
	keys := tls10PRF(master, "OpenVPN key expansion", 256, secret[80:], reply[37:], v.id[:], peer[:])
	v.keys[c.id].Store(newOVPNKeys(keys))
	v.sendID.Store(uint32(c.id))
	c.established.Store(true)
	return conn, nil
}

// configure asks for the address. The relay answers when its own DHCP is done.
func (v *openVPN) configure(conn *tls.Conn) error {
	answered := make(chan struct{})
	defer close(answered)
	go func() {
		for {
			if _, err := conn.Write([]byte("PUSH_REQUEST\x00")); err != nil {
				return
			}
			select {
			case <-answered:
				return
			case <-v.done:
				return
			case <-time.After(ovpnAskConfig):
			}
		}
	}()
	r := bufio.NewReader(conn)
	for {
		msg, err := r.ReadString(0)
		if err != nil {
			return fmt.Errorf("configuration: %w", err)
		}
		if strings.HasPrefix(msg, "AUTH_FAILED") {
			return errRefused
		}
		if !strings.HasPrefix(msg, "PUSH_REPLY") {
			continue
		}
		more := false
		for _, option := range strings.Split(strings.TrimSuffix(msg, "\x00"), ",") {
			f := strings.Fields(option)
			switch {
			case len(f) >= 2 && f[0] == "ifconfig":
				v.cfg.addr, _ = netip.ParseAddr(f[1])
			case len(f) == 3 && f[0] == "dhcp-option" && f[1] == "DNS":
				if a, err := netip.ParseAddr(f[2]); err == nil && a.Is4() {
					v.cfg.dns = append(v.cfg.dns, a)
				}
			case option == "push-continuation 2":
				more = true
			}
		}
		if more {
			continue
		}
		if !v.cfg.addr.Is4() {
			return errors.New("the relay gave no address")
		}
		return nil
	}
}

// ovpnChannel is a reliable stream of control packets, for TLS to run over.
type ovpnChannel struct {
	v           *openVPN
	id          byte
	open        chan struct{} // closed when the relay answered the reset
	established atomic.Bool
	in          chan []byte
	rest        []byte

	sendMu sync.Mutex
	next   uint32 // to send

	mu      sync.Mutex
	waiting map[uint32]chan struct{} // unacknowledged packets
	expect  uint32                   // to receive
	early   map[uint32][]byte
}

// send delivers one packet. The relay skips over a missing packet instead of
// waiting for it, so over UDP each one has to be acknowledged before the next.
func (c *ovpnChannel) send(op byte, payload []byte) error {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	id := c.next
	c.next++
	b := c.v.controlPacket(op, c.id, nil)
	b = append(binary.BigEndian.AppendUint32(b, id), payload...)
	if c.v.r != nil {
		return c.v.writePacket(b)
	}
	acked := make(chan struct{})
	c.mu.Lock()
	c.waiting[id] = acked
	c.mu.Unlock()
	for {
		if err := c.v.writePacket(b); err != nil {
			return err
		}
		select {
		case <-acked:
			return nil
		case <-c.v.done:
			return c.v.err
		case <-time.After(ovpnResend):
		}
	}
}

func (c *ovpnChannel) acked(id uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch := c.waiting[id]; ch != nil {
		close(ch)
		delete(c.waiting, id)
	}
}

func (c *ovpnChannel) receive(op byte, id uint32, payload []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id < c.expect || id > c.expect+64 {
		return
	}
	if op != ovpnControl {
		payload = nil
	}
	c.early[id] = payload
	for {
		b, ok := c.early[c.expect]
		if !ok {
			return
		}
		delete(c.early, c.expect)
		if c.expect == 0 {
			close(c.open)
		}
		c.expect++
		if len(b) == 0 {
			continue
		}
		select {
		case c.in <- b:
		default:
			c.v.fail(errors.New("control channel overflow"))
			return
		}
	}
}

func (c *ovpnChannel) Read(b []byte) (int, error) {
	if len(c.rest) == 0 {
		select {
		case c.rest = <-c.in:
		case <-c.v.done:
			return 0, c.v.err
		}
	}
	n := copy(b, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}

func (c *ovpnChannel) Write(b []byte) (int, error) {
	for sent := 0; sent < len(b); {
		n := min(len(b)-sent, ovpnChunk)
		if err := c.send(ovpnControl, b[sent:sent+n]); err != nil {
			return sent, err
		}
		sent += n
	}
	return len(b), nil
}

func (c *ovpnChannel) Close() error                     { return nil }
func (c *ovpnChannel) LocalAddr() net.Addr              { return c.v.conn.LocalAddr() }
func (c *ovpnChannel) RemoteAddr() net.Addr             { return c.v.conn.RemoteAddr() }
func (c *ovpnChannel) SetDeadline(time.Time) error      { return nil }
func (c *ovpnChannel) SetReadDeadline(time.Time) error  { return nil }
func (c *ovpnChannel) SetWriteDeadline(time.Time) error { return nil }

// ovpnKeys protects data packets: a packet number and the IP packet, encrypted,
// with a MAC in front.
type ovpnKeys struct {
	encrypt, decrypt cipher.Block
	sendMAC, recvMAC []byte
	number           atomic.Uint32
}

func newOVPNKeys(b []byte) *ovpnKeys {
	encrypt, err := aes.NewCipher(b[:16])
	if err != nil {
		panic(err) // the size is fixed
	}
	decrypt, err := aes.NewCipher(b[128:144])
	if err != nil {
		panic(err)
	}
	return &ovpnKeys{encrypt: encrypt, decrypt: decrypt, sendMAC: b[64:84], recvMAC: b[192:212]}
}

const ovpnHead = 1 + sha1.Size + aes.BlockSize

func (k *ovpnKeys) seal(id byte, payload []byte) []byte {
	size := 4 + len(payload)
	pad := aes.BlockSize - size%aes.BlockSize
	b := make([]byte, ovpnHead, ovpnHead+size+pad)
	b[0] = ovpnData<<3 | id
	iv := b[1+sha1.Size:]
	_, _ = rand.Read(iv)
	b = binary.BigEndian.AppendUint32(b, k.number.Add(1))
	b = append(b, payload...)
	b = append(b, bytes.Repeat([]byte{byte(pad)}, pad)...)
	cipher.NewCBCEncrypter(k.encrypt, iv).CryptBlocks(b[ovpnHead:], b[ovpnHead:])
	mac := hmac.New(sha1.New, k.sendMAC)
	mac.Write(b[1+sha1.Size:])
	mac.Sum(b[1:1])
	return b
}

// open returns the IP packet, or nil if b was not made with these keys.
func (k *ovpnKeys) open(b []byte) []byte {
	if len(b) < sha1.Size+2*aes.BlockSize || (len(b)-sha1.Size)%aes.BlockSize != 0 {
		return nil
	}
	mac := hmac.New(sha1.New, k.recvMAC)
	mac.Write(b[sha1.Size:])
	if !hmac.Equal(mac.Sum(nil), b[:sha1.Size]) {
		return nil
	}
	iv, body := b[sha1.Size:][:aes.BlockSize], b[sha1.Size+aes.BlockSize:]
	out := make([]byte, len(body))
	cipher.NewCBCDecrypter(k.decrypt, iv).CryptBlocks(out, body)
	pad := int(out[len(out)-1])
	if pad == 0 || pad > aes.BlockSize || len(out) < 4+pad {
		return nil
	}
	return out[4 : len(out)-pad]
}

// tls10PRF is the key derivation of TLS 1.0, which OpenVPN uses for its own keys.
func tls10PRF(secret []byte, label string, size int, seeds ...[]byte) []byte {
	seed := append([]byte(label), bytes.Join(seeds, nil)...)
	half := (len(secret) + 1) / 2
	out := make([]byte, size)
	for i, part := range []struct {
		hash func() hash.Hash
		key  []byte
	}{{md5.New, secret[:half]}, {sha1.New, secret[len(secret)-half:]}} {
		mac := hmac.New(part.hash, part.key)
		mac.Write(seed)
		a := mac.Sum(nil)
		for n := 0; n < size; {
			mac.Reset()
			mac.Write(a)
			mac.Write(seed)
			for _, c := range mac.Sum(nil) {
				if n == size {
					break
				}
				if i == 0 {
					out[n] = c
				} else {
					out[n] ^= c
				}
				n++
			}
			mac.Reset()
			mac.Write(a)
			a = mac.Sum(nil)
		}
	}
	return out
}
