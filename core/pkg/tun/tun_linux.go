//go:build linux && !android

package tun

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

type linuxTunManager struct {
	mu       sync.Mutex
	tunName  string
	active   bool
	dnsGuard bool
}

func New() Manager {
	return &linuxTunManager{}
}

func (m *linuxTunManager) IsElevated() bool {
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&header, &data[0]); err != nil {
		return os.Geteuid() == 0
	}
	return data[0].Effective&(1<<unix.CAP_NET_ADMIN) != 0
}

func (m *linuxTunManager) PrepareBeforeStart(tunName string, tunFD int) (int32, string, error) {
	if !m.IsElevated() {
		return 0, "", fmt.Errorf("root / CAP_NET_ADMIN privileges are required for Whole System Tunnel (TUN) mode on Linux")
	}
	m.mu.Lock()
	active := m.active
	m.mu.Unlock()
	if !active {
		_ = exec.Command("ip", "rule", "del", "not", "fwmark", "255", "lookup", "1001", "pref", "100").Run()
		_ = exec.Command("ip", "rule", "del", "lookup", "main", "suppress_prefixlength", "0", "pref", "90").Run()
		_ = exec.Command("ip", "route", "flush", "table", "1001").Run()
	}
	return 255, "", nil
}

func (m *linuxTunManager) ConfigureAfterStart(tunName string, hopIP string, dnsServer string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if tunName == "" {
		tunName = "chori0"
	}
	if dnsServer == "" {
		dnsServer = "1.1.1.1"
	}

	cmds := [][]string{
		{"ip", "addr", "replace", "172.19.0.1/30", "dev", tunName},
		{"ip", "link", "set", "dev", tunName, "mtu", "1500", "up"},
		{"ip", "route", "replace", "default", "dev", tunName, "table", "1001"},
		{"ip", "rule", "add", "lookup", "main", "suppress_prefixlength", "0", "pref", "90"},
		{"ip", "rule", "add", "not", "fwmark", "255", "lookup", "1001", "pref", "100"},
	}
	for _, c := range cmds {
		if out, err := exec.Command(c[0], c[1:]...).CombinedOutput(); err != nil {
			m.teardownRoutesLocked()
			return fmt.Errorf("%v: %w (%s)", c, err, strings.TrimSpace(string(out)))
		}
	}

	// The main-table LAN exception also covers DHCP resolvers. Block
	// off-tunnel DNS, including IPv6 and DNS-over-TLS, before using resolved.
	m.tunName = tunName
	if err := m.configureDNS(tunName, dnsServer); err != nil {
		m.teardownRoutesLocked()
		return err
	}
	m.active = true
	return nil
}

func dnsTable() string {
	if os.Getenv("CHORI_DNS_TABLE") == "chori_dev_dns" {
		return "chori_dev_dns"
	}
	return "chori_dns"
}

func (m *linuxTunManager) configureDNS(name, server string) error {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return err
	}
	// Use the numeric interface index, never interpolate a client-provided name.
	rules := fmt.Sprintf(`create table inet %[1]s
add chain inet %[1]s output { type filter hook output priority filter; policy accept; }
add rule inet %[1]s output oifname "lo" accept
add rule inet %[1]s output meta oif %[2]d accept
add rule inet %[1]s output meta l4proto { tcp, udp } th dport { 53, 853 } counter reject
`, dnsTable(), iface.Index)
	cmd := exec.Command("nft", "-f", "-")
	cmd.Stdin = strings.NewReader(rules)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("install VPN DNS guard: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	m.dnsGuard = true
	for _, args := range [][]string{{"dns", name, server, "8.8.8.8"}, {"domain", name, "~."}} {
		if out, err := exec.Command("resolvectl", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("configure VPN DNS %s: %w (%s)", args[0], err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func (m *linuxTunManager) UpdateHopRoute(hopIP string) error {
	return nil
}

func (m *linuxTunManager) teardownRoutesLocked() {
	_ = exec.Command("ip", "rule", "del", "not", "fwmark", "255", "lookup", "1001", "pref", "100").Run()
	_ = exec.Command("ip", "rule", "del", "lookup", "main", "suppress_prefixlength", "0", "pref", "90").Run()
	_ = exec.Command("ip", "route", "flush", "table", "1001").Run()
	if m.tunName != "" {
		if _, err := exec.LookPath("resolvectl"); err == nil {
			_ = exec.Command("resolvectl", "revert", m.tunName).Run()
		}
	}
	if m.dnsGuard {
		_ = exec.Command("nft", "delete", "table", "inet", dnsTable()).Run()
		m.dnsGuard = false
	}
	m.tunName = ""
	m.active = false
}

func (m *linuxTunManager) Teardown() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active {
		m.teardownRoutesLocked()
	}
	return nil
}

func (m *linuxTunManager) VerifyTunnelHealth() error {
	m.mu.Lock()
	active := m.active
	tunName := m.tunName
	m.mu.Unlock()

	if !active {
		return nil
	}
	iface, err := net.InterfaceByName(tunName)
	if err != nil {
		return fmt.Errorf("TUN interface %q missing: %w", tunName, err)
	}
	if iface.Flags&net.FlagUp == 0 {
		return fmt.Errorf("TUN interface %q is down", tunName)
	}
	return nil
}

func (m *linuxTunManager) PhysicalInterfaceIndex() uint32 {
	return 0
}

func (m *linuxTunManager) DirectSocketMark() int32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active {
		return 255
	}
	return 0
}
