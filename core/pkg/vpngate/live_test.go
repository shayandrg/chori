package vpngate

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestLive tries real relays. CHORI_LIVE_VPNGATE limits it to some methods,
// "all" tries every one. CHORI_LIVE_RELAYS sets how many relays to try and
// CHORI_LIVE_WORKERS how many at once.
func TestLive(t *testing.T) {
	want := os.Getenv("CHORI_LIVE_VPNGATE")
	if want == "" {
		t.Skip("set CHORI_LIVE_VPNGATE to use the network")
	}
	limit, _ := strconv.Atoi(os.Getenv("CHORI_LIVE_RELAYS"))
	workers, _ := strconv.Atoi(os.Getenv("CHORI_LIVE_WORKERS"))
	if workers == 0 {
		workers = 40
	}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 6 * time.Second}).DialContext(ctx, network, addr)
	}
	relays, err := fetch(t.Context(), dial)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d relays", len(relays))
	var todo []Endpoint
	for _, m := range Methods {
		if want != "all" && !slices.Contains(strings.Split(want, ","), string(m)) {
			continue
		}
		n := 0
		for _, r := range relays {
			for _, e := range r.Endpoints() {
				if e.Method == m && (limit == 0 || n < limit) {
					todo = append(todo, e)
					n++
				}
			}
		}
	}
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		slots = make(chan struct{}, workers)
		good  = map[Method]int{}
		all   = map[Method]int{}
		why   = map[Method]map[string]int{}
	)
	for _, e := range todo {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			start := time.Now()
			got, err := loadPage(t.Context(), dial, e)
			mu.Lock()
			defer mu.Unlock()
			all[e.Method]++
			if err != nil {
				if len(todo) < 30 {
					t.Logf("%-12s %-2s %-22s %5dms  FAILED %v", e.Method, e.Country, e.Host, time.Since(start).Milliseconds(), err)
				}
				if why[e.Method] == nil {
					why[e.Method] = map[string]int{}
				}
				why[e.Method][err.Error()[strings.LastIndex(err.Error(), "->")+1:]]++
				return
			}
			good[e.Method]++
			t.Logf("%-12s %-2s %-22s %5dms  %s", e.Method, e.Country, strings.TrimSuffix(e.Host, ".opengw.net"), time.Since(start).Milliseconds(), got)
		}()
	}
	wg.Wait()
	for _, m := range Methods {
		if all[m] > 0 {
			t.Logf("%s: %d of %d work, failures %v", m, good[m], all[m], why[m])
		}
	}
}

func loadPage(ctx context.Context, dial DialFunc, e Endpoint) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	l, err := connect(ctx, dial, e)
	if err != nil {
		return "", err
	}
	n, err := newNetwork(l)
	if err != nil {
		return "", err
	}
	defer n.close()
	web := http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
		host, port, _ := net.SplitHostPort(addr)
		p, _ := strconv.Atoi(port)
		return n.dialTCP(ctx, host, uint16(p))
	}}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://www.cloudflare.com/cdn-cgi/trace", nil)
	resp, err := web.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var out []string
	for line := range strings.Lines(string(b)) {
		if strings.HasPrefix(line, "ip=") || strings.HasPrefix(line, "loc=") {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return l.config().addr.String() + " " + strings.Join(out, " "), nil
}

// TestLiveSpeed downloads through the relays named in CHORI_LIVE_SPEED, over
// each protocol they have.
func TestLiveSpeed(t *testing.T) {
	want := os.Getenv("CHORI_LIVE_SPEED")
	if want == "" {
		t.Skip("set CHORI_LIVE_SPEED to relay names")
	}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 6 * time.Second}).DialContext(ctx, network, addr)
	}
	relays, err := fetch(t.Context(), dial)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range relays {
		if !slices.Contains(strings.Split(want, ","), strings.TrimSuffix(r.Host, ".opengw.net")) {
			continue
		}
		for _, e := range r.Endpoints() {
			c, err := Start(t.Context(), Options{Endpoints: []Endpoint{e}, Dial: dial})
			if err != nil {
				t.Logf("%s: %v", e, err)
				continue
			}
			proxy, _ := url.Parse("socks5h://127.0.0.1:" + strconv.Itoa(c.Port))
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://speed.cloudflare.com/__down?bytes=50000000", nil)
			start := time.Now()
			var n int64
			resp, err := (&http.Transport{Proxy: http.ProxyURL(proxy)}).RoundTrip(req)
			first := time.Since(start)
			if err == nil {
				n, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
			cancel()
			t.Logf("%-45s first byte %5dms, %6.0f KB/s, err %v", e, first.Milliseconds(), float64(n)/1024/(time.Since(start)-first).Seconds(), err)
			c.Stop()
		}
	}
}

