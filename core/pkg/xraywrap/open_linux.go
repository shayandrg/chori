//go:build linux && !android

package xraywrap

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy/tun"
	"golang.org/x/sys/unix"
)

// How long a new session waits for the last one to let go of the device.
var tunBusyTimeout = 6 * time.Second

func openTun(inst *core.Instance, in *core.InboundHandlerConfig) error {
	for until := time.Now().Add(tunBusyTimeout); ; time.Sleep(200 * time.Millisecond) {
		// Xray opens the device without close-on-exec, and a helper program that
		// inherits it would keep it busy. The lock holds back new programs.
		syscall.ForkLock.RLock()
		err := core.AddInboundHandler(inst, in)
		closeTunOnExec()
		syscall.ForkLock.RUnlock()
		if !errors.Is(err, unix.EBUSY) {
			return err
		}
		if time.Now().After(until) {
			return fmt.Errorf("another chori VPN is still running on this computer: %w", err)
		}
	}
}

func closeTunOnExec() {
	fds, _ := filepath.Glob("/proc/self/fd/*")
	for _, path := range fds {
		if target, _ := os.Readlink(path); target != "/dev/net/tun" {
			continue
		}
		var fd int
		if _, err := fmt.Sscan(filepath.Base(path), &fd); err == nil {
			unix.CloseOnExec(fd)
		}
	}
}

func closeDevice(device tun.Tun) { _ = device.Close() }
