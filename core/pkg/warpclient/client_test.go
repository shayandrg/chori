package warpclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/warpclient/warptest"
)

func testOptions(t *testing.T, mode string) Options {
	t.Helper()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("warp=on"))
	}))
	t.Cleanup(web.Close)
	wireGuard, _ := warptest.LossyGateway(t, 1)
	return Options{
		Exe:              warptest.Fake(t, mode),
		Dir:              t.TempDir(),
		ProbeURL:         web.URL,
		FindGateways:     func(context.Context, string, string) []string { return []string{warptest.Gateway} },
		WireGuardGateway: func(bool) string { return wireGuard },
		HasIPv6:          func() bool { return false },
		wireguardDelay:   300 * time.Millisecond,
		ipv6Delay:        300 * time.Millisecond,
		headStart:        300 * time.Millisecond,
		raceTimeout:      20 * time.Second,
	}
}

func start(t *testing.T, opts Options) *Client {
	t.Helper()
	began := time.Now()
	c, err := Start(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("connected over %s in %s", c.Transport, time.Since(began).Round(time.Millisecond))
	t.Cleanup(c.Stop)
	return c
}

func liveCount() (n int) {
	live.Range(func(any, any) bool { n++; return true })
	return
}

func TestFallsBackToTheTransportThatCarriesTraffic(t *testing.T) {
	for mode, want := range map[string]string{
		"register,h3": "HTTP/3",
		"register,h2": "HTTP/2",
		"register,wg": "WireGuard",
	} {
		opts := testOptions(t, mode)
		c := start(t, opts)
		if c.Transport != want {
			t.Fatalf("%s: got %s, want %s", mode, c.Transport, want)
		}
		if n := liveCount(); n != 1 {
			t.Fatalf("%s: %d processes left, want only the winner", mode, n)
		}
		if err := c.Check(context.Background(), 5*time.Second); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		c.Stop()
		if n := liveCount(); n != 0 {
			t.Fatalf("%s: %d processes left after Stop", mode, n)
		}
	}
}

func TestRegistersOnceAndOnlyWhatItNeeds(t *testing.T) {
	opts := testOptions(t, "register,h2")
	opts.wireguardDelay = 10 * time.Second
	start(t, opts).Stop()
	start(t, opts).Stop()
	var registered []string
	for _, call := range warptest.Calls(opts.Dir) {
		if strings.Contains(call, "--register") {
			registered = append(registered, call)
		}
	}
	if len(registered) != 1 || !strings.Contains(registered[0], "--register masque") {
		t.Fatalf("registrations: %q", registered)
	}
}

func TestSecondStartTriesTheLastTransportFirst(t *testing.T) {
	opts := testOptions(t, "register,h3,h2,wg")
	opts.headStart = 10 * time.Second
	if err := os.WriteFile(lastTransportFile(opts.Dir), []byte("wg\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := start(t, opts); c.Transport != "WireGuard" {
		t.Fatalf("got %s", c.Transport)
	}
}

func TestRegistrationRetriesWithFragment(t *testing.T) {
	opts := testOptions(t, "fragment,h2")
	if c := start(t, opts); c.Transport != "HTTP/2" {
		t.Fatalf("got %s", c.Transport)
	}
}

func TestReportsWhyItFailed(t *testing.T) {
	opts := testOptions(t, "h3")
	if _, err := Start(context.Background(), opts); !errors.Is(err, errRegister) || !strings.Contains(err.Error(), "api refused") {
		t.Fatalf("registration failure: %v", err)
	}

	opts = testOptions(t, "register")
	opts.raceTimeout = 2*time.Second - registerTimeout
	if _, err := Start(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "not reachable") {
		t.Fatalf("blocked network: %v", err)
	}
	if n := liveCount(); n != 0 {
		t.Fatalf("%d processes left", n)
	}
}

func TestCancelStopsEverything(t *testing.T) {
	opts := testOptions(t, "register")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(time.Second, cancel)
	started := time.Now()
	if _, err := Start(ctx, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if took := time.Since(started); took > 6*time.Second {
		t.Fatalf("cancel took %s", took)
	}
	if n := liveCount(); n != 0 {
		t.Fatalf("%d processes left", n)
	}
}

func TestRestartsOnTheSamePortAfterACrash(t *testing.T) {
	c := start(t, testOptions(t, "register,h2,crash"))
	c.childM.Lock()
	first := c.child
	c.childM.Unlock()
	<-first.exited
	deadline := time.Now().Add(10 * time.Second)
	for c.Check(context.Background(), time.Second) != nil {
		if time.Now().After(deadline) {
			t.Fatal("tunnel did not come back")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestMarkAndLogs(t *testing.T) {
	opts := testOptions(t, "register,h2")
	opts.Mark = 255
	logs := make(chan string, 100)
	opts.OnLog = func(s string) { logs <- s }
	start(t, opts).Stop()
	calls := strings.Join(warptest.Calls(opts.Dir), "\n")
	if !strings.Contains(calls, "--h2") || strings.Count(calls, "--mark 255") != strings.Count(calls, "--bind") {
		t.Fatalf("mark missing:\n%s", calls)
	}

	tail := &logTail{onWarning: func(string) {}}
	_, _ = tail.Write([]byte("[2026-12-21T20:56:56.561Z INFO  aether::provision] [+] warp enabled for device 0a1b2c3d-0a1b-0a1b-0a1b-0a1b2c3d4e5f\n"))
	if got := tail.last(); got != "warp enabled for device <device>" {
		t.Fatalf("last line %q", got)
	}
}

func TestReviveReplacesATunnelThatCarriesNothing(t *testing.T) {
	c := start(t, testOptions(t, "register,h2"))
	child := func() *process {
		c.childM.Lock()
		defer c.childM.Unlock()
		return c.child
	}
	first := child()
	c.Revive()
	if child() != first {
		t.Fatal("restarted a tunnel that works")
	}

	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if child() == first {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer web.Close()
	c.opts.ProbeURL = web.URL
	c.Revive()
	if child() == first || c.Check(context.Background(), 5*time.Second) != nil {
		t.Fatal("the dead tunnel was not replaced")
	}

	c.opts.ProbeURL = "http://127.0.0.1:1"
	ended := make(chan struct{})
	go func() { c.Revive(); close(ended) }()
	c.Stop()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("still running after Stop")
	}
}

func TestWatchRestartsATunnelThatDiesLater(t *testing.T) {
	opts := testOptions(t, "register,h2")
	opts.watchEvery, opts.watchPatience = 100*time.Millisecond, 500*time.Millisecond
	c := start(t, opts)
	child := func() *process {
		c.childM.Lock()
		defer c.childM.Unlock()
		return c.child
	}
	first := child()
	var state atomic.Int32 // 0 works, 1 one missed check, 2 dead until a restart
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if state.CompareAndSwap(1, 0) || state.Load() == 2 && child() == first {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer web.Close()
	c.opts.ProbeURL = web.URL
	ended := make(chan struct{})
	go func() { c.Watch(); close(ended) }()

	state.Store(1)
	time.Sleep(time.Second)
	if child() != first {
		t.Fatal("one missed check restarted a tunnel that works")
	}
	state.Store(2)
	for deadline := time.Now().Add(10 * time.Second); child() == first; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the dead tunnel was not replaced")
		}
	}
	c.Stop()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("still watching after Stop")
	}
}
