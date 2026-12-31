package vpngate

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"time"
)

// SSTP control messages.
const (
	sstpConnectRequest = 1
	sstpConnectAck     = 2
	sstpConnected      = 4
	sstpAbort          = 5
	sstpDisconnect     = 6
	sstpEchoRequest    = 8
	sstpEchoResponse   = 9
)

type sstp struct {
	conn  *tls.Conn
	r     *bufio.Reader
	nonce []byte

	mu   sync.Mutex // guards writes
	once sync.Once
	stop chan struct{}
}

// openSSTP runs PPP over HTTPS, as built into Windows.
func openSSTP(ctx context.Context, raw net.Conn, e Endpoint) (link, error) {
	conn, err := tlsClient(ctx, raw)
	if err != nil {
		return nil, err
	}
	s := &sstp{conn: conn, r: bufio.NewReaderSize(conn, 64<<10), stop: make(chan struct{})}
	if err := s.handshake(e); err != nil {
		return nil, fmt.Errorf("SSTP: %w", err)
	}
	p, err := newPPPLink(s, streamMTU)
	if err != nil {
		return nil, fmt.Errorf("SSTP: %w", err)
	}
	if err := s.bind(); err != nil {
		p.Close()
		return nil, fmt.Errorf("SSTP: %w", err)
	}
	go s.keepAlive()
	return p, nil
}

func (s *sstp) handshake(e Endpoint) error {
	var id [16]byte
	_, _ = rand.Read(id[:])
	_, err := fmt.Fprintf(s.conn, "SSTP_DUPLEX_POST /sra_{BA195980-CD49-458b-9E23-C84EE0ADCD75}/ HTTP/1.1\r\n"+
		"Host: %s\r\nContent-Length: 18446744073709551615\r\nSSTPCORRELATIONID: {%X-%X-%X-%X-%X}\r\n\r\n",
		e.Host, id[:4], id[4:6], id[6:8], id[8:10], id[10:])
	if err != nil {
		return err
	}
	// net/http refuses the length in this reply, which stands for endless.
	reply := textproto.NewReader(s.r)
	status, err := reply.ReadLine()
	if err != nil {
		return err
	}
	if _, code, _ := strings.Cut(status, " "); !strings.HasPrefix(code, "200") {
		return fmt.Errorf("unexpected reply %q", status)
	}
	if _, err := reply.ReadMIMEHeader(); err != nil {
		return err
	}
	// Attribute 1 names the protocol inside, 1 being PPP.
	if err := s.control(sstpConnectRequest, 1, []byte{0, 1}); err != nil {
		return err
	}
	buf := make([]byte, 4096)
	kind, body, err := s.packet(buf)
	if err != nil {
		return err
	}
	// The acknowledgement holds one attribute: a header of four bytes, three
	// reserved ones, a bit mask of hashes and the nonce.
	if kind != sstpConnectAck || len(body) < 2+4+4+32 {
		return errors.New("the relay refused the call")
	}
	s.nonce = append([]byte(nil), body[2+4+4:][:32]...)
	return nil
}

// bind sends the message that ends the handshake. It ties the login to the TLS
// certificate with a key from the login. SoftEther does not check it, so the
// key is left at zero, the value for logins that have none.
func (s *sstp) bind() error {
	certs := s.conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return errors.New("no certificate")
	}
	hash := sha256.Sum256(certs[0].Raw)
	attr := append([]byte{0, 0, 0, 2}, s.nonce...)
	attr = append(append(attr, hash[:]...), make([]byte, 32)...)
	msg := sstpControl(sstpConnected, 3, attr)
	key := make([]byte, 32)
	seed := hmac.New(sha256.New, key)
	seed.Write([]byte("SSTP inner method derived CMK\x20\x00\x01"))
	mac := hmac.New(sha256.New, seed.Sum(nil))
	mac.Write(msg)
	copy(msg[len(msg)-32:], mac.Sum(nil))
	return s.write(msg)
}

func sstpControl(kind uint16, attr byte, val []byte) []byte {
	size := 8
	if attr != 0 {
		size += 4 + len(val)
	}
	b := []byte{0x10, 1}
	b = binary.BigEndian.AppendUint16(b, uint16(size))
	b = binary.BigEndian.AppendUint16(b, kind)
	if attr == 0 {
		return append(b, 0, 0)
	}
	b = append(b, 0, 1, 0, attr)
	b = binary.BigEndian.AppendUint16(b, uint16(4+len(val)))
	return append(b, val...)
}

func (s *sstp) control(kind uint16, attr byte, val []byte) error {
	return s.write(sstpControl(kind, attr, val))
}

// packet reads one packet. kind is zero for data, and the rest starts with the
// number of attributes for control messages.
func (s *sstp) packet(buf []byte) (kind uint16, body []byte, err error) {
	var head [4]byte
	if _, err := io.ReadFull(s.r, head[:]); err != nil {
		return 0, nil, err
	}
	size := int(binary.BigEndian.Uint16(head[2:])&0xfff) - 4
	if head[0] != 0x10 || size < 0 || size > len(buf) {
		return 0, nil, errors.New("malformed packet")
	}
	body = buf[:size]
	if _, err := io.ReadFull(s.r, body); err != nil {
		return 0, nil, err
	}
	if head[1]&1 == 0 {
		return 0, body, nil
	}
	if size < 4 {
		return 0, nil, errors.New("malformed control packet")
	}
	return binary.BigEndian.Uint16(body), body[2:], nil
}

func (s *sstp) readPPP(buf []byte) (int, error) {
	for {
		select {
		case <-s.stop:
			return 0, net.ErrClosed
		default:
		}
		kind, body, err := s.packet(buf)
		if err != nil {
			return 0, err
		}
		switch kind {
		case 0:
			return len(body), nil
		case sstpEchoRequest:
			err = s.control(sstpEchoResponse, 0, nil)
		case sstpAbort, sstpDisconnect:
			err = errors.New("the relay ended the session")
		}
		if err != nil {
			return 0, err
		}
	}
}

func (s *sstp) writePPP(frames ...[]byte) error {
	var b []byte
	for _, f := range frames {
		b = binary.BigEndian.AppendUint16(append(b, 0x10, 0), uint16(4+len(f)))
		b = append(b, f...)
	}
	return s.write(b)
}

func (s *sstp) write(b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.conn.Write(b)
	return err
}

func (s *sstp) keepAlive() {
	t := time.NewTicker(keepalive)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			if s.control(sstpEchoRequest, 0, nil) != nil {
				s.Close()
				return
			}
		}
	}
}

func (s *sstp) Close() error {
	s.once.Do(func() { close(s.stop) })
	return s.conn.Close()
}
