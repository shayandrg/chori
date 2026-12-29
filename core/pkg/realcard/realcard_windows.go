package realcard

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"slices"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

const unicastIf = 31 // IP_UNICAST_IF and IPV6_UNICAST_IF

func readRoutes() ([]route, error) {
	interfaces, err := winipcfg.GetIPInterfaceTable(windows.AF_UNSPEC)
	if err != nil {
		return nil, err
	}
	type key struct {
		luid   winipcfg.LUID
		family winipcfg.AddressFamily
	}
	metrics := make(map[key]uint32, len(interfaces))
	for i := range interfaces {
		if row := &interfaces[i]; row.Connected {
			metrics[key{row.InterfaceLUID, row.Family}] = row.Metric
		}
	}
	table, err := winipcfg.GetIPForwardTable2(windows.AF_UNSPEC)
	if err != nil {
		return nil, err
	}
	fresh := make([]route, 0, len(table))
	for i := range table {
		row := &table[i]
		prefix := row.DestinationPrefix.Prefix()
		family := winipcfg.AddressFamily(windows.AF_INET6)
		if prefix.Addr().Is4() {
			family = windows.AF_INET
		}
		metric, connected := metrics[key{row.InterfaceLUID, family}]
		if !connected || !prefix.IsValid() {
			continue
		}
		fresh = append(fresh, route{
			luid: uint64(row.InterfaceLUID), index: row.InterfaceIndex, prefix: prefix, metric: row.Metric + metric,
		})
	}
	return fresh, nil
}

// Ways lists the interfaces with a default route, except chori's card.
func Ways(v4 bool) []uint32 {
	all, err := currentRoutes()
	if err != nil {
		return nil
	}
	var ways []uint32
	for _, r := range all {
		if r.luid != card.Load() && r.prefix.Bits() == 0 && r.prefix.Addr().Is4() == v4 && !slices.Contains(ways, r.index) {
			ways = append(ways, r.index)
		}
	}
	return ways
}

// Bind ties a socket to an interface.
func Bind(c syscall.RawConn, index uint32, v4 bool) error {
	level, value := syscall.IPPROTO_IPV6, index
	if v4 {
		// The IPv4 option takes the index in network byte order.
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], index)
		level, value = syscall.IPPROTO_IP, *(*uint32)(unsafe.Pointer(&b[0]))
	}
	var set error
	if err := c.Control(func(fd uintptr) {
		set = syscall.SetsockoptInt(syscall.Handle(fd), level, unicastIf, int(value))
	}); err != nil {
		return err
	}
	return set
}

// TakeOverUDP opens a socket that sends to dst from port, which a helper still
// holds. Windows gives the answers to the socket with the exact address, so the
// helper's connection goes on and the network sees no change.
func TakeOverUDP(ctx context.Context, dst netip.Addr, port uint16) (net.PacketConn, error) {
	// Connecting sends nothing. It only makes Windows choose the address.
	probe, err := (&net.Dialer{Control: Control}).DialContext(ctx, "udp", netip.AddrPortFrom(dst.Unmap(), 9).String())
	if err != nil {
		return nil, err
	}
	from := probe.LocalAddr().(*net.UDPAddr).AddrPort().Addr()
	probe.Close()
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error { return bind(c, dst) }}
	return lc.ListenPacket(ctx, "udp", netip.AddrPortFrom(from, port).String())
}
