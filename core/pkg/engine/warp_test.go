package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
	"github.com/choriconnect/chori-core/pkg/warpclient"
	"github.com/choriconnect/chori-core/pkg/warpclient/warptest"
)

// fakeWarp makes eng run a stand-in for Aether and counts the starts.
func fakeWarp(t *testing.T, eng *Engine, mode, probe string) *int {
	exe, dir, starts := warptest.Fake(t, mode), t.TempDir(), 0
	wireGuard, _ := warptest.LossyGateway(t, 1)
	var mu sync.Mutex
	eng.startWarp = func(ctx context.Context, opts warpclient.Options) (*warpclient.Client, error) {
		mu.Lock()
		starts++
		mu.Unlock()
		opts.Exe, opts.Dir, opts.ProbeURL = exe, dir, probe
		opts.FindGateways = func(context.Context, string, string) []string { return []string{warptest.Gateway} }
		opts.WireGuardGateway = func(bool) string { return wireGuard }
		opts.HasIPv6 = func() bool { return false }
		if opts.Timeout > 0 {
			opts.Timeout = 3 * time.Second
		}
		return warpclient.Start(ctx, opts)
	}
	return &starts
}

func TestWarpCarriesTrafficToTheExitServer(t *testing.T) {
	t.Setenv("CHORI_DATA_DIR", t.TempDir())
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer web.Close()
	exitPort, closeExit := startTestSocks5Server(t, map[string]string{
		"198.51.100.99": web.Listener.Addr().String(),
	}, nil)
	defer closeExit()
	bridgePort, closeBridge := startTestSocks5Server(t, nil, nil)
	defer closeBridge()

	eng := New()
	defer eng.Close()
	starts := fakeWarp(t, eng, "register,h2", web.URL)

	req := model.ConnectRequest{
		ChainID:       warpID,
		Hop:           model.ConfigNode{ID: warpID, Protocol: "warp"},
		MainConfigURI: fmt.Sprintf("socks://127.0.0.1:%d#Exit", exitPort),
		Mode:          model.ModeLocalProxy,
		HttpPort:      allocFreePort(t),
		AllowLan:      boolPtr(false),
	}
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", req.HttpPort))
	browser := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true, Proxy: http.ProxyURL(proxyURL)},
	}
	browse := func(step string) {
		t.Helper()
		resp, err := browser.Get("http://198.51.100.99:80/")
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		defer resp.Body.Close()
		if body, _ := io.ReadAll(resp.Body); string(body) != "ok" {
			t.Fatalf("%s: got %q", step, body)
		}
	}

	st, err := eng.Connect(req)
	if err != nil {
		t.Fatal(err)
	}
	if st.ActiveChainID != warpID || st.ActiveLabel != "WARP HTTP/2" ||
		st.WarpRoute == nil || *st.WarpRoute != (model.WarpRoute{Variant: "h2", Endpoint: warptest.Gateway}) {
		t.Fatalf("status %+v, route %+v", st, st.WarpRoute)
	}
	browse("over WARP")
	first := eng.warp.client

	// A mode or setting change keeps the tunnel that already works.
	if _, err := eng.Connect(req); err != nil {
		t.Fatal(err)
	}
	if *starts != 1 || eng.warp.client != first {
		t.Fatalf("WARP was restarted (%d starts)", *starts)
	}

	bridge, _, _ := parser.ParseURI(fmt.Sprintf("socks://127.0.0.1:%d#Bridge", bridgePort))
	other := req
	other.ChainID, other.Hop = bridge.ID, bridge
	if _, err := eng.Connect(other); err != nil {
		t.Fatal(err)
	}
	if eng.warp.client != nil {
		t.Fatal("WARP kept running after switching to a bridge")
	}
	browse("over the bridge")

	// A failed switch to WARP leaves the bridge connected.
	eng.startWarp = func(context.Context, warpclient.Options) (*warpclient.Client, error) {
		return nil, errors.New("blocked")
	}
	if st, err := eng.Connect(req); err == nil || !st.Connected || st.ActiveChainID != bridge.ID {
		t.Fatalf("after a failed switch: %v, %+v", err, st)
	}
	browse("after the failed switch")
}

func TestDisconnectCancelsAWarpStart(t *testing.T) {
	t.Setenv("CHORI_DATA_DIR", t.TempDir())
	eng := New()
	defer eng.Close()
	fakeWarp(t, eng, "register", "http://127.0.0.1:1")

	result := make(chan error, 1)
	go func() {
		_, err := eng.Connect(model.ConnectRequest{
			ChainID:       warpID,
			MainConfigURI: "socks://127.0.0.1:9#Exit",
			Mode:          model.ModeLocalProxy,
			HttpPort:      allocFreePort(t),
		})
		result <- err
	}()
	time.Sleep(time.Second)
	started := time.Now()
	eng.Disconnect()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("disconnect took %s", took)
	}
}