// TestLiveThroughput prints what several downloads at once reach each second,
// over the relay and protocol in CHORI_LIVE_THROUGHPUT, as name/method.
func TestLiveThroughput(t *testing.T) {
	want := os.Getenv("CHORI_LIVE_THROUGHPUT")
	if want == "" {
		t.Skip("set CHORI_LIVE_THROUGHPUT to name/method")
	}
	streams, _ := strconv.Atoi(os.Getenv("CHORI_LIVE_WORKERS"))
	streams = max(streams, 1)
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 6 * time.Second}).DialContext(ctx, network, addr)
	}
	relays, err := fetch(t.Context(), dial)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range relays {
		for _, e := range r.Endpoints() {
			if !slices.Contains(strings.Split(want, ","), strings.TrimSuffix(e.Host, ".opengw.net")+"/"+string(e.Method)) {
				continue
			}
			l, err := connect(t.Context(), dial, e)
			if err != nil {
				t.Logf("%s: %v", e, err)
				continue
			}
			n, err := newNetwork(l)
			if err != nil {
				t.Fatal(err)
			}
			var got atomic.Int64
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			for range streams {
				go func() {
					web := http.Transport{DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
						host, _, _ := net.SplitHostPort(addr)
						return n.dialTCP(ctx, host, 443)
					}}
					req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://speed.cloudflare.com/__down?bytes=50000000", nil)
					resp, err := web.RoundTrip(req)
					if err != nil {
						return
					}
					defer resp.Body.Close()
					buf := make([]byte, 64<<10)
					for err == nil {
						var size int
						size, err = resp.Body.Read(buf)
						got.Add(int64(size))
					}
				}()
			}
			var rate []string
			for range 12 {
				time.Sleep(time.Second)
				rate = append(rate, strconv.FormatInt(got.Swap(0)>>10, 10))
			}
			cancel()
			s := n.stack.Stats()
			t.Logf("%s, %d streams, KB per second: %s; retransmits %d, dropped out %d", e, streams, strings.Join(rate, " "),
				s.TCP.Retransmits.Value(), s.DroppedPackets.Value())
			n.close()
		}
	}
}

// TestLiveIdle leaves one link of each protocol alone for CHORI_LIVE_IDLE
// seconds and then renews the keys of the OpenVPN ones.
func TestLiveIdle(t *testing.T) {
	idle, _ := strconv.Atoi(os.Getenv("CHORI_LIVE_IDLE"))
	if idle == 0 {
		t.Skip("set CHORI_LIVE_IDLE to a number of seconds")
	}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 6 * time.Second}).DialContext(ctx, network, addr)
	}
	relays, err := fetch(t.Context(), dial)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range Methods {
		var ways []Endpoint
		for _, r := range relays {
			for _, e := range r.Endpoints() {
				if e.Method == m && e.Country != "IR" {
					ways = append(ways, e)
				}
			}
		}
		t.Run(string(m), func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
			defer cancel()
			n, e, err := race(ctx, Options{Dial: dial, OnLog: func(string) {}}, ways)
			if err != nil {
				t.Fatal(err)
			}
			defer n.close()
			began := time.Now()
			select {
			case <-n.done:
				t.Fatalf("%s was lost after %.0fs", e, time.Since(began).Seconds())
			case <-time.After(time.Duration(idle) * time.Second):
			}
			if err := n.check(t.Context()); err != nil {
				t.Fatalf("%s went silent: %v", e, err)
			}
			v, ok := n.link.(*openVPN)
			if !ok {
				t.Logf("%s lasted", e)
				return
			}
			v.renew(v.channel(1))
			if v.sendID.Load() != 1 {
				t.Fatalf("%s did not renew its keys: %v", e, v.err)
			}
			if err := n.check(t.Context()); err != nil {
				t.Fatalf("%s went silent with new keys: %v", e, err)
			}
			t.Logf("%s lasted, and works with new keys", e)
		})
	}
}
