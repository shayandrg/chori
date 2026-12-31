//go:build windows || darwin

// Package realcard keeps chori's own connections off its VPN card on Windows
// and macOS, where they would loop, because that card has the default route.
package realcard

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/choriconnect/chori-core/pkg/applog"
)

const routesFor = 250 * time.Millisecond

var (
	// The LUID of chori's card on Windows and its index on macOS, 0 without one.
	card atomic.Uint64

	mu       sync.Mutex
	routes   []route
	routesAt time.Time
)

// Enter starts keeping sockets off this card.
func Enter(id uint64) {
	card.Store(id)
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
	fresh, err := readRoutes()
	if err != nil {
		return nil, err
	}
	routes, routesAt = fresh, time.Now()
	return fresh, nil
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

// DownloadControl is for downloads, which are kept off the card as well.
var DownloadControl = Control

// Control is for net.Dialer. It gets the address that is dialed.
func Control(_, address string, c syscall.RawConn) error {
	dst, err := netip.ParseAddrPort(address)
	if err != nil {
		return nil
	}
	return bind(c, dst.Addr())
}

// ListenUDP opens an unconnected socket for packets to dst.
func ListenUDP(ctx context.Context, dst netip.Addr) (net.PacketConn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error { return bind(c, dst) }}
	if dst.Unmap().Is4() {
		return lc.ListenPacket(ctx, "udp4", "0.0.0.0:0")
	}
	return lc.ListenPacket(ctx, "udp6", "[::]:0")
}
