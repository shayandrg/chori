package vpngate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	clientName  = "SoftEther VPN Client"
	clientVer   = 443
	clientBuild = 9799

	keepaliveMark = 0xffffffff
	maxFrame      = 1600
	maxControl    = 1 << 20
)

// tlsClient starts TLS with a relay. Relays use self-signed certificates and
// some still run very old versions, so nothing is verified: what a relay
// carries for chori is encrypted again up to the exit server.
func tlsClient(ctx context.Context, conn net.Conn) (*tls.Conn, error) {
	tc := tls.Client(conn, relayTLS())
	if err := tc.HandshakeContext(ctx); err != nil {
		return nil, fmt.Errorf("TLS: %w", err)
	}
	return tc, nil
}

func relayTLS() *tls.Config {
	var suites []uint16
	for _, list := range [][]*tls.CipherSuite{tls.CipherSuites(), tls.InsecureCipherSuites()} {
		for _, s := range list {
			suites = append(suites, s.ID)
		}
	}
	return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10, CipherSuites: suites}
}

// openSoftEther logs in with SoftEther's own protocol. The session is a virtual
// Ethernet cable, so etherLink runs DHCP and ARP on top of it.
func openSoftEther(ctx context.Context, raw net.Conn, e Endpoint) (link, error) {
	conn, err := tlsClient(ctx, raw)
	if err != nil {
		return nil, err
	}
	s := &softEther{conn: conn, r: bufio.NewReaderSize(conn, 64<<10), stop: make(chan struct{})}
	if err := s.login(e); err != nil {
		return nil, err
	}
	l, err := newEtherLink(s)
	if err != nil {
		return nil, err
	}
	go s.keepAlive()
	return l, nil
}

type softEther struct {
	conn    *tls.Conn
	r       *bufio.Reader
	pending uint32 // frames left in the batch being read

	mu   sync.Mutex // guards writes
	once sync.Once
	stop chan struct{}
}

func (s *softEther) login(e Endpoint) error {
	// The server treats a connection as a VPN client after this request.
	hello, err := s.request(e, "/vpnsvc/connect.cgi", "image/jpeg", []byte("VPNCONNECT"))
	if err != nil {
		return fmt.Errorf("SoftEther hello: %w", err)
	}
	challenge := hello.data("random")
	if len(challenge) != 20 {
		return errors.New("SoftEther hello: no challenge")
	}
	id := make([]byte, 20)
	_, _ = rand.Read(id)
	hashed := sha0([]byte(password + strings.ToUpper(userName)))
	secure := sha0(append(hashed[:], challenge...))

	// Names have to differ in more than case, or the server drops the message.
	var p pack
	p.add("method", "login")
	p.add("hubname", hubName)
	p.add("username", userName)
	p.add("authtype", 1) // password
	p.add("secure_password", secure[:])
	p.add("client_str", clientName)
	p.add("client_ver", clientVer)
	p.add("client_build", clientBuild)
	p.add("protocol", 0) // TCP
	p.add("hello", clientName)
	p.add("version", clientVer)
	p.add("build", clientBuild)
	p.add("client_id", 0)
	p.add("max_connection", 1)
	p.add("use_encrypt", true)
	p.add("use_compress", false)
	p.add("half_connection", false)
	p.add("require_bridge_routing_mode", false)
	p.add("require_monitor_mode", false)
	p.add("qos", false)
	p.add("unique_id", id)
	p.add("ClientProductName", clientName)
	p.add("ClientOsName", "Windows 10")
	p.add("ClientOsVer", "10.0")
	p.add("ClientHostname", "PC")
	p.add("ServerHostname", e.IP)
	p.add("UniqueId", id[:16])
	p.add("ClientProductVer", clientVer)
	p.add("ClientProductBuild", clientBuild)
	p.add("pencore", make([]byte, mrand.IntN(1000))) // hides the length
	welcome, err := s.request(e, "/vpnsvc/vpn.cgi", "application/octet-stream", p.marshal())
	if err != nil {
		return fmt.Errorf("SoftEther login: %w", err)
	}
	if code := welcome.int("error"); code != 0 {
		return fmt.Errorf("SoftEther login: refused with error %d", code)
	}
	if len(welcome.data("session_key")) == 0 {
		return errors.New("SoftEther login: no session")
	}
	return nil
}

