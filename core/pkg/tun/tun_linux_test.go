//go:build linux && !android

package tun

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestGuardStopsDirectTraffic counts the packets that leave a stand-in for the
// physical network. Run it as root in its own namespace: it changes routes.
func TestGuardStopsDirectTraffic(t *testing.T) {
	if os.Getenv("CHORI_NET_TEST") == "" {
		t.Skip("CHORI_NET_TEST is not set")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "resolvectl"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v (%s)", args, err, out)
		}
	}
	run("ip", "link", "set", "lo", "up")
	run("ip", "link", "add", "wan0", "type", "dummy")
	// The kernel's own router requests would count as leaked packets.
	if err := os.WriteFile("/proc/sys/net/ipv6/conf/wan0/router_solicitations", []byte("0"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("ip", "addr", "add", "192.168.1.2/24", "dev", "wan0")
	run("ip", "addr", "add", "2001:db8::2/64", "dev", "wan0", "nodad")
	run("ip", "link", "set", "wan0", "up")
	run("ip", "route", "add", "default", "via", "192.168.1.1")
	run("ip", "route", "add", "default", "via", "2001:db8::1")
	for _, ip := range []string{"192.168.1.1", "2001:db8::1"} {
		run("ip", "neigh", "replace", ip, "lladdr", "02:00:00:00:00:01", "dev", "wan0", "nud", "permanent")
	}

	sent := func() int {
		out, err := exec.Command("ip", "-s", "-j", "link", "show", "wan0").Output()
		if err != nil {
			t.Fatal(err)
		}
		var links []struct {
			Stats struct{ Tx struct{ Packets int } } `json:"stats64"`
		}
		if err := json.Unmarshal(out, &links); err != nil {
			t.Fatal(err)
		}
		return links[0].Stats.Tx.Packets
	}
	// leaves reports whether a packet to addr goes out on the physical network.
	leaves := func(network, addr string, mark int) bool {
		before := sent()
		d := net.Dialer{Timeout: 200 * time.Millisecond, Control: func(_, _ string, c syscall.RawConn) error {
			return c.Control(func(fd uintptr) {
				if mark != 0 {
					_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, mark)
				}
			})
		}}
		if conn, err := d.Dial(network, addr); err == nil {
			_, _ = conn.Write([]byte("x"))
			conn.Close()
		}
		return sent() > before
	}
	apps := []struct{ network, addr string }{
		{"tcp", "203.0.113.1:443"},
		{"udp", "203.0.113.1:443"},
		{"udp", "1.1.1.1:53"},
		{"udp", "192.168.1.1:53"},
		{"tcp", "192.168.1.1:853"},
		{"tcp", "[2001:db8:1::1]:443"},
		{"udp", "[2001:db8:1::1]:443"},
	}
	check := func(state string, direct bool) {
		t.Helper()
		// systemd-resolved loops at full CPU when a lookup is refused.
		for _, addr := range []string{"192.168.1.1:53", "[2001:db8::1]:53"} {
			conn, err := net.Dial("udp", addr)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if _, err := conn.Write([]byte("x")); err != nil {
					t.Errorf("%s: a lookup to %s is refused: %v", state, addr, err)
				}
				time.Sleep(20 * time.Millisecond)
			}
			conn.Close()
		}
		for _, a := range apps {
			if leaves(a.network, a.addr, 0) != direct {
				t.Errorf("%s: %s %s direct = %v, want %v", state, a.network, a.addr, !direct, direct)
			}
		}
		if !leaves("tcp", "203.0.113.1:443", bypassMark) || !leaves("udp", "1.1.1.1:53", bypassMark) {
			t.Errorf("%s: chori itself cannot reach the network", state)
		}
		if !leaves("tcp", "192.168.1.1:80", 0) {
			t.Errorf("%s: the local network is unreachable", state)
		}
	}
	connect := func(m Manager) {
		t.Helper()
		run("ip", "tuntap", "add", "chori0", "mode", "tun")
		if _, _, err := m.PrepareBeforeStart("chori0", 0); err != nil {
			t.Fatal(err)
		}
		if err := m.ConfigureAfterStart("chori0", "", "1.1.1.1"); err != nil {
			t.Fatal(err)
		}
	}

	check("before connecting", true)
	// The guard falls back to refusing DNS, which hides why nft said no.
	load := exec.Command("nft", "-c", "-f", "-")
	load.Stdin = strings.NewReader(guardRules("chori_test", 1, true))
	if out, err := load.CombinedOutput(); err != nil {
		t.Errorf("the quiet DNS rules do not load: %v (%s)", err, out)
	}
	m := New()
	connect(m)
	check("connected", false)
	if m.Blocked() {
		t.Error("Blocked = true while connected")
	}

	run("ip", "link", "del", "chori0")
	check("tunnel gone", false)
	if err := m.Block(); err != nil {
		t.Fatal(err)
	}
	check("blocked", false)

	restarted := New()
	if !restarted.Blocked() {
		t.Error("a new process does not see the block")
	}
	check("after a restart", false)
	connect(restarted)
	check("reconnected", false)

	if err := restarted.Teardown(); err != nil {
		t.Fatal(err)
	}
	if New().Blocked() {
		t.Error("Teardown left the block behind")
	}
	check("disconnected", true)
}

func TestSilentDNSServiceIsExplained(t *testing.T) {
	bin := t.TempDir()
	for name, script := range map[string]string{
		"ip": "#!/bin/sh\n", "nft": "#!/bin/sh\ncat >/dev/null\n", "resolvectl": "#!/bin/sh\nexec sleep 30\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	err := New().ConfigureAfterStart("lo", "", "")
	if err == nil || !strings.Contains(err.Error(), "DNS service does not answer") {
		t.Fatalf("got %v", err)
	}
}
