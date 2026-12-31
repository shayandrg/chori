package warpclient

import (
	"context"
	"sync/atomic"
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

func TestSearchesPauseWhenEveryDialFails(t *testing.T) {
	var dials atomic.Int32
	r, err := newRelay(Options{WireGuardGateway: func() string { dials.Add(1); return "no address" }})
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	warptest.Handshake(r.addr(), 400*time.Millisecond)
	if n := dials.Load(); n < relayWave || n > 2*relayWave {
		t.Errorf("the relay dialed %d times", n)
	}

	dials.Store(0)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	searchGateways(ctx, func(context.Context, string) bool { dials.Add(1); return false })
	if n := dials.Load(); n < gatewayWorkers || n > 3*gatewayWorkers {
		t.Errorf("the gateway search dialed %d times", n)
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
