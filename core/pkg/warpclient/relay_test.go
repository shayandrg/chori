package warpclient

import (
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/warpclient/warptest"
)

func TestRelayFindsAConnectionThatGetsThrough(t *testing.T) {
	gateway, kill := warptest.LossyGateway(t, 12)
	r, err := newRelay(Options{WireGuardGateway: func() string { return gateway }})
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	if r.endpoint() != "" {
		t.Fatal("no gateway has answered yet")
	}
	inUse := func() string {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.up.LocalAddr().String()
	}
	if !warptest.Handshake(r.addr(), 5*time.Second) {
		t.Fatal("one connection in twelve gets through, and none was found")
	}
	if r.endpoint() != gateway {
		t.Fatalf("got %q", r.endpoint())
	}

	// Aether checks a gateway, then opens its tunnel from a new socket.
	first := inUse()
	for range 3 {
		if !warptest.Handshake(r.addr(), time.Second) {
			t.Fatal("the connection that got through must be used again")
		}
	}
	if inUse() != first {
		t.Fatal("left a connection that still works")
	}

	kill()
	if !warptest.Handshake(r.addr(), 5*time.Second) || inUse() == first {
		t.Fatal("a dead connection must be replaced")
	}
}

func TestRelayStopsWithItsTunnel(t *testing.T) {
	opts := testOptions(t, "register,wg")
	opts.Variant = WireGuard
	c := start(t, opts)
	c.Stop()
	if _, err := c.relay.local.WriteToUDPAddrPort([]byte{0}, c.relay.client); err == nil {
		t.Fatal("the relay outlived its tunnel")
	}
}
