package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/vpngate"
	"github.com/choriconnect/chori-core/pkg/vpngate/vpngatetest"
)

// vpnGateEngine is an engine whose list holds a dead relay and two that work,
// 192.0.2.1 and 192.0.2.2. Its exit server serves a website.
func vpnGateEngine(t *testing.T) (eng *Engine, exitURI string, relays map[string]*vpngatetest.Relay) {
	eng, exitURI, relays, _ = vpnGateEngineWithExit(t)
	return eng, exitURI, relays
}

// exitServer counts its connections, and can stop answering.
type exitServer struct {
	conns  atomic.Int32
	silent atomic.Bool
}

func vpnGateEngineWithExit(t *testing.T) (eng *Engine, exitURI string, relays map[string]*vpngatetest.Relay, server *exitServer) {
	t.Setenv("CHORI_DATA_DIR", t.TempDir())
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			_, _ = w.Write(make([]byte, 4<<20))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(web.Close)
	exitPort, closeExit := startTestSocks5Server(t, map[string]string{"198.51.100.99": web.Listener.Addr().String()}, nil)
	t.Cleanup(closeExit)
	old := exitProbeURL
	exitProbeURL = "http://198.51.100.99/ok"
	t.Cleanup(func() { exitProbeURL = old })

	server = &exitServer{}
	hole, err := net.Listen("tcp", "127.0.0.1:0") // accepts and says nothing
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hole.Close() })
	toExit := func(addr string) (net.Conn, error) {
		switch addr {
		case "198.51.100.7:1080":
			server.conns.Add(1)
			if server.silent.Load() {
				return net.Dial("tcp", hole.Addr().String())
			}
			return net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", exitPort))
		case "198.51.100.99:80":
			return net.Dial("tcp", web.Listener.Addr().String())
		}
		return nil, errors.New("unknown address " + addr)
	}
	relays = map[string]*vpngatetest.Relay{
		"192.0.2.1": vpngatetest.New(t, toExit), "192.0.2.2": vpngatetest.New(t, toExit),
	}
	eng = New()
	t.Cleanup(eng.Close)
	eng.vpnGate.list = func(context.Context) ([]vpngate.Relay, error) {
		return []vpngate.Relay{
			{Host: "dead.opengw.net", IP: "192.0.2.9", TCP: 443, SSTP: 443, OVPNTCP: 443},
			{Host: "one.opengw.net", IP: "192.0.2.1", TCP: 443},
			{Host: "two.opengw.net", IP: "192.0.2.2", Country: "JP", TCP: 443},
		}, nil
	}
	start := eng.vpnGate.start
	eng.vpnGate.start = func(ctx context.Context, opts vpngate.Options) (*vpngate.Client, error) {
		opts.Dial = vpngatetest.Dial(relays)
		return start(ctx, opts)
	}
	return eng, "socks://198.51.100.7:1080#Exit", relays, server
}

// manyRelays gives the engine a list of n relays that all work.
func manyRelays(t *testing.T, eng *Engine, relays map[string]*vpngatetest.Relay, n int) {
	var list []vpngate.Relay
	for i := range n {
		ip := fmt.Sprintf("192.0.3.%d", i+1)
		relays[ip] = relays["192.0.2.1"]
		list = append(list, vpngate.Relay{Host: ip, IP: ip, TCP: 443})
	}
	eng.vpnGate.list = func(context.Context) ([]vpngate.Relay, error) { return list, nil }
	old := vpnGateReplyTimeout
	vpnGateReplyTimeout = time.Second
	t.Cleanup(func() { vpnGateReplyTimeout = old })
}

func TestVPNGateSparesTheExitServer(t *testing.T) {
	eng, exit, relays, server := vpnGateEngineWithExit(t)
	manyRelays(t, eng, relays, 12)
	req := model.RouteTestRequest{MainConfigURI: exit, SpeedTestURL: "http://198.51.100.99/big", MaxResults: 12}
	test, err := eng.TestVPNGate(t.Context(), req)
	if err != nil || len(test.Results) != 12 || test.Error != "" {
		t.Fatalf("%+v, %v", test, err)
	}
	if n := server.conns.Load(); n > 12 {
		t.Fatalf("%d connections to the exit server for 12 relays", n)
	}
	time.Sleep(700 * time.Millisecond)
	for ip, r := range relays {
		if n := r.Abandoned.Load(); n != 0 {
			t.Errorf("%s kept %d connections open", ip, n)
		}
	}
}

