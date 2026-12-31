package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/psiphonclient"
	"github.com/choriconnect/chori-core/pkg/psiphonclient/psiphontest"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

// fakePsiphon returns a route over a stand-in for Psiphon and counts its starts.
func fakePsiphon(t *testing.T, mode string) (*psiphonRoute, *int) {
	exe, dir, starts := psiphontest.Fake(t, mode), t.TempDir(), 0
	return &psiphonRoute{
		start: func(ctx context.Context, relayOnly bool) (*psiphonclient.Client, error) {
			starts++
			return psiphonclient.Start(ctx, psiphonclient.Options{
				Exe: exe, Dir: dir, RelayOnly: relayOnly,
				Dial: func(context.Context, string) (net.Conn, error) { return nil, errors.New("offline") },
			})
		},
		check: func(context.Context, model.ConfigNode, model.ConfigNode) error { return nil },
		stage: func(string) {},
	}, &starts
}

func TestPsiphonIsReusedWhileItWorks(t *testing.T) {
	r, starts := fakePsiphon(t, "cdn")
	defer r.stop()
	up := model.EngineStatus{Connected: true, ActiveChainID: psiphonID}
	connect := func() *psiphonclient.Client {
		t.Helper()
		req := model.ConnectRequest{Mode: model.ModeLocalProxy}
		c, err := r.prepare(t.Context(), &req, model.ConfigNode{Protocol: "vless", Network: "ws"})
		if err != nil {
			t.Fatal(err)
		}
		if req.Hop.Protocol != "socks" || req.Hop.Port != c.Port {
			t.Fatalf("hop %+v", req.Hop)
		}
		r.settle(c, up, nil)
		return c
	}
	first := connect()
	begin := r.start
	r.start = func(ctx context.Context, relayOnly bool) (*psiphonclient.Client, error) {
		if first.Connected() {
			t.Error("two clients share a data folder")
		}
		return begin(ctx, relayOnly)
	}
	if connect() != first || *starts != 1 {
		t.Fatalf("restarted a working tunnel (%d starts)", *starts)
	}
	fine := r.check
	r.check = func(context.Context, model.ConfigNode, model.ConfigNode) error {
		if *starts == 1 {
			return errors.New("stuck")
		}
		return nil
	}
	if connect() == first || *starts != 2 || first.Connected() {
		t.Fatal("kept a tunnel that stopped carrying traffic")
	}
	r.check = fine
	last := r.client
	r.settle(nil, model.EngineStatus{Connected: true, ActiveChainID: "bridge"}, nil)
	if r.client != nil || last.Connected() {
		t.Fatal("Psiphon kept running after switching to a bridge")
	}
}

