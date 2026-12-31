//go:build linux && !android

package assist

import (
	"net"
	"net/netip"
	"os"
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
	"golang.org/x/sys/unix"
)

func TestServiceAsksTheUsersCore(t *testing.T) {
	ln, err := net.Listen("unix", address(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	go serve(ln, func(cfg *model.RoutingConfig) *model.RoutingConfig {
		next := *cfg
		next.PresetID = "expanded"
		return &next
	})
	app := &unix.Ucred{Pid: int32(os.Getpid()), Uid: uint32(os.Getuid())}
	old := caller
	caller = func() *unix.Ucred { return app }
	defer func() { caller = old }()

	cfg, err := Rules(&model.RoutingConfig{}, nil)
	if err != nil || cfg.PresetID != "expanded" {
		t.Fatalf("got %+v, %v", cfg, err)
	}
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	conn, err := net.Dial("tcp", server.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	from, to := conn.LocalAddr().(*net.TCPAddr).AddrPort(), server.Addr().(*net.TCPAddr).AddrPort()
	self, _ := os.Executable()
	if s, err := Program("tcp", from, to); err != nil || s.Path != self || len(s.StartedBy) == 0 {
		t.Errorf("got %+v, %v", s, err)
	}
	if !forwards() {
		if _, err := Program("tcp", from, netip.MustParseAddrPort("192.0.2.1:1")); err == nil {
			t.Error("a connection without a program was let through")
		}
	}

	app.Uid++
	if _, err := Program("tcp", from, to); err == nil {
		t.Error("an answer from another user was accepted")
	}
	app.Uid--
	ln.Close()
	if _, err := Program("tcp", from, to); err == nil {
		t.Error("a connection was let through without an answer")
	}
}
