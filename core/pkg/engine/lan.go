package engine

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

// LanIP is the address other devices on the local network reach this computer
// at, or empty when it is on none.
func (e *Engine) LanIP() string {
	var card *net.Interface
	if index := e.tunMgr.PhysicalInterfaceIndex(); index != 0 {
		card, _ = net.InterfaceByIndex(int(index))
	} else if routes, err := os.Open("/proc/net/route"); err == nil {
		defer routes.Close()
		card, _ = net.InterfaceByName(defaultInterface(routes))
	}
	if card == nil {
		return ""
	}
	addrs, _ := card.Addrs()
	return privateIPv4(addrs)
}

// Countries finds where each address is, an IP or a host name.
func (e *Engine) Countries(ctx context.Context, addresses []string) map[string]string {
	return xraywrap.Countries(ctx, addresses, e.tunMgr.PhysicalInterfaceIndex(), e.tunMgr.DirectSocketMark())
}

// HomeCountry is where this device is online without a route.
func (e *Engine) HomeCountry(ctx context.Context) string {
	return xraywrap.HomeCountry(ctx, e.tunMgr.PhysicalInterfaceIndex(), e.tunMgr.DirectSocketMark())
}

func privateIPv4(addrs []net.Addr) string {
	for _, addr := range addrs {
		if p, err := netip.ParsePrefix(addr.String()); err == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
			return p.Addr().String()
		}
	}
	return ""
}

// defaultInterface reads Linux's main routing table, which leaves out the
// route of chori's own TUN.
func defaultInterface(table io.Reader) string {
	name, best := "", -1
	for lines := bufio.NewScanner(table); lines.Scan(); {
		f := strings.Fields(lines.Text())
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		if metric, err := strconv.Atoi(f[6]); err == nil && (best < 0 || metric < best) {
			name, best = f[0], metric
		}
	}
	return name
}