func TestPsiphonCarriesTrafficToTheExitServer(t *testing.T) {
	t.Setenv("CHORI_DATA_DIR", t.TempDir())
	var bigRequests atomic.Int32
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ip" {
			_, _ = io.WriteString(w, "h=127.0.0.1\nip=203.0.113.7\n")
			return
		}
		if r.URL.Path == "/big" {
			if bigRequests.Add(1) == 1 {
				panic(http.ErrAbortHandler)
			}
			time.Sleep(2 * time.Second) // slower than the limit from the settings
			_, _ = w.Write(make([]byte, 4<<20))
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer web.Close()
	exitPort, closeExit := startTestSocks5Server(t, map[string]string{
		"198.51.100.99": web.Listener.Addr().String(),
	}, nil)
	defer closeExit()

	eng := New()
	defer eng.Close()
	fake, starts := fakePsiphon(t, "all")
	exe, dir := psiphontest.Fake(t, "all"), t.TempDir()
	fake.start = func(ctx context.Context, relayOnly bool) (*psiphonclient.Client, error) {
		*starts++
		return psiphonclient.Start(ctx, psiphonclient.Options{
			Exe: exe, Dir: dir, RelayOnly: relayOnly, OnIP: eng.publishPsiphonRoute, IPURLs: []string{web.URL + "/ip"},
			Dial: func(context.Context, string) (net.Conn, error) { return nil, errors.New("offline") },
		})
	}
	eng.psiphon = fake
	req := model.ConnectRequest{
		ChainID:       psiphonID,
		Hop:           model.ConfigNode{ID: psiphonID, Protocol: "psiphon"},
		MainConfigURI: fmt.Sprintf("socks://127.0.0.1:%d#Exit", exitPort),
		Mode:          model.ModeLocalProxy,
		HttpPort:      allocFreePort(t),
		AllowLan:      boolPtr(false),
	}
	st, err := eng.Connect(req)
	if err != nil {
		t.Fatal(err)
	}
	if st.ActiveChainID != psiphonID || st.ActiveLabel != "Psiphon" {
		t.Fatalf("status %+v", st)
	}
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", req.HttpPort))
	browser := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	resp, err := browser.Get("http://198.51.100.99:80/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, _ := io.ReadAll(resp.Body); string(body) != "ok" {
		t.Fatalf("got %q", body)
	}
	want := model.PsiphonRoute{Transport: "TEST-all", IP: "203.0.113.7"}
	for began := time.Now(); ; time.Sleep(20 * time.Millisecond) {
		if got := eng.Status().PsiphonRoute; got != nil && *got == want {
			break
		}
		if time.Since(began) > 5*time.Second {
			t.Fatalf("the status names the Psiphon server as %+v", eng.Status().PsiphonRoute)
		}
	}
	running := eng.psiphon.client
	speed := model.RouteTestRequest{
		MainConfigURI: req.MainConfigURI, SpeedTestURL: "http://198.51.100.99:80/big", SpeedTimeoutMs: 1500,
	}
	res, err := eng.TestPsiphon(t.Context(), speed)
	if err != nil {
		t.Fatal(err)
	}
	if *starts != 1 || !running.Connected() || res.Speed <= 0 || res.Transport != "TEST-all" {
		t.Fatalf("testing a connected Psiphon must reuse it: %+v, %d starts", res, *starts)
	}
	eng.Disconnect()
	if *starts != 1 || eng.psiphon.client != nil || running.Connected() || eng.Status().PsiphonRoute != nil {
		t.Fatal("Psiphon kept running after disconnecting")
	}

	if _, err := eng.TestPsiphon(t.Context(), speed); err != nil {
		t.Fatal(err)
	}
	if *starts != 2 || eng.psiphon.client != nil || eng.Status().Connected {
		t.Fatal("a test must not leave Psiphon running or connect")
	}
}

func TestPsiphonStopsWhenTheExitServerIsOutOfReach(t *testing.T) {
	r, _ := fakePsiphon(t, "cdn")
	var tried model.ConfigNode
	r.check = func(_ context.Context, hop, _ model.ConfigNode) error {
		tried = hop
		return errors.New("no answer")
	}
	if _, err := r.prepare(t.Context(), &model.ConnectRequest{}, model.ConfigNode{}); err == nil {
		t.Fatal("connected without a working exit server")
	}
	if conn, err := net.DialTimeout("tcp", net.JoinHostPort(tried.Address, strconv.Itoa(tried.Port)), time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("Psiphon is still running")
	}
}

func TestPsiphonRefusesWhatItCannotCarry(t *testing.T) {
	r, starts := fakePsiphon(t, "cdn")
	if _, err := r.prepare(t.Context(), &model.ConnectRequest{Direct: true}, model.ConfigNode{}); err == nil {
		t.Fatal("accepted a direct connection")
	}
	for _, exit := range []model.ConfigNode{{Protocol: "hysteria"}, {Protocol: "vless", Network: "kcp"}} {
		if _, err := r.prepare(t.Context(), &model.ConnectRequest{}, exit); err == nil {
			t.Fatalf("accepted %+v", exit)
		}
	}
	if *starts != 0 {
		t.Fatal("started Psiphon anyway")
	}
}

