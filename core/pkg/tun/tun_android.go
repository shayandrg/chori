//go:build android

package tun

import (
	"fmt"
	"os"
	"strconv"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

type androidTunManager struct{ fd atomic.Int32 }

func New() Manager {
	return &androidTunManager{}
}

func (m *androidTunManager) IsElevated() bool {
	return true
}

func (m *androidTunManager) PrepareBeforeStart(tunName string, tunFD int) (int32, string, error) {
	if tunFD <= 0 {
		return 0, "", fmt.Errorf("invalid Android VpnService tunFd: %d", tunFD)
	}
	if err := os.Setenv("xray.tun.fd", strconv.Itoa(tunFD)); err != nil {
		return 0, "", err
	}
	m.fd.Store(int32(tunFD))
	return 0, "", nil
}

func (m *androidTunManager) ConfigureAfterStart(tunName string, hopIP string, dnsServer string) error {
	return m.VerifyTunnelHealth()
}

func (m *androidTunManager) UpdateHopRoute(hopIP string) error {
	return nil
}

func (m *androidTunManager) Teardown() error {
	m.fd.Store(0)
	_ = os.Unsetenv("xray.tun.fd")
	return nil
}

func (m *androidTunManager) VerifyTunnelHealth() error {
	fd := m.fd.Load()
	if fd <= 0 {
		return fmt.Errorf("Android VPN interface is closed")
	}
	// Poll without consuming packets from the Xray reader.
	fds := []unix.PollFd{{Fd: fd}}
	if _, err := unix.Poll(fds, 0); err != nil {
		return err
	}
	if fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
		return fmt.Errorf("Android VPN interface unavailable (poll flags %#x)", fds[0].Revents)
	}
	return nil
}

func (m *androidTunManager) PhysicalInterfaceIndex() uint32 {
	return 0
}

func (m *androidTunManager) DirectSocketMark() int32 {
	return 0
}
