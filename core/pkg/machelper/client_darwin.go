package machelper

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// ErrBusy means that another chori has a VPN session.
var ErrBusy = errors.New("another chori VPN is still running on this Mac")

// Installed reports whether this user has a helper that fits this chori.
func Installed() bool {
	plist, err := os.ReadFile(PlistPath)
	if err != nil {
		return false
	}
	version, users := installedFor(plist)
	_, err = os.Stat(Path)
	return err == nil && version == Version && slices.Contains(users, strconv.Itoa(os.Getuid()))
}

// Ready reports whether this process can run the VPN: the helper is installed,
// and Run started this process, so the firewall will let it out.
func Ready() bool {
	info, err := os.Stat(Path)
	if err != nil {
		return false
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(owner.Gid) == os.Getegid() && Installed()
}

// Client is one VPN session.
type Client struct {
	mu   sync.Mutex
	conn *net.UnixConn
}

func (c *Client) call(req request) (reply, int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: SocketPath, Net: "unix"})
		if err != nil {
			return reply{}, -1, fmt.Errorf("the VPN helper does not answer: %w", err)
		}
		c.conn = conn
	}
	r, fd, err := c.exchange(req)
	switch {
	case err != nil:
		c.conn.Close()
		c.conn = nil
		return r, -1, fmt.Errorf("the VPN helper stopped: %w", err)
	case r.Busy:
		return r, -1, ErrBusy
	case r.Error != "":
		return r, -1, errors.New(r.Error)
	}
	return r, fd, nil
}

func (c *Client) exchange(req request) (reply, int, error) {
	line, err := json.Marshal(req)
	if err != nil {
		return reply{}, -1, err
	}
	// Starting the VPN runs several system tools, which take a while on a busy Mac.
	_ = c.conn.SetDeadline(time.Now().Add(40 * time.Second))
	if _, err := c.conn.Write(append(line, '\n')); err != nil {
		return reply{}, -1, err
	}
	fd := -1
	var got []byte
	for !bytes.HasSuffix(got, []byte("\n")) {
		part, passed, err := receive(c.conn)
		if passed >= 0 {
			fd = passed
		}
		if err != nil {
			if fd >= 0 {
				unix.Close(fd)
			}
			return reply{}, -1, err
		}
		got = append(got, part...)
	}
	var r reply
	err = json.Unmarshal(got, &r)
	return r, fd, err
}

func receive(conn *net.UnixConn) (data []byte, fd int, err error) {
	fd = -1
	raw, err := conn.SyscallConn()
	if err != nil {
		return nil, fd, err
	}
	buf, rights := make([]byte, 4096), make([]byte, unix.CmsgSpace(4))
	var n int
	var failed error
	err = raw.Read(func(socket uintptr) bool {
		// A program that starts right now must not inherit the network card.
		syscall.ForkLock.RLock()
		defer syscall.ForkLock.RUnlock()
		var size int
		n, size, _, _, failed = unix.Recvmsg(int(socket), buf, rights, 0)
		if errors.Is(failed, unix.EAGAIN) || errors.Is(failed, unix.EINTR) {
			return false
		}
		if failed == nil {
			fd = descriptor(rights[:size])
		}
		return true
	})
	if err = errors.Join(err, failed); err != nil {
		return nil, fd, err
	}
	if n == 0 {
		return nil, fd, io.ErrUnexpectedEOF
	}
	return buf[:n], fd, nil
}

func descriptor(oob []byte) int {
	messages, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return -1
	}
	for i := range messages {
		if fds, err := unix.ParseUnixRights(&messages[i]); err == nil && len(fds) > 0 {
			unix.CloseOnExec(fds[0])
			return fds[0]
		}
	}
	return -1
}

// Open creates a network card. The card is gone when its descriptor is closed.
func (c *Client) Open() (fd int, name string, err error) {
	r, fd, err := c.call(request{Op: opOpen})
	if err == nil && fd < 0 {
		err = errors.New("the VPN helper sent no network card")
	}
	return fd, r.Name, err
}

// Start guards the network and sends all traffic into the card of Open.
func (c *Client) Start(dns string) error {
	_, _, err := c.call(request{Op: opStart, DNS: dns})
	return err
}

// Block lets nothing out but chori, also after this process ends.
func (c *Client) Block() error {
	_, _, err := c.call(request{Op: opBlock})
	return err
}

// Release gives the network back and ends the session.
func (c *Client) Release() error {
	_, _, err := c.call(request{Op: opRelease})
	if err == nil {
		c.Close()
	}
	return err
}

// Guarded reports whether an earlier session left the network blocked.
func (c *Client) Guarded() (bool, error) {
	if !guarded() {
		return false, nil
	}
	r, _, err := c.call(request{Op: opState})
	return r.Guarded, err
}

// Close ends the connection. A running VPN turns into a block.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
}
