package warpclient

import (
	"bytes"
	"context"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/warpclient/warptest"
)

// tunnels returns the command lines that open a tunnel.
func tunnels(dir string) []string {
	return slices.DeleteFunc(warptest.Calls(dir), func(call string) bool {
		return strings.Contains(call, "--register")
	})
}

func TestMASQUELooksLikeChrome(t *testing.T) {
	for variant, stun := range map[string]bool{HTTP3: true, HTTP2: false, HTTP3IPv6: true, HTTP2IPv6: false} {
		opts := testOptions(t, "register,h3,h2")
		opts.HasIPv6 = func() bool { return true }
		opts.FindGateways = func(_ context.Context, v, name string) []string {
			if v != variant || name != "chatgpt.com" {
				t.Errorf("%s: asked for %s at %s", variant, name, v)
			}
			return []string{warptest.Gateway}
		}
		opts.Variant = variant
		for _, tr := range transports {
			rememberDisguise(opts.Dir, tr, chrome)
		}
		start(t, opts).Stop()
		call := tunnels(opts.Dir)[0]
		if !strings.Contains(call, "--masque-sni chatgpt.com") || !strings.Contains(call, "X25519MLKEM768") ||
			strings.Contains(call, "--opener stun") != stun {
			t.Errorf("%s: %s", variant, call)
		}
	}

	opts := testOptions(t, "register,wg")
	opts.Variant = WireGuard
	start(t, opts).Stop()
	if call := tunnels(opts.Dir)[0]; strings.Contains(call, "sni") {
		t.Errorf("WireGuard has no server name: %s", call)
	}
}

func TestStartsWithTheDisguiseThatLastWorked(t *testing.T) {
	opts := testOptions(t, "register,h2")
	opts.Variant = HTTP2
	h2 := transports[1]
	rememberDisguise(opts.Dir, h2, plain)
	start(t, opts).Stop()
	if call := tunnels(opts.Dir)[0]; strings.Contains(call, "chatgpt.com") {
		t.Fatalf("got %s", call)
	}
	if looks := disguisesFor(opts.Dir, h2); looks[0].name != "plain" || looks[1].name != "chrome" {
		t.Fatalf("got %v", looks)
	}
	if looks := disguisesFor(opts.Dir, transports[0]); looks[0].name != "direct" {
		t.Fatalf("HTTP/3 has a memory of its own: %v", looks)
	}
}

func TestHTTP3GoesStraightToAGatewayFirst(t *testing.T) {
	opts := testOptions(t, "register,h3")
	opts.Variant = HTTP3
	c := start(t, opts)
	c.Stop()
	call := tunnels(opts.Dir)[0]
	if c.Endpoint() != "162.159.198.1:500" || !strings.Contains(call, "--peer 162.159.198.1:500") ||
		!strings.Contains(call, "--opener stun") || strings.Contains(call, "sni") {
		t.Fatalf("%s: %s", c.Endpoint(), call)
	}
	rememberDisguise(opts.Dir, transports[0], plain)
	var names []string
	for _, look := range disguisesFor(opts.Dir, transports[0]) {
		names = append(names, look.name)
	}
	if !slices.Equal(names, []string{"plain", "direct", "chrome"}) {
		t.Fatalf("got %v", names)
	}
}

func TestHTTP3ScansWhenTheDirectGatewayFails(t *testing.T) {
	opts := testOptions(t, "register")
	opts.Variant, opts.Timeout = HTTP3, gatewayAttempt+2*time.Second
	if _, err := Start(context.Background(), opts); err == nil {
		t.Fatal("nothing works here")
	}
	calls := tunnels(opts.Dir)
	if len(calls) != 2 || !strings.Contains(calls[0], "--peer") || strings.Contains(calls[1], "--peer") {
		t.Fatalf("got %q", calls)
	}
}

func TestIPv6RemembersItsGateway(t *testing.T) {
	opts := testOptions(t, "register,h3")
	opts.HasIPv6 = func() bool { return true }
	opts.Variant = HTTP3IPv6
	found := []string{"[2001:db8::1]:443", "[2001:db8::2]:443"}
	opts.FindGateways = func(context.Context, string, string) []string { return slices.Clone(found) }
	c := start(t, opts)
	c.Stop()
	if c.Endpoint() != found[0] {
		t.Fatalf("got %s", c.Endpoint())
	}
	if got := withRemembered([]string{"a", "b"}, opts.Dir, transports[3]); !slices.Equal(got, []string{"a", found[0], "b"}) {
		t.Fatalf("got %v", got)
	}
	// Aether's own memory belongs to IPv4.
	if _, err := os.Stat(filepath.Join(opts.Dir, "recalled-h3")); err == nil {
		t.Fatal("an IPv6 tunnel read the gateways of IPv4")
	}
}