func TestWarpIsMarkedOnlyInsideALinuxTun(t *testing.T) {
	eng := New()
	defer eng.Close()
	got := -1
	eng.startWarp = func(_ context.Context, opts warpclient.Options) (*warpclient.Client, error) {
		got = opts.Mark
		return nil, errors.New("stop here")
	}
	_, _ = eng.prepareWarp(context.Background(), &model.ConnectRequest{Mode: model.ModeTun})
	want := 0
	if runtime.GOOS == "linux" {
		want = linuxBypassMark
	}
	if got != want {
		t.Fatalf("mark %d, want %d", got, want)
	}
	if _, err := eng.prepareWarp(context.Background(), &model.ConnectRequest{Direct: true}); err == nil {
		t.Fatal("WARP must refuse a direct connection")
	}
}

func TestWarpTestCoversEveryVariant(t *testing.T) {
	t.Setenv("CHORI_DATA_DIR", t.TempDir())
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, 4<<20))
	}))
	defer web.Close()
	exitPort, closeExit := startTestSocks5Server(t, map[string]string{
		"198.51.100.99": web.Listener.Addr().String(),
	}, nil)
	defer closeExit()
	exit := fmt.Sprintf("socks://127.0.0.1:%d#Exit", exitPort)
	req := model.RouteTestRequest{
		MainConfigURI: exit, SpeedTestURL: "http://198.51.100.99:80/", SpeedTimeoutMs: 1500,
	}
	run := func(eng *Engine) map[string]model.WarpResult {
		t.Helper()
		list, err := eng.TestWarp(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		byVariant := map[string]model.WarpResult{}
		for _, r := range list {
			byVariant[r.Variant] = r
			if r.TestedAt == 0 || (r.Speed > 0) == (r.Error != "") || (r.Speed > 0) != (r.Endpoint != "") {
				t.Errorf("result %+v", r)
			}
		}
		if len(list) != 6 || len(byVariant) != 6 {
			t.Fatalf("want each variant once: %+v", list)
		}
		return byVariant
	}

	eng := New()
	defer eng.Close()
	starts := fakeWarp(t, eng, "register,h3,wg", web.URL)
	got := run(eng)
	for variant, works := range map[string]bool{"h3": true, "wg": true, "h2": false, "h2-6": false, "h3-6": false, "wg-6": false} {
		if (got[variant].Speed > 0) != works {
			t.Errorf("%s: %+v", variant, got[variant])
		}
	}
	if eng.warp.client != nil || eng.Status().Connected {
		t.Fatal("a test must not leave WARP running or connect")
	}

	// A connected WARP is measured as it is, and nothing else uses its device.
	connect := model.ConnectRequest{
		ChainID: warpID, WarpVariant: "h3", MainConfigURI: exit, Mode: model.ModeLocalProxy,
		HttpPort: allocFreePort(t), AllowLan: boolPtr(false),
	}
	if st, err := eng.Connect(connect); err != nil || st.WarpRoute.Variant != "h3" {
		t.Fatalf("%v, %+v", err, st.WarpRoute)
	}
	before, active := *starts, eng.warp.client
	got = run(eng)
	if *starts != before+2 || got["h3"].Speed == 0 || got["wg"].Speed == 0 {
		t.Fatalf("%d starts, %+v", *starts-before, got)
	}
	for _, variant := range []string{"h2", "h2-6", "h3-6"} {
		if !got[variant].Skipped {
			t.Errorf("%s shares the connected device: %+v", variant, got[variant])
		}
	}
	if eng.warp.client != active || active.Check(context.Background(), 3*time.Second) != nil {
		t.Fatal("the connected WARP must keep running")
	}

	// One variant alone still leaves the connected device to it.
	one := func(variant string) model.WarpResult {
		t.Helper()
		req := req
		req.Warp = &model.WarpRoute{Variant: variant, Endpoint: "192.0.2.77:443"}
		list, err := eng.TestWarp(context.Background(), req)
		if err != nil || len(list) != 1 || list[0].Variant != variant {
			t.Fatalf("%s alone: %+v, %v", variant, list, err)
		}
		return list[0]
	}
	before = *starts
	if r := one("h2"); !r.Skipped || *starts != before {
		t.Errorf("%+v", r)
	}
	if r := one("h3"); r.Speed == 0 || r.Endpoint != active.Endpoint() || *starts != before {
		t.Errorf("the connected WARP is measured as it is: %+v", r)
	}

	connect.WarpVariant = "wg"
	if st, err := eng.Connect(connect); err != nil || st.WarpRoute.Variant != "wg" || eng.warp.client == active {
		t.Fatalf("switching the variant: %v, %+v", err, st.WarpRoute)
	}

	// The status follows WARP to another gateway.
	eng.mu.Lock()
	eng.status.WarpRoute = &model.WarpRoute{Variant: "wg", Endpoint: "192.0.2.77:443"}
	eng.mu.Unlock()
	waitFor(t, "the gateway in use", func() bool {
		return eng.Status().WarpRoute.Endpoint == eng.warp.inUse().Endpoint()
	})

	// The old tunnel makes way for one on the same device. If that one fails,
	// nothing is connected any more.
	active = eng.warp.client
	eng.startWarp = func(context.Context, warpclient.Options) (*warpclient.Client, error) {
		if active.Check(context.Background(), time.Second) == nil {
			t.Error("two tunnels share a device")
		}
		return nil, errors.New("no gateway")
	}
	connect.WarpVariant = ""
	eng.warp.client.Mark = 1 // a tunnel that no longer fits
	if st, err := eng.Connect(connect); err == nil || st.Connected || !st.KillSwitchLocked || eng.warp.client != nil {
		t.Fatalf("after a failed restart: %v, %+v", err, st)
	}

	blocked := New()
	defer blocked.Close()
	starts = fakeWarp(t, blocked, "register", web.URL)
	got = run(blocked)
	if *starts != 6 {
		t.Fatalf("%d starts, want one per variant", *starts)
	}
	if got["h3"].Error != "No WARP gateway answered" || got["h3-6"].Error != "This network has no IPv6" {
		t.Fatalf("got %+v", got["h3"])
	}

	fakeWarp(t, blocked, "register,h2", web.URL)
	req.Warp = &model.WarpRoute{Variant: "h2", Endpoint: "192.0.2.77:443"}
	list, err := blocked.TestWarp(context.Background(), req)
	if err != nil || len(list) != 1 || list[0].Speed == 0 || list[0].Endpoint != "192.0.2.77:443" {
		t.Fatalf("over a known gateway: %+v, %v", list, err)
	}
}

