//go:build linux && !android

package tun

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"golang.org/x/sys/unix"
)

// bypassMark is on every socket that must reach the network outside the tunnel.
const bypassMark = 255

const commandTimeout = 3 * time.Second

// discardPort is where the guard sends DNS that it blocks.
const discardPort = 9

type linuxTunManager struct {
	mu      sync.Mutex
	tunName string
	active  bool
	guarded bool
}

// command gives a system tool a time limit, as Disconnect waits for it.
func command(name string, args ...string) *exec.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	time.AfterFunc(commandTimeout, cancel)
	return cmd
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
	defer m.mu.Unlock()
	if !m.active {
		m.removeRoutesLocked()
	}
	return bypassMark, "", nil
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
	iface, err := net.InterfaceByName(tunName)
	if err != nil {
		return err
	}
	m.tunName = tunName
	// The guard comes first, so no app goes direct while the routes change.
	if err := m.setGuardLocked(iface.Index); err != nil {
		return err
	}

	mark := strconv.Itoa(bypassMark)
	cmds := [][]string{
		{"ip", "addr", "replace", "172.19.0.1/30", "dev", tunName},
		{"ip", "link", "set", "dev", tunName, "mtu", "1500", "up"},
		{"ip", "route", "replace", "default", "dev", tunName, "table", "1001"},
		{"ip", "rule", "add", "lookup", "main", "suppress_prefixlength", "0", "pref", "90"},
		{"ip", "rule", "add", "not", "fwmark", mark, "lookup", "1001", "pref", "100"},
		{"resolvectl", "dns", tunName, dnsServer, "8.8.8.8"},
		{"resolvectl", "domain", tunName, "~."},
	}
	for _, c := range cmds {
		if out, err := command(c[0], c[1:]...).CombinedOutput(); err != nil {
			m.removeRoutesLocked()
			var exit *exec.ExitError
			if c[0] == "resolvectl" && errors.As(err, &exit) && exit.ExitCode() == -1 {
				return errors.New("the system DNS service does not answer. Restart the computer and connect again")
			}
			return fmt.Errorf("%v: %w (%s)", c, err, strings.TrimSpace(string(out)))
		}
	}
	m.active = true
	return nil
}

func guardTable() string {
	if os.Getenv("CHORI_DNS_TABLE") == "chori_dev_dns" {
		return "chori_dev_dns"
	}
	return "chori_dns"
}

// guardRules rejects everything that would leave outside the tunnel, except
// chori's own sockets and the local network. tunIndex is 0 without a tunnel.
// It takes the interface index, because a name comes from the client.
func guardRules(table string, tunIndex int, quietDNS bool) string {
	tunnel, viaTunnel := "", ""
	if tunIndex > 0 {
		// Other VPNs send their own packets through chori's tunnel.
		tunnel = fmt.Sprintf("meta oif %d accept\n\t\tmeta oifkind { \"tun\", \"wireguard\" } accept", tunIndex)
		viaTunnel = strings.ReplaceAll(tunnel, "accept", "return")
	}
	quiet, discarded := "", ""
	if quietDNS {
		// systemd-resolved retries a refused lookup in an endless loop and stops
		// answering, so blocked DNS goes to the loopback and is lost there.
		// Ubuntu 22.04 has nft 1.0.2: give it a number as priority and one redirect
		// per protocol.
		quiet = fmt.Sprintf(`
	chain dns {
		type nat hook output priority -100; policy accept;
		oifname "lo" return
		meta mark %[1]d return
		%[2]s
		udp dport { 53, 853 } redirect to :%[3]d
		tcp dport { 53, 853 } redirect to :%[3]d
	}
	chain discard {
		type filter hook input priority filter; policy accept;
		iifname "lo" ct status dnat meta l4proto { tcp, udp } th dport %[3]d drop
	}`, bypassMark, viaTunnel, discardPort)
		discarded = fmt.Sprintf(`ip daddr 127.0.0.1 ct status dnat meta l4proto { tcp, udp } th dport %[1]d accept
		ip6 daddr ::1 ct status dnat meta l4proto { tcp, udp } th dport %[1]d accept`, discardPort)
	}
	// The local network rule would let DNS reach the router, so DNS goes first.
	return fmt.Sprintf(`table inet %[1]s {}
delete table inet %[1]s
table inet %[1]s {%[4]s
	chain nearby {
		ip daddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16, 224.0.0.0/4, 255.255.255.255 } accept
		ip6 daddr { fe80::/10, fc00::/7, ff00::/8 } accept
	}
	chain output {
		type filter hook output priority filter; policy drop;
		oifname "lo" accept
		meta mark %[2]d accept
		%[3]s
		%[5]s
		udp sport 68 udp dport 67 accept
		meta l4proto { tcp, udp } th dport { 53, 853 } counter reject
		jump nearby
		counter reject
	}
	chain forward {
		type filter hook forward priority filter; policy drop;
		%[3]s
		jump nearby
		counter reject
	}
}
`, table, bypassMark, tunnel, quiet, discarded)
}

func (m *linuxTunManager) setGuardLocked(tunIndex int) error {
	err := runNft(guardRules(guardTable(), tunIndex, true))
	if err != nil {
		// Some kernels have no NAT for nftables.
		applog.Logf("VPN guard without quiet DNS: %v", err)
		err = runNft(guardRules(guardTable(), tunIndex, false))
	}
	if err != nil {
		return fmt.Errorf("install VPN guard: %w", err)
	}
	m.guarded = true
	return nil
}

// runNft applies all the rules at once, or none of them.
func runNft(rules string) error {
	cmd := command("nft", "-f", "-")
	cmd.Stdin = strings.NewReader(rules)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (m *linuxTunManager) UpdateHopRoute(hopIP string) error {
	return nil
}

func (m *linuxTunManager) removeRoutesLocked() {
	_ = command("ip", "rule", "del", "not", "fwmark", strconv.Itoa(bypassMark), "lookup", "1001", "pref", "100").Run()
	_ = command("ip", "rule", "del", "lookup", "main", "suppress_prefixlength", "0", "pref", "90").Run()
	_ = command("ip", "route", "flush", "table", "1001").Run()
	if m.tunName != "" {
		_ = command("resolvectl", "revert", m.tunName).Run()
	}
	m.tunName = ""
	m.active = false
}

func (m *linuxTunManager) Block() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// If this fails, the old guard stays, and it only allows the dead tunnel.
	err := m.setGuardLocked(0)
	m.removeRoutesLocked()
	return err
}

func (m *linuxTunManager) Teardown() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active {
		m.removeRoutesLocked()
	}
	if !m.guarded {
		return nil
	}
	table := guardTable()
	if err := runNft(fmt.Sprintf("table inet %[1]s {}\ndelete table inet %[1]s\n", table)); err != nil {
		return fmt.Errorf("remove VPN guard: %w", err)
	}
	m.guarded = false
	return nil
}

func (m *linuxTunManager) Blocked() bool {
	if !m.IsElevated() {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.guarded {
		m.guarded = command("nft", "list", "table", "inet", guardTable()).Run() == nil
	}
	return m.guarded && !m.active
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
	if m.active || m.guarded {
		return bypassMark
	}
	return 0
}
