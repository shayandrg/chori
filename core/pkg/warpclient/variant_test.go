package warpclient

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/warpclient/warptest"
)

func TestRunsOnlyTheVariantAskedFor(t *testing.T) {
	for variant, flag := range map[string]string{
		HTTP3: "--h3 -4", HTTP2: "--h2 -4", WireGuard: "--wg",
		HTTP3IPv6: "--h3 -6", HTTP2IPv6: "--h2 -6", WireGuardIPv6: "--wg",
	} {
		opts := testOptions(t, "register,h3,h2,wg")
		opts.HasIPv6 = func() bool { return true }
		opts.Variant = variant
		c := start(t, opts)
		gateway := warptest.Gateway
		if variant == HTTP3 {
			gateway = direct.gateway
		} else if variant == WireGuard || variant == WireGuardIPv6 {
			gateway = opts.WireGuardGateway(false)
		}
		if c.Variant != variant || c.Endpoint() != gateway {
			t.Errorf("%s: got %s at %q", variant, c.Variant, c.Endpoint())
		}
		for _, call := range warptest.Calls(opts.Dir) {
			if !strings.Contains(call, "--register") && !strings.Contains(call, flag) {
				t.Errorf("%s also ran %q", variant, call)
			}
		}
		c.Stop()
	}

	opts := testOptions(t, "register,h3")
	opts.Variant, opts.Timeout = HTTP2, time.Second
	if err := os.WriteFile(filepath.Join(opts.Dir, masqueFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if _, err := Start(context.Background(), opts); err == nil || err.Error() != "No WARP gateway answered" {
		t.Fatalf("got %v", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("gave up after %s", took)
	}
	opts.Variant = "nope"
	if _, err := Start(context.Background(), opts); err == nil {
		t.Fatal("an unknown variant must fail")
	}
}

func TestUsesOnlyTheGivenGateway(t *testing.T) {
	opts := testOptions(t, "register,h3,h2,wg")
	opts.HasIPv6 = func() bool { return true }
	wireGuard := opts.WireGuardGateway(false)
	opts.WireGuardGateway = func(bool) string { t.Error("looked for a WireGuard gateway"); return "" }
	opts.FindGateways = func(context.Context, string, string) []string { t.Error("looked for gateways"); return nil }
	for variant, gateway := range map[string]string{
		HTTP3: "192.0.2.77:500", HTTP2: "192.0.2.77:443", WireGuard: wireGuard,
		HTTP3IPv6: "[2001:db8::1]:8095", HTTP2IPv6: "[2001:db8::1]:443",
	} {
		opts.Variant, opts.Gateway = variant, gateway
		c := start(t, opts)
		if c.Variant != variant || c.Endpoint() != gateway {
			t.Errorf("%s: got %s at %q, want %q", variant, c.Variant, c.Endpoint(), gateway)
		}
		c.Stop()
	}
	if left, _ := filepath.Glob(filepath.Join(opts.Dir, "gateway-*")); len(left) != 0 {
		t.Errorf("a later start would begin with %v", left)
	}

	opts.Gateway = "192.0.2.77"
	if _, err := Start(context.Background(), opts); err == nil {
		t.Error("a gateway without a port must fail")
	}
}

func TestStartsFromTheGatewayThatLastWorked(t *testing.T) {
	opts := testOptions(t, "register,h3,h2")
	rememberDisguise(opts.Dir, transports[0], plain) // direct has no use for it
	recalled := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(opts.Dir, "recalled-"+name))
		return string(raw)
	}
	for _, variant := range []string{HTTP3, HTTP2, HTTP3} {
		opts.Variant = variant
		start(t, opts).Stop()
	}
	if got := recalled(HTTP2); !strings.Contains(got, `carrier = "masque-h2"`) {
		t.Fatalf("HTTP/2 must start from the gateways chori found: %q", got)
	}
	got := recalled(HTTP3)
	if !strings.Contains(got, `peer = "`+warptest.Gateway) || !strings.Contains(got, `carrier = "h3"`) {
		t.Fatalf("HTTP/2 in between must not lose the HTTP/3 gateway: %q", got)
	}
	if strings.Contains(got, "192.0.2.66") || !strings.Contains(got, "sni") {
		t.Fatalf("want only the working gateway: %q", got)
	}
}

func TestGatewaysForHTTP2(t *testing.T) {
	opts := testOptions(t, "register,h2")
	found := []string{"192.0.2.1:443", "192.0.2.2:443"}
	searches := 0
	opts.FindGateways = func(context.Context, string, string) []string { searches++; return found }
	list := func(peers ...string) string { return string(gatewayList(peers)) }
	recalled := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(opts.Dir, "recalled-"+name))
		return string(raw)
	}

	// Gateways from an earlier run must not cost time.
	if err := os.WriteFile(filepath.Join(opts.Dir, "aether-masque-lastconn.toml"), []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.Variant = HTTP2
	start(t, opts).Stop()
	if got := recalled("h2"); got != list(found...) {
		t.Fatalf("got %q", got)
	}
	start(t, opts).Stop()
	if got := recalled("h2"); got != list(found[0], warptest.Gateway, found[1]) {
		t.Fatalf("want the one that worked second: %q", got)
	}

	if searches != 2 {
		t.Fatalf("%d searches", searches)
	}

	// With nothing found, Aether looks for itself.
	found = nil
	_ = os.Remove(filepath.Join(opts.Dir, "gateway-h2.toml"))
	opts.Variant = HTTP2
	_ = os.Remove(filepath.Join(opts.Dir, "recalled-h2"))
	start(t, opts).Stop()
	if got := recalled("h2"); got != "" {
		t.Fatalf("got %q", got)
	}
}
