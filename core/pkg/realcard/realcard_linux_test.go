//go:build linux && !android

package realcard

import (
	"net"
	"os"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func markOf(t *testing.T, c syscall.RawConn) int {
	t.Helper()
	got := -1
	if err := c.Control(func(fd uintptr) {
		got, _ = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_MARK)
	}); err != nil {
		t.Fatal(err)
	}
	return got
}

func dialMarked(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	d := net.Dialer{Timeout: 5 * time.Second, Control: Control}
	conn, err := d.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	raw, _ := conn.(*net.TCPConn).SyscallConn()
	return markOf(t, raw)
}

func TestControlWithoutAServiceStillDials(t *testing.T) {
	t.Cleanup(func() { UseMarker(Marker{}) })
	if Marking() || dialMarked(t) != 0 {
		t.Fatal("marked without a marker")
	}
	UseMarker(Marker{Address: "@chori-nobody", Token: "x"})
	if !Marking() || dialMarked(t) != 0 {
		t.Fatal("want an unmarked socket when the service is gone")
	}
}

func TestSocketsAreMarkedByTheOtherSide(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("setting a mark needs CAP_NET_ADMIN")
	}
	t.Cleanup(func() { UseMarker(Marker{}) })
	marker, err := ShareMarker(255)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := ShareMarker(255); again != marker {
		t.Fatal("a second request got another marker")
	}
	UseMarker(Marker{Address: marker.Address, Token: "0000000000000000000000000000000000000000000000000000000000000000"})
	if got := dialMarked(t); got != 0 {
		t.Fatalf("a wrong token got mark %d", got)
	}
	UseMarker(marker)
	for range 3 {
		if got := dialMarked(t); got != 255 {
			t.Fatalf("mark = %d", got)
		}
	}
}
