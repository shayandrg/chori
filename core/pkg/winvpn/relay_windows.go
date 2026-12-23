package winvpn

import (
	"context"
	"io"
	"net"
	"net/netip"
	"time"

	"github.com/choriconnect/chori-core/pkg/realcard"
	xnet "github.com/xtls/xray-core/common/net"
)

const (
	relayDial = 10 * time.Second
	relayIdle = 3 * time.Minute
)

// relayDirect carries a connection from the card to the real network, without
// Xray. It ends when either side does, or with ctx.
func relayDirect(ctx context.Context, conn net.Conn, dst netip.AddrPort, network xnet.Network) {
	if network == xnet.Network_UDP {
		if udp, ok := conn.(*udpConn); ok {
			relayUDP(ctx, udp, dst)
		}
		return
	}
	dialer := net.Dialer{Timeout: relayDial, Control: realcard.Control}
	up, err := dialer.DialContext(ctx, "tcp", dst.String())
	if err != nil {
		return
	}
	defer context.AfterFunc(ctx, func() { up.Close(); conn.Close() })()
	defer up.Close()
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		pipe(up, conn)
	}()
	pipe(conn, up)
	<-sent
}

// pipe copies one direction and passes its end on. An error ends both.
func pipe(to, from net.Conn) {
	if _, err := io.Copy(to, from); err != nil {
		to.Close()
		from.Close()
		return
	}
	if half, ok := to.(interface{ CloseWrite() error }); ok {
		_ = half.CloseWrite()
	}
}

func relayUDP(ctx context.Context, conn *udpConn, dst netip.AddrPort) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	up, err := realcard.ListenUDP(ctx, dst.Addr())
	if err != nil {
		return
	}
	defer up.Close()
	if u, ok := up.(*net.UDPConn); ok {
		_ = u.SetReadBuffer(1 << 20)
	}
	idle := time.AfterFunc(relayIdle, cancel)
	defer idle.Stop()

	go func() {
		defer cancel()
		buf := make([]byte, 64<<10)
		for {
			n, from, err := up.ReadFrom(buf)
			if ctx.Err() != nil {
				return
			}
			// Windows reports an unreachable peer as a read error here.
			if err != nil {
				time.Sleep(time.Millisecond)
				continue
			}
			if addrPort(from) != dst {
				continue
			}
			idle.Reset(relayIdle)
			_, _ = conn.Write(buf[:n])
		}
	}()
	to := net.UDPAddrFromAddrPort(dst)
	for {
		packet, err := conn.readDatagram(ctx, false, time.Time{})
		if err != nil {
			return
		}
		idle.Reset(relayIdle)
		_, _ = up.WriteTo(packet, to)
	}
}
