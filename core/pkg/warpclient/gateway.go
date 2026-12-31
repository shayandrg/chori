package warpclient

import (
	"context"
	"crypto/tls"
	"fmt"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	utls "github.com/refraction-networking/utls"
)

const (
	gatewayWorkers = 32
	gatewaysWanted = 8 // as many as Aether remembers
	gatewayTimeout = 3 * time.Second
	gatewaySearch  = 12 * time.Second
	// Enough for Aether to try its best HTTP/3 gateways on every port.
	http3Attempt = 22 * time.Second
	// Now and then a connection to a good gateway stalls, and a new one works.
	http2Attempt = 12 * time.Second
	gatewayPace  = 200 * time.Millisecond // the least time for an address that fails
	// A known gateway answers in a few seconds or that attempt is lost.
	gatewayAttempt = 8 * time.Second
)

var peerLine = regexp.MustCompile(`(?m)^peer = "([^"]+)"`)

func hasIPv6(mark int) bool {
	conn, err := (&net.Dialer{Control: markSocket(mark)}).Dial("udp6", "[2606:4700:103::1]:443")
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func findGateways(ctx context.Context, variant, serverName string, mark int) []string {
	if variant == HTTP3IPv6 {
		return findQUICGateways(ctx, http3Gateways6(), mark)
	}
	return findHTTP2Gateways(ctx, variant == HTTP2IPv6, serverName, mark)
}

// http2Gateways returns every address of the ranges that serve WARP over
// HTTP/2, in a random order.
func http2Gateways(ipv6 bool) []string {
	var addrs []string
	for _, n := range rand.Perm(512) {
		// The IPv6 range answers everywhere. Its first address refuses HTTP/2.
		addr := fmt.Sprintf("[2606:4700:103::a29f:%x]:443", 198<<8+n)
		if !ipv6 {
			addr = fmt.Sprintf("162.159.%d.%d:443", 198+n/256, n%256)
		}
		addrs = append(addrs, addr)
	}
	return addrs
}

// findHTTP2Gateways looks through the addresses that serve WARP over HTTP/2 for
// some that answer. Aether spreads its own search over seven ports and stops
// after 45 seconds, which is often too short on a filtered network.
func findHTTP2Gateways(ctx context.Context, ipv6 bool, serverName string, mark int) []string {
	return searchGateways(ctx, ipv6, func(ctx context.Context, addr string) bool {
		return gatewayAnswers(ctx, addr, serverName, mark)
	})
}

func searchGateways(ctx context.Context, ipv6 bool, answers func(ctx context.Context, addr string) bool) []string {
	ctx, cancel := context.WithTimeout(ctx, gatewaySearch)
	defer cancel()
	addrs := make(chan string)
	go func() {
		defer close(addrs)
		for {
			for _, addr := range http2Gateways(ipv6) {
				select {
				case addrs <- addr:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	var (
		mu    sync.Mutex
		found []string
		wg    sync.WaitGroup
	)
	for range gatewayWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for addr := range addrs {
				pace := time.After(gatewayPace)
				if !answers(ctx, addr) {
					// Without a network every dial fails at once.
					select {
					case <-pace:
					case <-ctx.Done():
					}
					continue
				}
				mu.Lock()
				if len(found) < gatewaysWanted && !slices.Contains(found, addr) {
					found = append(found, addr)
				}
				if len(found) == 1 {
					// One is enough to start. Take what else comes quickly.
					time.AfterFunc(time.Second, cancel)
				}
				if len(found) == gatewaysWanted {
					cancel()
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return found
}

func gatewayAnswers(ctx context.Context, addr, serverName string, mark int) bool {
	ctx, cancel := context.WithTimeout(ctx, gatewayTimeout)
	defer cancel()
	conn, err := (&net.Dialer{Control: markSocket(mark)}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	defer conn.Close()
	// Only whether it answers matters here. Aether verifies the tunnel itself.
	// The filter judges the handshake, so it has to look like the one that
	// Aether sends to this name.
	if serverName == chrome.serverName {
		return utls.UClient(conn, &utls.Config{
			ServerName: serverName, InsecureSkipVerify: true,
		}, utls.HelloChrome_Auto).HandshakeContext(ctx) == nil
	}
	return tls.Client(conn, &tls.Config{
		ServerName: serverName, InsecureSkipVerify: true, NextProtos: []string{"h2"},
	}).HandshakeContext(ctx) == nil
}

// withRemembered adds the gateway that worked last for t to peers. It goes
// second: it may be gone, the first just answered.
func withRemembered(peers []string, dir string, t transport) []string {
	remembered, _ := os.ReadFile(rememberedFile(dir, t))
	m := peerLine.FindSubmatch(remembered)
	if m == nil {
		return peers
	}
	last := string(m[1])
	peers = slices.DeleteFunc(peers, func(p string) bool { return p == last })
	return slices.Insert(peers, min(1, len(peers)), last)
}

// prepareGateways gives Aether the gateways to try before it scans. Aether
// tries each one it remembers for up to six seconds, dead ones included, so
// its own list is always replaced.
func prepareGateways(ctx context.Context, t transport, opts Options, look disguise) {
	path := aetherGatewayFile(opts.Dir, t)
	if t.carrier != HTTP2 {
		remembered, _ := os.ReadFile(rememberedFile(opts.Dir, t))
		if remembered == nil {
			_ = os.Remove(path)
		} else {
			_ = os.WriteFile(path, remembered, 0o600)
		}
		return
	}

	peers := withRemembered(opts.FindGateways(ctx, t.id, look.serverName), opts.Dir, t)
	if len(peers) == 0 {
		_ = os.Remove(path)
		return
	}
	_ = os.WriteFile(path, gatewayList(peers), 0o600)
}

func gatewayList(peers []string) []byte {
	peers = peers[:min(len(peers), gatewaysWanted)]
	return fmt.Appendf(nil, "peer = %q\nprofile = \"firewall\"\ncarrier = \"masque-h2\"\nrecent = [\n    \"%s\",\n]\nsni = \"\"\nopener = \"\"\n",
		peers[0], strings.Join(peers, "\",\n    \""))
}

var recentGateways = regexp.MustCompile(`(?s)\nrecent = \[.*?\]`)

func rememberedFile(dir string, t transport) string {
	return filepath.Join(dir, "gateway-"+t.id+".toml")
}

// aetherGatewayFile is where Aether keeps its own list for t.
func aetherGatewayFile(dir string, t transport) string {
	return filepath.Join(dir, strings.TrimSuffix(t.file, ".toml")+"-lastconn.toml")
}

// rememberGateway keeps the gateway that just carried data for t.
func rememberGateway(dir string, t transport) {
	if raw, err := os.ReadFile(aetherGatewayFile(dir, t)); err == nil {
		_ = os.WriteFile(rememberedFile(dir, t), recentGateways.ReplaceAll(raw, nil), 0o600)
	}
}

func registered(dir string, t transport) bool {
	_, err := os.Stat(filepath.Join(dir, t.file))
	return err == nil
}
