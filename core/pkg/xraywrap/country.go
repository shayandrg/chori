package xraywrap

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/choriconnect/chori-core/pkg/ipcountry"
	"github.com/choriconnect/chori-core/pkg/model"
)

// Place is where an address leads.
type Place struct {
	Country    string // two letters, empty when unknown
	Cloudflare bool
}

// How long an answer about a datacenter counts, and how long to wait after a
// question without one.
const (
	datacenterFor   = 10 * time.Minute
	noDatacenterFor = time.Minute
)

type datacenter struct {
	country string
	until   time.Time
}

var (
	datacentersMu sync.Mutex
	datacenters   = map[netip.Prefix]datacenter{}
)

// blockOf returns the /24 of ip, or the /48 for IPv6. The internet has no routes
// for less, so all of a block leads to one datacenter.
func blockOf(ip string) netip.Prefix {
	addr, _ := netip.ParseAddr(ip)
	addr, bits := addr.Unmap(), 24
	if addr.Is6() {
		bits = 48
	}
	block, _ := addr.Prefix(bits)
	return block
}

// KnownPlace is PlaceOf without asking anyone. known is false when PlaceOf
// would ask.
func KnownPlace(ip string) (place Place, known bool) {
	if !ipcountry.IsCloudflare(ip) {
		return Place{Country: ipcountry.Of(ip)}, true
	}
	datacentersMu.Lock()
	defer datacentersMu.Unlock()
	last := datacenters[blockOf(ip)]
	return Place{Country: last.country, Cloudflare: true}, time.Now().Before(last.until)
}

// PlaceOf finds where ip leads. Cloudflare uses the same addresses in all its
// datacenters and tables put them in the US, so there it asks, outside a
// running VPN, which datacenter answers.
func PlaceOf(ctx context.Context, ip string, bindIfIndex uint32, sockMark int32) Place {
	place, known := KnownPlace(ip)
	if known {
		return place
	}
	block, keep := blockOf(ip), datacenterFor
	if country := askDatacenter(ctx, ip, bindIfIndex, sockMark); country != "" {
		place.Country = country
	} else if ctx.Err() != nil {
		return place
	} else {
		keep = noDatacenterFor
	}
	datacentersMu.Lock()
	defer datacentersMu.Unlock()
	datacenters[block] = datacenter{place.Country, time.Now().Add(keep)}
	return place
}

// askDatacenter returns the country of the datacenter that answers at ip. Tests
// replace it.
var askDatacenter = func(ctx context.Context, ip string, bindIfIndex uint32, sockMark int32) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	first := blockOf(ip).Addr().Next().String()
	pages := []struct {
		scheme, target string
		tries          int
	}{
		{"http", net.JoinHostPort(ip, "80"), 1},
		// WARP gateways have only HTTPS, and just some of the servers behind one
		// answer it. The others refuse at once.
		{"https", net.JoinHostPort(ip, "443"), 12},
		{"https", net.JoinHostPort(first, "443"), 1},
	}
	countries := make(chan string, len(pages))
	for _, page := range pages {
		go func() {
			country := ""
			for try := 0; try < page.tries && country == "" && ctx.Err() == nil; try++ {
				trace := readTrace(ctx, page.scheme+"://www.cloudflare.com/cdn-cgi/trace", func(ctx context.Context, _ string) (net.Conn, error) {
					return DialDirect(ctx, "tcp", page.target, bindIfIndex, sockMark, 3*time.Second)
				})
				country = ipcountry.OfColo(traceValue(trace, "colo"))
			}
			countries <- country
		}()
	}
	for range pages {
		if country := <-countries; country != "" {
			return country
		}
	}
	return ""
}

// Places finds where each address leads: an IP, or a host name that is
// resolved like it is for a connection. Unknown ones are left out.
func Places(ctx context.Context, addresses []string, bindIfIndex uint32, sockMark int32) map[string]Place {
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		found = map[string]Place{}
		slots = make(chan struct{}, 8)
	)
	for _, address := range addresses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			ip := ResolveIPv4Resilient(ctx, address, bindIfIndex, sockMark)
			if place := PlaceOf(ctx, ip, bindIfIndex, sockMark); place != (Place{}) {
				mu.Lock()
				defer mu.Unlock()
				found[address] = place
			}
		}()
	}
	wg.Wait()
	return found
}

// entryPlace is where the address of node leads. Its traffic can come out
// somewhere else.
func entryPlace(ctx context.Context, node model.ConfigNode, resolvedIP string) Place {
	if resolvedIP == "" {
		resolvedIP = ResolveIPv4Resilient(ctx, node.Address, 0, 0)
	}
	return PlaceOf(ctx, resolvedIP, 0, 0)
}

// Plain HTTP, because some networks break TLS to Cloudflare.
var traceURLs = []string{
	"http://www.cloudflare.com/cdn-cgi/trace",
	"http://cp.cloudflare.com/cdn-cgi/trace",
}

// HomeCountry asks Cloudflare, outside any VPN or proxy, which country this
// device is online in. It is empty when nobody answers.
func HomeCountry(ctx context.Context, bindIfIndex uint32, sockMark int32) string {
	for _, url := range traceURLs {
		trace := readTrace(ctx, url, func(ctx context.Context, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ip := ResolveIPv4Resilient(ctx, host, bindIfIndex, sockMark)
			return DialDirect(ctx, "tcp", net.JoinHostPort(ip, port), bindIfIndex, sockMark, 5*time.Second)
		})
		if country := traceCountry(trace); country != "" {
			return country
		}
	}
	return ""
}

// readTrace returns the page at url, or nothing.
func readTrace(ctx context.Context, url string, dial func(ctx context.Context, addr string) (net.Conn, error)) string {
	client := &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				return dial(ctx, addr)
			},
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	return string(body)
}

// traceCountry reads the "loc" line, which is XX or T1 for no country.
func traceCountry(trace string) string {
	code := traceValue(trace, "loc")
	if len(code) != 2 || code == "XX" || strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return ""
	}
	return code
}

func traceValue(trace, key string) string {
	for line := range strings.Lines(trace) {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), key+"="); ok {
			return value
		}
	}
	return ""
}
