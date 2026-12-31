//go:build linux && !android

// Package realcard keeps chori's own connections out of its VPN.
package realcard

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const markTimeout = time.Second

var (
	sharing sync.Mutex
	shared  Marker
	using   atomic.Pointer[markerClient]
)

// Control marks a socket so that it leaves outside the VPN. Without a marker,
// or if that fails, the socket goes through the VPN.
func Control(_, _ string, c syscall.RawConn) error {
	m := using.Load()
	if m == nil {
		return nil
	}
	return c.Control(func(fd uintptr) { _ = m.mark(int(fd)) })
}

// DownloadControl leaves downloads in the VPN, where fewer sites are blocked.
var DownloadControl func(network, address string, c syscall.RawConn) error

// UseMarker makes Control hand its sockets to m. An empty m ends that.
func UseMarker(m Marker) {
	var next *markerClient
	if m != (Marker{}) {
		next = &markerClient{marker: m}
	}
	if old := using.Swap(next); old != nil {
		old.close()
	}
}

// Marking reports whether sockets are marked, which means that the VPN service
// runs.
func Marking() bool { return using.Load() != nil }

// ShareMarker lets a core without rights mark its sockets, which only the VPN
// service may do. It answers until this process ends.
func ShareMarker(mark int) (Marker, error) {
	sharing.Lock()
	defer sharing.Unlock()
	if shared != (Marker{}) {
		return shared, nil
	}
	id := rand.Text()
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	// The service cannot write where the app can read, so the name is abstract.
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: "@chori-" + id, Net: "unix"})
	if err != nil {
		return Marker{}, err
	}
	shared = Marker{Address: "@chori-" + id, Token: hex.EncodeToString(secret)}
	go func() {
		for {
			conn, err := ln.AcceptUnix()
			if err != nil {
				return
			}
			go serveMarks(conn, shared.Token, mark)
		}
	}()
	return shared, nil
}

func serveMarks(conn *net.UnixConn, token string, mark int) {
	defer conn.Close()
	got := make([]byte, len(token))
	_ = conn.SetDeadline(time.Now().Add(markTimeout))
	if _, err := io.ReadFull(conn, got); err != nil || subtle.ConstantTimeCompare(got, []byte(token)) != 1 {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	buf, oob := make([]byte, 1), make([]byte, unix.CmsgSpace(4))
	for {
		n, oobn, _, _, err := conn.ReadMsgUnix(buf, oob)
		if err != nil || n == 0 {
			return
		}
		answer := byte(1)
		if markPassed(oob[:oobn], mark) != nil {
			answer = 0
		}
		if _, err := conn.Write([]byte{answer}); err != nil {
			return
		}
	}
}

func markPassed(oob []byte, mark int) error {
	messages, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return err
	}
	err = errors.New("no socket was passed")
	for i := range messages {
		fds, parseErr := unix.ParseUnixRights(&messages[i])
		if parseErr != nil {
			return parseErr
		}
		for _, fd := range fds {
			err = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_MARK, mark)
			_ = unix.Close(fd)
		}
	}
	return err
}

type markerClient struct {
	marker Marker

	mu   sync.Mutex
	conn *net.UnixConn
}

func (m *markerClient) mark(fd int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.markLocked(fd)
	if err != nil {
		m.closeLocked()
	}
	return err
}

func (m *markerClient) markLocked(fd int) error {
	if m.conn == nil {
		conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: m.marker.Address, Net: "unix"})
		if err != nil {
			return err
		}
		m.conn = conn
		_ = conn.SetDeadline(time.Now().Add(markTimeout))
		if _, err := conn.Write([]byte(m.marker.Token)); err != nil {
			return err
		}
	}
	_ = m.conn.SetDeadline(time.Now().Add(markTimeout))
	if _, _, err := m.conn.WriteMsgUnix([]byte{0}, unix.UnixRights(fd), nil); err != nil {
		return err
	}
	answer := make([]byte, 1)
	if _, err := io.ReadFull(m.conn, answer); err != nil {
		return err
	}
	if answer[0] != 1 {
		return errors.New("the VPN service did not mark the socket")
	}
	return nil
}

func (m *markerClient) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeLocked()
}

func (m *markerClient) closeLocked() {
	if m.conn != nil {
		_ = m.conn.Close()
		m.conn = nil
	}
}
