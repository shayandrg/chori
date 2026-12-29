// Package realcard keeps chori's own connections off its VPN card on Windows,
// where they would loop, because that card has the default route.
package realcard

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/choriconnect/chori-core/pkg/applog"
	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

const (
	unicastIf = 31 // IP_UNICAST_IF and IPV6_UNICAST_IF
	routesFor = 250 * time.Millisecond
)

var (
	card atomic.Uint64 // the LUID of chori's card, 0 without one

	mu       sync.Mutex
	routes   []route
	routesAt time.Time
)

// Enter starts keeping sockets off the card with this LUID.
func Enter(luid uint64) {
	card.Store(luid)
	forget()
}

// Leave ends what Enter started.
func Leave() {
	card.Store(0)
	forget()
}

// Active reports whether chori's card is up.
func Active() bool { return card.Load() != 0 }

func forget() {
	mu.Lock()
	defer mu.Unlock()
	routes = nil
}

func currentRoutes() ([]route, error) {
	mu.Lock()
	defer mu.Unlock()
	if routes != nil && time.Since(routesAt) < routesFor {
		return routes, nil
	}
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
	routes, routesAt = fresh, time.Now()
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

// Index is the interface that leads to dst without chori's card, or 0.
func Index(dst netip.Addr) uint32 {
	r, ok := routeTo(dst)
	if !ok {
		return 0
	}
	return r.index
}

func routeTo(dst netip.Addr) (route, bool) {
	all, err := currentRoutes()
	if err != nil {
		return route{}, false
	}
	return best(all, dst, card.Load())
}

const loopbackIndex = 1

// bind ties a socket to the interface that leads to dst. It fails when there is
// none, because the socket would use chori's card.
func bind(c syscall.RawConn, dst netip.Addr) error {
	dst = dst.Unmap()
	// A socket that is tied to a card cannot reach this PC itself.
	if !Active() || dst.IsLoopback() || dst.IsUnspecified() {
		return nil
	}
	r, ok := routeTo(dst)
	if !ok {
		applog.Changed(fmt.Sprint("way ", dst.Is4()), "no network card leads to an address, IPv4=%v", dst.Is4())
		return fmt.Errorf("no network leads to %s", dst)
	}
	if r.index == loopbackIndex {
		return nil
	}
	err := Bind(c, r.index, dst.Is4())
	applog.Changed(fmt.Sprint("way ", dst.Is4()), "chori's own connections use card %d, route %s metric %d: %v", r.index, r.prefix, r.metric, err)
	return err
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

// Control is for net.Dialer. It gets the address that is dialed.
func Control(_, address string, c syscall.RawConn) error {
	dst, err := netip.ParseAddrPort(address)
	if err != nil {
		return nil
	}
	return bind(c, dst.Addr())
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

// ListenUDP opens an unconnected socket for packets to dst.
func ListenUDP(ctx context.Context, dst netip.Addr) (net.PacketConn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error { return bind(c, dst) }}
	if dst.Unmap().Is4() {
		return lc.ListenPacket(ctx, "udp4", "0.0.0.0:0")
	}
	return lc.ListenPacket(ctx, "udp6", "[::]:0")
}