func TestPsiphonStartCanBeCancelled(t *testing.T) {
	r, _ := fakePsiphon(t, "none")
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(time.Second, cancel)
	began := time.Now()
	if _, err := r.prepare(ctx, &model.ConnectRequest{}, model.ConfigNode{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("took %s", took)
	}
}

func TestConnectingOrCancellingEndsAPsiphonTest(t *testing.T) {
	t.Setenv("CHORI_DATA_DIR", t.TempDir())
	eng := New()
	defer eng.Close()
	fake, starts := fakePsiphon(t, "none")
	eng.psiphon.start = fake.start
	const exit = "socks://127.0.0.1:9#Exit"
	run := func(what func(context.Context) error, want int) chan error {
		t.Helper()
		result := make(chan error, 1)
		go func() { result <- what(t.Context()) }()
		for began := time.Now(); *starts < want; time.Sleep(20 * time.Millisecond) {
			if time.Since(began) > 10*time.Second {
				t.Fatal("did not start")
			}
		}
		return result
	}
	test := func(ctx context.Context) error {
		_, err := eng.TestPsiphon(ctx, model.RouteTestRequest{MainConfigURI: exit})
		return err
	}
	first := run(test, 1)
	connect := run(func(context.Context) error {
		_, err := eng.Connect(model.ConnectRequest{
			ChainID: psiphonID, MainConfigURI: exit, Mode: model.ModeLocalProxy, HttpPort: allocFreePort(t),
		})
		return err
	}, 2)
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("test ended with %v", err)
	}
	eng.CancelStart()
	if err := <-connect; !errors.Is(err, context.Canceled) {
		t.Fatalf("connect ended with %v", err)
	}
	second := run(test, 3)
	eng.CancelStart()
	if err := <-second; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled test ended with %v", err)
	}
}

func TestPsiphonUsesOnlyTheRelayInsideALinuxTun(t *testing.T) {
	var got bool
	r := &psiphonRoute{start: func(_ context.Context, relayOnly bool) (*psiphonclient.Client, error) {
		got = relayOnly
		return nil, errors.New("stop here")
	}, stage: func(string) {}}
	_, _ = r.prepare(t.Context(), &model.ConnectRequest{Mode: model.ModeTun}, model.ConfigNode{})
	if got != (runtime.GOOS == "linux") {
		t.Fatalf("relay only: %v", got)
	}
}

// TestPsiphonLive connects through the real Psiphon network to a real exit
// server. CHORI_PSIPHON_EXE is a client built by cmd/build-psiphon, and
// CHORI_EXIT_URI is the exit server's link.
func TestPsiphonLive(t *testing.T) {
	exe, exit := os.Getenv("CHORI_PSIPHON_EXE"), os.Getenv("CHORI_EXIT_URI")
	if exe == "" || exit == "" {
		t.Skip("CHORI_PSIPHON_EXE or CHORI_EXIT_URI is not set")
	}
	t.Setenv("CHORI_DATA_DIR", t.TempDir())
	eng := New()
	defer eng.Close()
	eng.psiphon.start = func(ctx context.Context, relayOnly bool) (*psiphonclient.Client, error) {
		return psiphonclient.Start(ctx, psiphonclient.Options{
			Exe: exe, Dir: t.TempDir(), RelayOnly: relayOnly,
			Dial: func(ctx context.Context, addr string) (net.Conn, error) {
				return xraywrap.DialDirect(ctx, "tcp", addr, eng.tunMgr.PhysicalInterfaceIndex(), 0, 10*time.Second)
			},
			OnLog: func(s string) { t.Log(s) },
		})
	}
	began := time.Now()
	req := model.ConnectRequest{
		ChainID: psiphonID, MainConfigURI: exit, Mode: model.ModeLocalProxy,
		HttpPort: allocFreePort(t), AllowLan: boolPtr(false),
	}
	if _, err := eng.Connect(req); err != nil {
		t.Fatal(err)
	}
	t.Logf("connected in %.1fs", time.Since(began).Seconds())
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", req.HttpPort))
	browser := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	for range 3 {
		began = time.Now()
		resp, err := browser.Get("https://www.gstatic.com/generate_204")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		t.Logf("%s in %d ms", resp.Status, time.Since(began).Milliseconds())
	}
	began = time.Now()
	if resp, err := browser.Get("https://speed.cloudflare.com/__down?bytes=5000000"); err == nil {
		n, _ := io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		t.Logf("%d KB/s", int(float64(n)/1000/time.Since(began).Seconds()))
	}
	result, err := eng.TestPsiphon(context.Background(), model.RouteTestRequest{MainConfigURI: exit})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("speed test %+v", result)
}
