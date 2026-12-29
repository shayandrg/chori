package winvpn

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync/atomic"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
	"github.com/choriconnect/chori-core/pkg/realcard"
	xnet "github.com/xtls/xray-core/common/net"
)

const (
	relayDial = 10 * time.Second
	relayIdle = 3 * time.Minute
	quietTime = 5 * time.Second // worth a line in the log
	// Filters forget how a flow started once it was quiet for this long.
	flowMemory = 10 * time.Second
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
		applog.Changed("relay tcp", "a connection past the VPN failed: %v", reason(err))
		return
	}
	defer context.AfterFunc(ctx, func() { up.Close(); conn.Close() })()
	defer up.Close()
	applog.Changed("relay tcp", "connections past the VPN leave from %s", hostOf(up.LocalAddr()))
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

// quicUnderWay reports a QUIC packet from after the handshake. A flow starts
// with one when the card took over a connection that was already open.
func quicUnderWay(packet []byte) bool {
	return len(packet) > 0 && packet[0]&0xc0 == 0x40
}

// stunRequest makes a flow look like a call. Some networks cut a UDP flow that
// starts in the middle of a QUIC connection after a few packets.
func stunRequest() []byte {
	p := append(make([]byte, 0, 20), 0, 1, 0, 0, 0x21, 0x12, 0xa4, 0x42)
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	return append(p, id...)
}

func relayUDP(ctx context.Context, conn *udpConn, dst netip.AddrPort) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var up net.PacketConn
	err := errors.ErrUnsupported
	own := conn.own.Load()
	if own {
		up, err = realcard.TakeOverUDP(ctx, dst.Addr(), uint16(conn.src.Port))
		applog.Logf("chori's own udp -> %s keeps port %d: %v", dst, conn.src.Port, err)
	}
	moved := own && err != nil
	if err != nil {
		up, err = realcard.ListenUDP(ctx, dst.Addr())
	}
	if err != nil {
		applog.Changed("relay udp", "a UDP socket past the VPN failed: %v", err)
		return
	}
	defer up.Close()
	if u, ok := up.(*net.UDPConn); ok {
		_ = u.SetReadBuffer(1 << 20)
	}
	idle := time.AfterFunc(relayIdle, cancel)
	defer idle.Stop()

	var out, in, outErrs, inErrs atomic.Int64
	var answered atomic.Int64 // when the last packet came back, in Unix ms
	if own {
		defer func() {
			applog.Logf("chori's own udp -> %s: %d packets out, %d back, %d send errors, %d receive errors, last answer %v ago",
				dst, out.Load(), in.Load(), outErrs.Load(), inErrs.Load(), since(answered.Load()))
		}()
	}
	go func() {
		defer cancel()
		buf := make([]byte, 64<<10)
		var outBefore int64
		for {
			n, from, err := up.ReadFrom(buf)
			if ctx.Err() != nil {
				return
			}
			// Windows reports an unreachable peer as a read error here.
			if err != nil {
				inErrs.Add(1)
				applog.Changed("relay udp in", "receive past the VPN: %v", reason(err))
				time.Sleep(time.Millisecond)
				continue
			}
			if addrPort(from) != dst {
				continue
			}
			idle.Reset(relayIdle)
			if in.Add(1) == 1 && own {
				applog.Logf("chori's own udp -> %s: first answer after %d packets out", dst, out.Load())
			} else if quiet := since(answered.Load()); own && quiet > quietTime && out.Load() > outBefore+1 {
				applog.Logf("chori's own udp -> %s: no answers for %v, %d packets went out", dst, quiet, out.Load()-outBefore)
			}
			answered.Store(time.Now().UnixMilli())
			outBefore = out.Load()
			_, _ = conn.Write(buf[:n])
		}
	}()
	to := net.UDPAddrFromAddrPort(dst)
	var sent time.Time
	for {
		packet, err := conn.readDatagram(ctx, false, time.Time{})
		if err != nil {
			return
		}
		idle.Reset(relayIdle)
		if moved && time.Since(sent) > flowMemory && quicUnderWay(packet) {
			for range 2 {
				_, _ = up.WriteTo(stunRequest(), to)
			}
		}
		sent = time.Now()
		if _, err := up.WriteTo(packet, to); err != nil {
			outErrs.Add(1)
			applog.Changed("relay udp out", "send past the VPN: %v", reason(err))
		}
		out.Add(1)
	}
}

func since(unixMs int64) time.Duration {
	if unixMs == 0 {
		return 0
	}
	return time.Since(time.UnixMilli(unixMs)).Round(time.Millisecond)
}

// reason leaves out the address, which would tell what an app visits.
func reason(err error) error {
	var op *net.OpError
	if errors.As(err, &op) {
		return op.Err
	}
	return err
}

func hostOf(a net.Addr) string {
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	return host
}
