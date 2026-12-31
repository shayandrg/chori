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
)

const (
	gatewayName    = "www.cloudflare.com"
	gatewayWorkers = 32
	gatewaysWanted = 8 // as many as Aether remembers
	gatewayTimeout = 3 * time.Second
	gatewaySearch  = 12 * time.Second
	gatewayPace    = 200 * time.Millisecond // the least time for an address that fails
	http2Attempt   = 25 * time.Second
	// A known gateway answers in a few seconds or that attempt is lost.
	http2AttemptOne = 8 * time.Second
)

var peerLine = regexp.MustCompile(`(?m)^peer = "([^"]+)"`)

// findGateways looks through the addresses that serve WARP over HTTP/2 for
// some that answer. Aether spreads its own search over seven ports and stops
// after 45 seconds, which is often too short on a filtered network.
func findGateways(ctx context.Context, mark int) []string {
	return searchGateways(ctx, func(ctx context.Context, addr string) bool { return gatewayAnswers(ctx, addr, mark) })
}

func searchGateways(ctx context.Context, answers func(ctx context.Context, addr string) bool) []string {
	ctx, cancel := context.WithTimeout(ctx, gatewaySearch)
	defer cancel()
	addrs := make(chan string)
	go func() {
		defer close(addrs)
		for {
			for _, host := range rand.Perm(256) {
				select {
				case addrs <- fmt.Sprintf("162.159.198.%d:443", host):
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

func gatewayAnswers(ctx context.Context, addr string, mark int) bool {
	ctx, cancel := context.WithTimeout(ctx, gatewayTimeout)
	defer cancel()
	conn, err := (&net.Dialer{Control: markSocket(mark)}).DialContext(ctx, "tcp4", addr)
	if err != nil {
		return false
	}
	defer conn.Close()
	// Only whether it answers matters here. Aether verifies the tunnel itself.
	return tls.Client(conn, &tls.Config{
		ServerName: gatewayName, InsecureSkipVerify: true, NextProtos: []string{"h2"},
	}).HandshakeContext(ctx) == nil
}

// prepareGateways gives Aether the gateways to try before it scans. Aether
// tries each one it remembers for up to six seconds, dead ones included, so
// its own list is always replaced.
func prepareGateways(ctx context.Context, t transport, opts Options) {
	remembered, _ := os.ReadFile(rememberedFile(opts.Dir, t))
	path := aetherGatewayFile(opts.Dir, t)
	if t.id != HTTP2 {
		if remembered == nil {
			_ = os.Remove(path)
		} else {
			_ = os.WriteFile(path, remembered, 0o600)
		}
		return
	}

	peers := opts.FindGateways(ctx)
	if m := peerLine.FindSubmatch(remembered); m != nil {
		last := string(m[1])
		peers = slices.DeleteFunc(peers, func(p string) bool { return p == last })
		// The last one goes second: it may be gone, the first just answered.
		peers = slices.Insert(peers, min(1, len(peers)), last)
	}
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
	if t.id == WireGuard {
		return
	}
	if raw, err := os.ReadFile(aetherGatewayFile(dir, t)); err == nil {
		_ = os.WriteFile(rememberedFile(dir, t), recentGateways.ReplaceAll(raw, nil), 0o600)
	}
}

func registered(dir string, t transport) bool {
	_, err := os.Stat(filepath.Join(dir, t.file))
	return err == nil
}
