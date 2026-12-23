package xraywrap

import (
	"context"
	"net"
	"time"
)

// DialDirect connects outside a running VPN. network is tcp or udp. bindIfIndex
// applies on Windows and sockMark on Linux.
func DialDirect(ctx context.Context, network, addr string, bindIfIndex uint32, sockMark int32, timeout time.Duration) (net.Conn, error) {
	return dialDirectSystemSocket(ctx, network, addr, bindIfIndex, sockMark, timeout)
}
