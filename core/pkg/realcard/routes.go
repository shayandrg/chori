package realcard

import "net/netip"

// route is one way out of this PC.
type route struct {
	luid   uint64
	index  uint32
	prefix netip.Prefix
	metric uint32 // route and interface metric together
}

// best picks the route Windows would take to dst if the card did not exist.
func best(routes []route, dst netip.Addr, card uint64) (route, bool) {
	dst = dst.Unmap().WithZone("")
	var found route
	ok := false
	for _, r := range routes {
		if r.luid == card || !r.prefix.Contains(dst) {
			continue
		}
		longer := r.prefix.Bits() - found.prefix.Bits()
		if !ok || longer > 0 || longer == 0 && r.metric < found.metric {
			found, ok = r, true
		}
	}
	return found, ok
}