func TestVPNGateStopsWhenTheExitServerIsSilent(t *testing.T) {
	eng, exit, relays, server := vpnGateEngineWithExit(t)
	manyRelays(t, eng, relays, 40)
	server.silent.Store(true)
	test, err := eng.TestVPNGate(t.Context(), model.RouteTestRequest{MainConfigURI: exit, SpeedTestURL: "http://198.51.100.99/big"})
	if err != nil || test.Error == "" || len(test.Results) != 0 {
		t.Fatalf("%+v, %v", test, err)
	}
	if n := server.conns.Load(); n > 10 {
		t.Fatalf("the scan sent %d connections to a silent exit server", n)
	}

	server.conns.Store(0)
	_, err = eng.Connect(model.ConnectRequest{
		ChainID: vpnGateID, Hop: model.ConfigNode{ID: vpnGateID}, MainConfigURI: exit,
		Mode: model.ModeLocalProxy, HttpPort: allocFreePort(t), AllowLan: boolPtr(false),
	})
	if !errors.Is(err, errExitSilent) {
		t.Fatalf("connecting said %v", err)
	}
	if n := server.conns.Load(); n > 10 {
		t.Fatalf("connecting sent %d connections to a silent exit server", n)
	}

	server.silent.Store(false)
	st, err := eng.Connect(model.ConnectRequest{
		ChainID: vpnGateID, Hop: model.ConfigNode{ID: vpnGateID}, MainConfigURI: exit,
		Mode: model.ModeLocalProxy, HttpPort: allocFreePort(t), AllowLan: boolPtr(false),
	})
	if err != nil || !st.Connected {
		t.Fatalf("after it came back: %+v, %v", st, err)
	}
}

