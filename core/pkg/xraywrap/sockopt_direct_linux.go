//go:build linux && !android

package xraywrap

import (
	"syscall"

	"github.com/choriconnect/chori-core/pkg/realcard"
)

const linuxSOMark = 36

func makeDirectSocketControl(_ uint32, sockMark int32) func(network, address string, c syscall.RawConn) error {
	if sockMark <= 0 {
		return realcard.Control
	}
	return func(network, address string, c syscall.RawConn) error {
		var setErr error
		if ctrlErr := c.Control(func(fd uintptr) {
			setErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, linuxSOMark, int(sockMark))
		}); ctrlErr != nil {
			return ctrlErr
		}
		return setErr
	}
}
