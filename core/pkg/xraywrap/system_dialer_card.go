//go:build windows || darwin

package xraywrap

import (
	"context"
	"net"
	"net/netip"

	"github.com/choriconnect/chori-core/pkg/realcard"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/transport/internet"
)

func init() {
	dialer := &internet.DefaultSystemDialer{}
	internet.UseAlternativeSystemDialer(dialer)
	if err := internet.RegisterDialerController(realcard.Control); err != nil {
		panic(err)
	}
	internet.UseAlternativeSystemDialer(cardDialer{dialer})
}

// cardDialer keeps Xray's own connections off chori's VPN card. Xray does not
// tell a controller where a UDP socket sends to, so those are opened here.
type cardDialer struct{ internet.SystemDialer }

func (d cardDialer) Dial(ctx context.Context, src xnet.Address, dest xnet.Destination, sockopt *internet.SocketConfig) (net.Conn, error) {
	if !realcard.Active() || dest.Network != xnet.Network_UDP {
		return d.SystemDialer.Dial(ctx, src, dest, sockopt)
	}
	to, err := net.ResolveUDPAddr("udp", dest.NetAddr())
	if err != nil {
		return nil, err
	}
	addr, _ := netip.AddrFromSlice(to.IP)
	conn, err := realcard.ListenUDP(ctx, addr)
	if err != nil {
		return nil, err
	}
	return &internet.PacketConnWrapper{PacketConn: conn, Dest: to}, nil
}