func TestConnectingTakesOverFromAWarpTest(t *testing.T) {
	t.Setenv("CHORI_DATA_DIR", t.TempDir())
	eng := New()
	defer eng.Close()
	// WireGuard has a device of its own, so it is left out of the count.
	var running atomic.Int32
	started := make(chan struct{}, 2)
	eng.startWarp = func(ctx context.Context, opts warpclient.Options) (*warpclient.Client, error) {
		if opts.Variant == warpclient.WireGuard {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if running.Add(1) > 1 {
			t.Error("two WARP clients at once")
		}
		started <- struct{}{}
		<-ctx.Done()
		running.Add(-1)
		return nil, ctx.Err()
	}
	test := func() chan error {
		result := make(chan error, 1)
		go func() {
			_, err := eng.TestWarp(context.Background(), model.RouteTestRequest{MainConfigURI: "socks://127.0.0.1:9#Exit"})
			result <- err
		}()
		<-started
		return result
	}

	first := test()
	if _, err := eng.TestWarp(context.Background(), model.RouteTestRequest{MainConfigURI: "socks://127.0.0.1:9#Exit"}); err == nil {
		t.Fatal("a second test must be refused")
	}
	connected := make(chan error, 1)
	go func() {
		_, err := eng.Connect(model.ConnectRequest{
			ChainID: warpID, MainConfigURI: "socks://127.0.0.1:9#Exit",
			Mode: model.ModeLocalProxy, HttpPort: allocFreePort(t),
		})
		connected <- err
	}()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("test ended with %v", err)
	}
	<-started
	eng.CancelStart()
	if err := <-connected; !errors.Is(err, context.Canceled) {
		t.Fatalf("connect ended with %v", err)
	}

	second := test()
	eng.CancelStart()
	if err := <-second; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled test ended with %v", err)
	}
}

func TestWarpRouteCountryIsItsGateway(t *testing.T) {
	eng := New()
	for endpoint, want := range map[string]string{
		"193.0.6.139:443": "NL", "192.0.2.77:443": "", "": "",
	} {
		eng.status.WarpRoute = &model.WarpRoute{Variant: "h2", Endpoint: endpoint}
		eng.publishWarpRoute()
		if got := eng.Status().WarpRoute; got.Country != want || got.Endpoint != endpoint {
			t.Errorf("%q: %+v", endpoint, got)
		}
	}
	eng.status.WarpRoute = nil
	eng.publishWarpRoute()
	if got := eng.Status().WarpRoute; got != nil {
		t.Errorf("without WARP: %+v", got)
	}
}
