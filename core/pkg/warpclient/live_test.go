package warpclient

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveVariants connects to the real WARP with CHORI_WARP_TEST set to the
// path of Aether.
func TestLiveVariants(t *testing.T) {
	exe := os.Getenv("CHORI_WARP_TEST")
	if exe == "" {
		t.Skip("CHORI_WARP_TEST is not set")
	}
	dir := t.TempDir()
	for _, look := range []disguise{direct, chrome, plain} {
		for _, transport := range transports {
			if transport.ipv6 && !hasIPv6(0) || look.name == direct.name && transport.id != HTTP3 ||
				transport.carrier == WireGuard && look.name == plain.name {
				continue
			}
			t.Run(transport.id+"/"+look.name, func(t *testing.T) {
				rememberDisguise(dir, transport, look)
				began := time.Now()
				c, err := Start(context.Background(), Options{
					Exe: exe, Dir: dir, Variant: transport.id, Timeout: 55 * time.Second,
				})
				if err != nil {
					t.Fatal(err)
				}
				defer c.Stop()
				t.Logf("%s in %s", c.Endpoint(), time.Since(began).Round(time.Millisecond))
				if got := disguisesFor(dir, transport)[0].name; transport.carrier != WireGuard && got != look.name {
					t.Errorf("connected as %s", got)
				}
			})
		}
	}
	addrs := []string{"162.159.198.2:443", "162.159.199.1:8095", "192.0.2.1:443"}
	if got := findQUICGateways(context.Background(), addrs, 0); len(got) != 2 {
		t.Errorf("QUIC gateways: %v", got)
	}
}
