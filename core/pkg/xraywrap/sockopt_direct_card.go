//go:build windows || darwin

package xraywrap

import (
	"net/netip"
	"strings"
	"syscall"

	"github.com/choriconnect/chori-core/pkg/realcard"
)

func makeDirectSocketControl(bindIfIndex uint32, _ int32) func(network, address string, c syscall.RawConn) error {
	if bindIfIndex == 0 {
		return realcard.Control
	}
	return func(network, address string, c syscall.RawConn) error {
		if realcard.Active() {
			return realcard.Control(network, address, c)
		}
		v4 := strings.HasSuffix(network, "4")
		if dst, err := netip.ParseAddrPort(address); err == nil {
			v4 = dst.Addr().Unmap().Is4()
		}
		return realcard.Bind(c, bindIfIndex, v4)
	}
}
