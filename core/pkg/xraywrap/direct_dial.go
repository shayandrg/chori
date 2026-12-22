package xraywrap

import (
	"context"
	"net"
	"time"
)

// DialDirect connects outside a running VPN. bindIfIndex applies on Windows
// and sockMark on Linux.
func DialDirect(ctx context.Context, addr string, bindIfIndex uint32, sockMark int32, timeout time.Duration) (net.Conn, error) {
	return dialDirectSystemSocket(ctx, "tcp", addr, bindIfIndex, sockMark, timeout)
}
