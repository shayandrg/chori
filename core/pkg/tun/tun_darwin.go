package tun

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"sync"

	"github.com/choriconnect/chori-core/pkg/machelper"
	"github.com/choriconnect/chori-core/pkg/realcard"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
	"golang.org/x/sys/unix"
)

// darwinTunManager runs the VPN through the root helper. This process has no
// special rights itself.
type darwinTunManager struct {
	mu      sync.Mutex
	helper  machelper.Client
	tunnel  string
	active  bool
	guarded bool
}

func New() Manager { return &darwinTunManager{} }

func (m *darwinTunManager) IsElevated() bool { return machelper.Ready() }

func (m *darwinTunManager) PrepareBeforeStart(string, int) (int32, string, error) {
	if !m.IsElevated() {
		return 0, "", errors.New("the VPN helper is not installed. Connect again and enter the password of this Mac")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dropUnusedCard()
	fd, name, err := m.helper.Open()
	if err != nil {
		return 0, "", err
	}
	card, err := net.InterfaceByName(name)
	if err != nil {
		unix.Close(fd)
		return 0, "", err
	}
	if err := os.Setenv(xraywrap.CardVariable, strconv.Itoa(fd)); err != nil {
		unix.Close(fd)
		return 0, "", err
	}
	m.tunnel = name
	realcard.Enter(uint64(card.Index))
	return 0, "", nil
}

// dropUnusedCard closes a card that no Xray instance took over, because an
// earlier attempt failed before that.
func dropUnusedCard() {
	if fd, err := strconv.Atoi(os.Getenv(xraywrap.CardVariable)); err == nil {
		unix.Close(fd)
	}
	_ = os.Unsetenv(xraywrap.CardVariable)
}

func (m *darwinTunManager) ConfigureAfterStart(_ string, _ string, dnsServer string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// The helper guards the network before anything that can fail.
	m.guarded = true
	if err := m.helper.Start(dnsServer); err != nil {
		return err
	}
	m.active = true
	return nil
}

func (m *darwinTunManager) UpdateHopRoute(string) error { return nil }

func (m *darwinTunManager) leaveLocked() {
	realcard.Leave()
	dropUnusedCard()
	m.tunnel, m.active = "", false
}

func (m *darwinTunManager) Block() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.helper.Block()
	m.guarded = m.guarded || err == nil
	m.leaveLocked()
	return err
}

func (m *darwinTunManager) Teardown() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tunnel == "" && !m.guarded {
		return nil
	}
	if err := m.helper.Release(); err != nil {
		return err
	}
	m.leaveLocked()
	m.guarded = false
	return nil
}

func (m *darwinTunManager) Blocked() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.guarded {
		m.guarded, _ = m.helper.Guarded()
		if !m.guarded {
			m.helper.Close()
		}
	}
	return m.guarded && !m.active
}

func (m *darwinTunManager) VerifyTunnelHealth() error {
	m.mu.Lock()
	tunnel, active := m.tunnel, m.active
	m.mu.Unlock()
	if !active {
		return nil
	}
	card, err := net.InterfaceByName(tunnel)
	if err != nil {
		return fmt.Errorf("the VPN's network card %s is missing: %w", tunnel, err)
	}
	if card.Flags&net.FlagUp == 0 {
		return fmt.Errorf("the VPN's network card %s is down", tunnel)
	}
	return nil
}

func (m *darwinTunManager) PhysicalInterfaceIndex() uint32 {
	return realcard.Index(netip.AddrFrom4([4]byte{1, 1, 1, 1}))
}

func (m *darwinTunManager) DirectSocketMark() int32 { return 0 }
