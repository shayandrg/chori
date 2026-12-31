package winvpn

import (
	"context"
	"net"
	"net/netip"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
)

// Apps tells which programs use the tunnel in "Selected apps" mode.
type Apps interface {
	// Selected reports whether the program at path was selected. It returns an
	// error when such a program could still go around the tunnel.
	Selected(path string) (bool, error)
}

// Inbound tags that the routing rules see.
const (
	TagAny      = "tun-in"
	TagSelected = "tun-selected" // a program the user selected
)

type verdict int

const (
	drop   verdict = iota
	tunnel         // through Xray and its routing rules
	relay          // straight to the real network
)

const (
	ownerTries = 3
	ownerPause = 30 * time.Millisecond
	// A socket that sends again after this long is still open, so if Windows
	// does not list it, it belongs to a virtual machine.
	forwardedAfter = 100 * time.Millisecond
	forwardedWait  = 30 * time.Second
)

// programs looks up who sends a packet. Tests replace it.
type programs struct {
	owner func(proto uint8, src, dst netip.AddrPort) (uint32, bool)
	own   func(pid uint32) bool
	path  func(pid uint32) string
}

var windowsPrograms = programs{owner: ownerOf, own: ownProgram, path: programPath}

type flow struct {
	verdict verdict
	tag     string
	own     bool // chori's own connection, which outlives a reconnect
	names   bool // a name lookup that other programs wait for
}

// judge decides where a new connection goes. apps is nil when every program
// uses the tunnel, and up is false while there is no tunnel.
func (p programs) judge(ctx context.Context, conn net.Conn, from netip.AddrPort, dst xnet.Destination, apps Apps, up bool) flow {
	proto := ProtoTCP
	if dst.Network == xnet.Network_UDP {
		proto = ProtoUDP
	}
	to := flowAddr(dst)
	pid, known := p.owner(proto, from, to)
	if known && p.own(pid) {
		return flow{verdict: relay, own: true}
	}
	through := flow{verdict: drop}
	if up {
		through = flow{verdict: tunnel, tag: TagAny}
	}
	if apps == nil {
		return through
	}
	// Windows asks for the names of all programs in one service.
	if dst.Port == 53 && up {
		if known {
			path := p.path(pid)
			selected, err := apps.Selected(path)
			through.names = path != "" && err == nil && !selected && proto == ProtoUDP
		}
		return through
	}

	if !known {
		if pid, known = p.wait(ctx, proto, from, to, conn); known && p.own(pid) {
			return flow{verdict: relay, own: true}
		}
		if ctx.Err() != nil {
			return flow{verdict: drop}
		}
	}
	direct := flow{verdict: relay}
	if up {
		direct = through
	}
	if !known {
		return direct // a virtual machine
	}
	path := p.path(pid)
	if path == "" {
		return flow{verdict: drop}
	}
	selected, err := apps.Selected(path)
	switch {
	case err != nil:
		return flow{verdict: drop}
	case !selected:
		return direct
	case up:
		return flow{verdict: tunnel, tag: TagSelected}
	}
	return flow{verdict: drop}
}

// wait looks for the owner again. It returns false only for a connection that
// is open and still belongs to no program on this PC.
func (p programs) wait(ctx context.Context, proto uint8, from, to netip.AddrPort, conn net.Conn) (uint32, bool) {
	udp, ok := conn.(*udpConn)
	if !ok {
		for range ownerTries {
			time.Sleep(ownerPause)
			if pid, known := p.owner(proto, from, to); known {
				return pid, true
			}
		}
		// A connection that was reset has no address, and no owner either.
		return 0, conn.RemoteAddr() == nil
	}
	ctx, cancel := context.WithTimeout(ctx, forwardedWait)
	defer cancel()
	began := time.Now()
	for {
		packet, err := udp.readDatagram(ctx, false, time.Time{})
		if err != nil {
			return 0, true // no path belongs to process 0
		}
		pid, known := p.owner(proto, from, to)
		if !known && time.Since(began) < forwardedAfter {
			continue
		}
		udp.again = append(udp.again, packet)
		return pid, known
	}
}

func flowAddr(d xnet.Destination) netip.AddrPort {
	addr, _ := netip.AddrFromSlice(d.Address.IP())
	return netip.AddrPortFrom(addr.Unmap(), uint16(d.Port))
}

func addrPort(a net.Addr) netip.AddrPort {
	var ap netip.AddrPort
	switch a := a.(type) {
	case *net.TCPAddr:
		ap = a.AddrPort()
	case *net.UDPAddr:
		ap = a.AddrPort()
	}
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}
