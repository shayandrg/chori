package realcard

import (
	"net"
	"net/netip"
	"syscall"

	rib "golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

// readRoutes includes the routes that macOS keeps for one interface only. They
// remain when another VPN takes the main default route.
func readRoutes() ([]route, error) {
	dump, err := rib.FetchRIB(unix.AF_UNSPEC, unix.NET_RT_DUMP, 0)
	if err != nil {
		return nil, err
	}
	messages, err := rib.ParseRIB(unix.NET_RT_DUMP, dump)
	if err != nil {
		return nil, err
	}
	tunnels := map[int]bool{}
	if interfaces, err := net.Interfaces(); err == nil {
		for _, i := range interfaces {
			tunnels[i.Index] = i.Flags&net.FlagPointToPoint != 0
		}
	}
	fresh := make([]route, 0, len(messages))
	for _, m := range messages {
		message, ok := m.(*rib.RouteMessage)
		if !ok || message.Flags&unix.RTF_UP == 0 || message.Flags&unix.RTF_REJECT != 0 {
			continue
		}
		prefix, ok := prefixOf(message)
		if !ok {
			continue
		}
		scoped := message.Flags&unix.RTF_IFSCOPE != 0
		// macOS has tunnels of its own with IPv6 default routes that lead nowhere.
		if scoped && tunnels[message.Index] {
			continue
		}
		r := route{luid: uint64(message.Index), index: uint32(message.Index), prefix: prefix}
		if scoped {
			r.metric = 1
		}
		fresh = append(fresh, r)
	}
	return fresh, nil
}

// Default is one of the IPv4 default routes.
type Default struct {
	Card    string
	Gateway netip.Addr // invalid when the card needs none
	Scoped  bool       // only for sockets that are tied to the card
}

func Defaults() ([]Default, error) {
	dump, err := rib.FetchRIB(unix.AF_INET, unix.NET_RT_DUMP, 0)
	if err != nil {
		return nil, err
	}
	messages, err := rib.ParseRIB(unix.NET_RT_DUMP, dump)
	if err != nil {
		return nil, err
	}
	var found []Default
	for _, m := range messages {
		message, ok := m.(*rib.RouteMessage)
		if !ok || message.Flags&unix.RTF_UP == 0 || message.Flags&unix.RTF_REJECT != 0 {
			continue
		}
		prefix, ok := prefixOf(message)
		if !ok || prefix != netip.PrefixFrom(netip.IPv4Unspecified(), 0) {
			continue
		}
		card, err := net.InterfaceByIndex(message.Index)
		if err != nil {
			continue
		}
		d := Default{Card: card.Name, Scoped: message.Flags&unix.RTF_IFSCOPE != 0}
		if message.Flags&unix.RTF_GATEWAY != 0 && len(message.Addrs) > unix.RTAX_GATEWAY {
			d.Gateway, _ = address(message.Addrs[unix.RTAX_GATEWAY])
		}
		found = append(found, d)
	}
	return found, nil
}

func prefixOf(m *rib.RouteMessage) (netip.Prefix, bool) {
	if len(m.Addrs) <= unix.RTAX_DST {
		return netip.Prefix{}, false
	}
	dst, ok := address(m.Addrs[unix.RTAX_DST])
	if !ok {
		return netip.Prefix{}, false
	}
	bits := dst.BitLen()
	if m.Flags&unix.RTF_HOST == 0 {
		bits = 0
		if len(m.Addrs) > unix.RTAX_NETMASK {
			if mask, ok := address(m.Addrs[unix.RTAX_NETMASK]); ok {
				bits, _ = net.IPMask(mask.AsSlice()).Size()
			}
		}
	}
	prefix, err := dst.Prefix(bits)
	return prefix, err == nil
}

func address(a rib.Addr) (netip.Addr, bool) {
	switch a := a.(type) {
	case *rib.Inet4Addr:
		return netip.AddrFrom4(a.IP), true
	case *rib.Inet6Addr:
		return netip.AddrFrom16(a.IP), true
	}
	return netip.Addr{}, false
}

// Bind ties a socket to an interface.
func Bind(c syscall.RawConn, index uint32, v4 bool) error {
	level, option := unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF
	if v4 {
		level, option = unix.IPPROTO_IP, unix.IP_BOUND_IF
	}
	var set error
	if err := c.Control(func(fd uintptr) {
		set = unix.SetsockoptInt(int(fd), level, option, int(index))
	}); err != nil {
		return err
	}
	return set
}
