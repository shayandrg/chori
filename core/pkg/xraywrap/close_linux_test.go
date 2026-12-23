//go:build linux && !android

package xraywrap

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xtls/xray-core/core"
)

// TestTunnelCanBeReopened needs root in a network namespace of its own:
// unshare -n env CHORI_NET_TEST=1 ./xraywrap.test -test.run TestTunnelCanBeReopened
func TestTunnelCanBeReopened(t *testing.T) {
	if os.Getenv("CHORI_NET_TEST") == "" {
		t.Skip("CHORI_NET_TEST is not set")
	}
	const config = `{"inbounds":[{"protocol":"tun","settings":{"name":"chori0","MTU":1500}}],"outbounds":[{"protocol":"blackhole"}]}`
	for try := range 3 {
		cfg, err := core.LoadConfig("json", strings.NewReader(config))
		if err != nil {
			t.Fatal(err)
		}
		inst, err := core.New(cfg)
		if err != nil {
			t.Fatalf("session %d: %v", try+1, err)
		}
		if err := inst.Start(); err != nil {
			t.Fatalf("session %d: %v", try+1, err)
		}
		if err := CloseInstance(inst); err != nil {
			t.Fatal(err)
		}
		if _, err := net.InterfaceByName("chori0"); err == nil {
			t.Errorf("session %d left its interface behind", try+1)
		}
	}
	fds, _ := filepath.Glob("/proc/self/fd/*")
	for _, fd := range fds {
		if target, _ := os.Readlink(fd); target == "/dev/net/tun" {
			t.Errorf("%s still holds the tunnel", fd)
		}
	}
}
