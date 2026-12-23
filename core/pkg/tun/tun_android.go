//go:build android

package tun

import (
	"errors"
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

func (m *androidTunManager) NeedsSessionFD() bool {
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

// Block forgets the descriptor. VpnService keeps the interface up, so packets
// from other apps end there while nothing reads it.
func (m *androidTunManager) Block() error {
	return m.Teardown()
}

func (m *androidTunManager) Blocked() bool {
	return false
}

// WatchLoss reports a broken interface the moment Android removes it. Until a
// new one is up, apps go direct, so the regular health check is too slow.
func (m *androidTunManager) WatchLoss(stop <-chan struct{}) <-chan error {
	lost := make(chan error, 1)
	fd := m.fd.Load()
	go func() {
		for m.fd.Load() == fd {
			select {
			case <-stop:
				return
			default:
			}
			if err := m.poll(fd, 1000); err != nil {
				if m.fd.Load() == fd {
					lost <- err
				}
				return
			}
		}
	}()
	return lost
}

func (m *androidTunManager) VerifyTunnelHealth() error {
	return m.poll(m.fd.Load(), 0)
}

// poll waits for the interface to break without taking packets from Xray.
func (m *androidTunManager) poll(fd int32, timeoutMs int) error {
	if fd <= 0 {
		return fmt.Errorf("Android VPN interface is closed")
	}
	fds := []unix.PollFd{{Fd: fd}}
	if _, err := unix.Poll(fds, timeoutMs); err != nil {
		// These report a busy process, not a broken interface.
		if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.ENOMEM) {
			return nil
		}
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