func (s *softEther) request(e Endpoint, path, kind string, body []byte) (pack, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "POST %s HTTP/1.1\r\nHost: %s\r\nContent-Type: %s\r\nConnection: Keep-Alive\r\nContent-Length: %d\r\n\r\n",
		path, e.IP, kind, len(body))
	b.Write(body)
	if _, err := s.conn.Write(b.Bytes()); err != nil {
		return nil, err
	}
	resp, err := http.ReadResponse(s.r, &http.Request{Method: http.MethodPost})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxControl))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return parsePack(raw)
}

// readFrame returns the next Ethernet frame. Frames come in batches: a count,
// then a length and the bytes of each. A count of all ones is a keepalive.
func (s *softEther) readFrame(buf []byte) (int, error) {
	for {
		n, err := s.u32()
		if err != nil {
			return 0, err
		}
		if s.pending == 0 {
			if n != keepaliveMark {
				s.pending = n
				continue
			}
			if n, err = s.u32(); err != nil {
				return 0, err
			}
		} else {
			s.pending--
			if n <= uint32(len(buf)) {
				return io.ReadFull(s.r, buf[:n])
			}
		}
		if n > maxControl {
			return 0, errors.New("SoftEther: lost the frame boundary")
		}
		if _, err := s.r.Discard(int(n)); err != nil {
			return 0, err
		}
	}
}

func (s *softEther) u32() (uint32, error) {
	var b [4]byte
	_, err := io.ReadFull(s.r, b[:])
	return binary.BigEndian.Uint32(b[:]), err
}

func (s *softEther) writeFrame(frames ...[]byte) error {
	b := binary.BigEndian.AppendUint32(make([]byte, 0, 4+len(frames)*maxFrame), uint32(len(frames)))
	for _, f := range frames {
		b = append(binary.BigEndian.AppendUint32(b, uint32(len(f))), f...)
	}
	return s.write(b)
}

func (s *softEther) write(b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.Write(b)
	return err
}

func (s *softEther) keepAlive() {
	t := time.NewTicker(10 * time.Second) // a session here lasts 30 without one
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
		}
		b := make([]byte, 8+16+mrand.IntN(400))
		_, _ = rand.Read(b[8:])
		binary.BigEndian.PutUint32(b, keepaliveMark)
		binary.BigEndian.PutUint32(b[4:], uint32(len(b)-8))
		if s.write(b) != nil {
			s.Close()
			return
		}
	}
}

func (s *softEther) Close() error {
	s.once.Do(func() { close(s.stop) })
	return s.conn.Close()
}

// sha0 is SHA-1 before its message schedule was corrected. SoftEther still
// hashes passwords with it.
func sha0(msg []byte) [20]byte {
	size := uint64(len(msg)) * 8
	msg = append(bytes.Clone(msg), 0x80)
	for len(msg)%64 != 56 {
		msg = append(msg, 0)
	}
	msg = binary.BigEndian.AppendUint64(msg, size)
	h := [5]uint32{0x67452301, 0xefcdab89, 0x98badcfe, 0x10325476, 0xc3d2e1f0}
	var w [80]uint32
	for ; len(msg) > 0; msg = msg[64:] {
		for i := range w {
			if i < 16 {
				w[i] = binary.BigEndian.Uint32(msg[4*i:])
			} else {
				w[i] = w[i-3] ^ w[i-8] ^ w[i-14] ^ w[i-16]
			}
		}
		a, b, c, d, e := h[0], h[1], h[2], h[3], h[4]
		for i, word := range w {
			var f, k uint32
			switch {
			case i < 20:
				f, k = b&c|^b&d, 0x5a827999
			case i < 40:
				f, k = b^c^d, 0x6ed9eba1
			case i < 60:
				f, k = b&c|b&d|c&d, 0x8f1bbcdc
			default:
				f, k = b^c^d, 0xca62c1d6
			}
			a, b, c, d, e = bits.RotateLeft32(a, 5)+f+e+k+word, a, bits.RotateLeft32(b, 30), c, d
		}
		for i, v := range [5]uint32{a, b, c, d, e} {
			h[i] += v
		}
	}
	var out [20]byte
	for i, v := range h {
		binary.BigEndian.PutUint32(out[4*i:], v)
	}
	return out
}