func TestVPNGateCarriesTrafficToTheExitServer(t *testing.T) {
	eng, exit, relays := vpnGateEngine(t)
	two := model.Relay{Host: "two.opengw.net", IP: "192.0.2.2", Country: "JP", Method: "ssl", Port: 443}
	one := model.Relay{Host: "one.opengw.net", IP: "192.0.2.1", Method: "ssl", Port: 443}
	req := model.ConnectRequest{
		ChainID: vpnGateID, Hop: model.ConfigNode{ID: vpnGateID, Protocol: "vpngate"}, MainConfigURI: exit,
		Mode: model.ModeLocalProxy, HttpPort: allocFreePort(t), AllowLan: boolPtr(false),
		Routing: &model.RoutingConfig{FinalAction: model.RouteProxy}, Relays: []model.Relay{two, one},
	}
	st, err := eng.Connect(req)
	if err != nil || !st.Connected {
		t.Fatalf("%+v, %v", st, err)
	}
	if st.VPNGateRelay == nil || *st.VPNGateRelay != two {
		t.Fatalf("relay %+v", st.VPNGateRelay)
	}
	get := func() error {
		conn, err := proxyDial(st.SocksPort)(t.Context(), "tcp4", "198.51.100.99:80")
		if err != nil {
			return err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		_, _ = io.WriteString(conn, "GET /ok HTTP/1.0\r\n\r\n")
		b, err := io.ReadAll(conn)
		if !strings.Contains(string(b), "204") {
			return fmt.Errorf("%q, %w", b, err)
		}
		return nil
	}
	if err := get(); err != nil {
		t.Fatal(err)
	}

	client := eng.vpnGate.client
	if _, err := eng.Connect(req); err != nil || eng.vpnGate.client != client {
		t.Fatalf("restarted a working tunnel, %v", err)
	}
	relays["192.0.2.2"].Close()
	deadline := time.Now().Add(20 * time.Second)
	for eng.Status().VPNGateRelay == nil || *eng.Status().VPNGateRelay != one {
		if time.Now().After(deadline) {
			t.Fatalf("still on %+v", eng.Status().VPNGateRelay)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := get(); err != nil {
		t.Fatalf("after moving: %v", err)
	}

	if st := eng.Disconnect(); st.Connected || eng.vpnGate.client != nil || client.Connected() {
		t.Fatal("the tunnel outlived the connection")
	}
	if eng.publishVPNGateRoute(); eng.Status().VPNGateRelay != nil {
		t.Fatal("the status still names a relay")
	}
}

// failover connects over the relay 192.0.2.2, with five others to move to.
func failover(t *testing.T, eng *Engine, exit string, relays map[string]*vpngatetest.Relay) model.Relay {
	manyRelays(t, eng, relays, 5)
	first := model.Relay{Host: "two.opengw.net", IP: "192.0.2.2", Method: "ssl", Port: 443}
	req := model.ConnectRequest{
		ChainID: vpnGateID, Hop: model.ConfigNode{ID: vpnGateID}, MainConfigURI: exit,
		Mode: model.ModeLocalProxy, HttpPort: allocFreePort(t), AllowLan: boolPtr(false),
		Relays: []model.Relay{first}, RelayPicked: true,
	}
	for i := range 5 {
		ip := fmt.Sprintf("192.0.3.%d", i+1)
		req.Relays = append(req.Relays, model.Relay{Host: ip, IP: ip, Method: "ssl", Port: 443})
	}
	if st, err := eng.Connect(req); err != nil || st.VPNGateRelay == nil || *st.VPNGateRelay != first {
		t.Fatalf("%+v, %v", st, err)
	}
	return first
}

func TestDisconnectWhileVPNGateMoves(t *testing.T) {
	eng, exit, relays := vpnGateEngine(t)
	moving := make(chan struct{})
	eng.vpnGate.moved = func() {
		close(moving)
		time.Sleep(300 * time.Millisecond) // Disconnect is waiting for the tunnel by now
		eng.publishVPNGateRoute()
	}
	failover(t, eng, exit, relays)
	relays["192.0.2.2"].Close()
	<-moving
	done := make(chan struct{})
	go func() {
		eng.Disconnect()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Disconnect hangs")
	}
}

func TestVPNGateMovesWhileTheExitServerIsSilent(t *testing.T) {
	eng, exit, relays, server := vpnGateEngineWithExit(t)
	first := failover(t, eng, exit, relays)
	server.silent.Store(true)
	relays[first.IP].Close()
	for deadline := time.Now().Add(25 * time.Second); *eng.Status().VPNGateRelay == first; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the tunnel stayed down")
		}
	}
}

func TestVPNGateUsesThePickedRelay(t *testing.T) {
	eng, exit, relays := vpnGateEngine(t)
	picked := model.Relay{Host: "two.opengw.net", IP: "192.0.2.2", Country: "JP", Method: "ssl", Port: 443}
	quick := model.Relay{Host: "one.opengw.net", IP: "192.0.2.1", Method: "ssl", Port: 443}
	relays[picked.IP].Delay.Store(int64(3 * time.Second))
	req := model.ConnectRequest{
		ChainID: vpnGateID, Hop: model.ConfigNode{ID: vpnGateID}, MainConfigURI: exit,
		Mode: model.ModeLocalProxy, HttpPort: allocFreePort(t), AllowLan: boolPtr(false),
		Relays: []model.Relay{picked, quick}, RelayPicked: true,
	}
	st, err := eng.Connect(req)
	if err != nil || st.VPNGateRelay == nil || *st.VPNGateRelay != picked {
		t.Fatalf("picked %s, got %+v, %v", picked.IP, st.VPNGateRelay, err)
	}
	eng.Disconnect()

	// Nobody waits for a picked relay that is gone.
	relays[picked.IP].Close()
	started := time.Now()
	st, err = eng.Connect(req)
	if err != nil || st.VPNGateRelay == nil || *st.VPNGateRelay != quick {
		t.Fatalf("got %+v, %v", st.VPNGateRelay, err)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Fatalf("took %v", took)
	}
}

func TestVPNGateTriesTheListWhenSavedRelaysFail(t *testing.T) {
	eng, exit, relays := vpnGateEngine(t)
	relays["192.0.2.1"].Close()
	st, err := eng.Connect(model.ConnectRequest{
		ChainID: vpnGateID, Hop: model.ConfigNode{ID: vpnGateID}, MainConfigURI: exit,
		Mode: model.ModeLocalProxy, HttpPort: allocFreePort(t), AllowLan: boolPtr(false),
		Relays: []model.Relay{{Host: "gone", IP: "192.0.2.77", Method: "ssl", Port: 443}},
	})
	if err != nil || st.VPNGateRelay == nil || st.VPNGateRelay.IP != "192.0.2.2" {
		t.Fatalf("%+v, %v", st.VPNGateRelay, err)
	}
}

func TestVPNGateTestFindsEveryWorkingRelay(t *testing.T) {
	eng, exit, relays := vpnGateEngine(t)
	id, events := eng.Subscribe()
	defer eng.Unsubscribe(id)
	req := model.RouteTestRequest{MainConfigURI: exit, SpeedTestURL: "http://198.51.100.99/big", SpeedTimeoutMs: 2000}
	test, err := eng.TestVPNGate(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if test.Total != 5 || test.Checked != 5 || len(test.Results) != 2 {
		t.Fatalf("%+v", test)
	}
	for _, r := range test.Results {
		if r.Speed <= 0 || r.DelayMs <= 0 || r.TestedAt == 0 || relays[r.IP] == nil {
			t.Errorf("%+v", r)
		}
	}
	reported := false
	for len(events) > 0 {
		ev := <-events
		reported = reported || ev.Type == "vpngate_test"
	}
	if !reported {
		t.Error("no progress was reported")
	}
	if eng.routeTest != nil || eng.vpnGate.client != nil {
		t.Error("the test left something behind")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := eng.TestVPNGate(ctx, req); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled test: %v", err)
	}
}

func TestVPNGateKeepsFastestTenWithoutStoppingScan(t *testing.T) {
	eng, exit, relays, _ := vpnGateEngineWithExit(t)
	manyRelays(t, eng, relays, 12)
	vpnGateReplyTimeout = 5 * time.Second
	for _, tc := range []struct {
		name     string
		reqMax   int
		wantKept int
	}{
		{"default 10", 0, vpnGateDefaultResults},
		{"custom 5", 5, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := model.RouteTestRequest{
				MainConfigURI: exit,
				SpeedTestURL:  "http://198.51.100.99/big",
				MaxResults:    tc.reqMax,
			}
			test, err := eng.TestVPNGate(t.Context(), req)
			if err != nil {
				t.Fatalf("TestVPNGate failed: %v", err)
			}
			if test.Total != 12 || test.Checked != 12 {
				t.Fatalf("expected full scan of 12 relays, got checked=%d total=%d", test.Checked, test.Total)
			}
			if len(test.Results) != tc.wantKept {
				t.Fatalf("expected %d fastest results, got %d", tc.wantKept, len(test.Results))
			}
			for i := 1; i < len(test.Results); i++ {
				if test.Results[i].Speed > test.Results[i-1].Speed {
					t.Fatalf("results not sorted fastest first at index %d: %d > %d", i, test.Results[i].Speed, test.Results[i-1].Speed)
				}
			}
		})
	}
}

func TestVPNGateTestsOneRelay(t *testing.T) {
	eng, exit, _ := vpnGateEngine(t)
	eng.vpnGate.list = func(context.Context) ([]vpngate.Relay, error) {
		t.Error("the list was loaded")
		return nil, nil
	}
	req := model.RouteTestRequest{MainConfigURI: exit, SpeedTestURL: "http://198.51.100.99/big"}
	for ip, works := range map[string]int{"192.0.2.2": 1, "192.0.2.9": 0} {
		req.Relay = &model.Relay{Host: "x.opengw.net", IP: ip, Method: "ssl", Port: 443}
		test, err := eng.TestVPNGate(t.Context(), req)
		if err != nil || test.Total != 1 || test.Checked != 1 || len(test.Results) != works {
			t.Fatalf("%s: %+v, %v", ip, test, err)
		}
		if works == 1 && (test.Results[0].Relay != *req.Relay || test.Results[0].Speed <= 0) {
			t.Errorf("%+v", test.Results[0])
		}
	}
}

func TestAllEndpointsStartsWithDifferentRelays(t *testing.T) {
	all := allEndpoints([]vpngate.Relay{
		{Host: "a", TCP: 1, SSTP: 1, OVPNUDP: 2}, {Host: "b", TCP: 1, SSTP: 1}, {Host: "c", L2TP: true},
	})
	seen := map[string]bool{}
	for _, e := range all {
		seen[e.Host+string(e.Method)] = true
	}
	if len(all) != 6 || len(seen) != 6 || all[0].Host != "a" || all[1].Host != "b" || all[2].Host != "c" {
		t.Fatalf("%v", all)
	}
}

// TestVPNGateLive connects through real relays to a real exit server.
// CHORI_EXIT_URI is the exit server's link.
func TestVPNGateLive(t *testing.T) {
	exit := os.Getenv("CHORI_EXIT_URI")
	if exit == "" {
		t.Skip("CHORI_EXIT_URI is not set")
	}
	t.Setenv("CHORI_DATA_DIR", t.TempDir())
	eng := New()
	defer eng.Close()
	began := time.Now()
	st, err := eng.Connect(model.ConnectRequest{
		ChainID: vpnGateID, MainConfigURI: exit, Mode: model.ModeLocalProxy,
		HttpPort: allocFreePort(t), AllowLan: boolPtr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("connected to %+v in %.1fs", *st.VPNGateRelay, time.Since(began).Seconds())
	eng.Disconnect()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	test, err := eng.TestVPNGate(ctx, model.RouteTestRequest{MainConfigURI: exit, SpeedTimeoutMs: 4000})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d of %d checked, %d work", test.Checked, test.Total, len(test.Results))
	for _, r := range test.Results {
		t.Logf("%-12s %-2s %-32s %5d ms %6d KB/s", r.Method, r.Country, r.Host, r.DelayMs, r.Speed/1000)
	}
}