func TestWithoutIPv6(t *testing.T) {
	opts := testOptions(t, "register,h3,h2,wg")
	opts.Variant = HTTP2IPv6
	if _, err := Start(context.Background(), opts); err != errNoIPv6 {
		t.Fatalf("got %v", err)
	}
	if calls := warptest.Calls(opts.Dir); calls[0] != "" {
		t.Fatalf("ran %q", calls)
	}
}

func TestIPv6GivesUpInTime(t *testing.T) {
	opts := testOptions(t, "register")
	opts.HasIPv6 = func() bool { return true }
	opts.Variant, opts.Timeout = HTTP3IPv6, time.Second
	began := time.Now()
	if _, err := Start(context.Background(), opts); err != errNoGateway {
		t.Fatalf("got %v", err)
	}
	opts.FindGateways = func(context.Context, string, string) []string { return nil }
	if _, err := Start(context.Background(), opts); err != errNoGateway {
		t.Fatalf("got %v", err)
	}
	if took := time.Since(began); took > 8*time.Second {
		t.Fatalf("took %s", took)
	}
}

func TestGatewayAddresses(t *testing.T) {
	want := []string{
		"[2606:4700:103::1]:443", "[2606:4700:103::2]:443", "[2606:4700:103::1]:500", "[2606:4700:103::2]:8095",
	}
	all := http3Gateways6()
	for _, addr := range want {
		if !slices.Contains(all, addr) {
			t.Errorf("%s is missing", addr)
		}
	}
	for _, ipv6 := range []bool{false, true} {
		addrs := http2Gateways(ipv6)
		for range 50 {
			addrs = append(addrs, randomWireGuardGateway(ipv6))
		}
		for _, addr := range addrs {
			if a, err := netip.ParseAddrPort(addr); err != nil || a.Addr().Is6() != ipv6 {
				t.Fatalf("%q: %v", addr, err)
			}
		}
		if !slices.Contains(addrs, map[bool]string{
			false: "162.159.199.1:443", true: "[2606:4700:103::a29f:c701]:443",
		}[ipv6]) {
			t.Error("a known gateway is missing")
		}
	}
}

func TestFindsQUICGateways(t *testing.T) {
	server := func(reply []byte) string {
		pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pc.Close() })
		go func() {
			buf := make([]byte, 2048)
			for {
				n, from, err := pc.ReadFrom(buf)
				if err != nil {
					return
				}
				if n == quicProbeSize && bytes.Equal(buf[1:5], []byte{0x6b, 0x33, 0x43, 0xcf}) {
					_, _ = pc.WriteTo(reply, from)
				}
			}
		}()
		return pc.LocalAddr().String()
	}
	speaks := server([]byte{0xc0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1})
	other, silent := server([]byte("something else")), server(nil)
	if got := findQUICGateways(context.Background(), []string{silent, other, speaks}, 0); !slices.Equal(got, []string{speaks}) {
		t.Fatalf("got %v", got)
	}
	// The question may be what is filtered, so nothing is ruled out.
	if got := findQUICGateways(context.Background(), []string{silent, other}, 0); len(got) != 2 {
		t.Fatalf("got %v", got)
	}
}

func TestTheOthersWaitForTheLastTransport(t *testing.T) {
	opts := Options{wireguardDelay: 15 * time.Second, ipv6Delay: 8 * time.Second, headStart: 10 * time.Second}
	for _, last := range transports {
		for id, delay := range startDelays(last.id, opts) {
			if id == last.id && delay != 0 || id != last.id && delay < opts.headStart {
				t.Errorf("after %s, %s waits %s", last.id, id, delay)
			}
		}
	}
	if delays := startDelays("", opts); len(delays) != len(transports) || delays[HTTP3] != 0 || delays[WireGuardIPv6] != 23*time.Second {
		t.Errorf("got %v", delays)
	}
}
