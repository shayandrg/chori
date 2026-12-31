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
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
)

func TestDemandDue(t *testing.T) {
	start := time.Unix(1000, 0)
	var d demand
	step := func(sec int, conns, tcp uint64, down int64, wantCheck, wantWeak bool, what string) {
		t.Helper()
		check, weak := d.due(start.Add(time.Duration(sec)*time.Second), defaultHealthRules, 1, usage{conns, tcp, down})
		if check != wantCheck || weak != wantWeak {
			t.Fatalf("%s: at %d s check is %v, weak is %v", what, sec, check, weak)
		}
	}
	step(0, 0, 0, 100, false, false, "first look")
	step(60, 0, 0, 100, false, false, "nobody uses it")
	step(61, 1, 1, 100, false, false, "an app just asked")
	step(66, 1, 1, 100, false, false, "still early")
	step(67, 1, 1, 100, true, false, "no answer")
	step(68, 2, 2, 100, false, false, "checked a moment ago")
	step(96, 3, 3, 100, false, false, "still in the pause")
	step(97, 3, 3, 100, true, false, "apps still get nothing")

	step(200, 9, 9, 200, false, false, "a few bytes for many connections")
	step(214, 9, 9, 200, false, false, "too early to call it weak")
	step(215, 9, 9, 200, true, true, "next to nothing came back")
	step(230, 20, 20, 300, false, false, "again")
	step(245, 20, 20, 300, false, false, "weak checks are rare")

	step(600, 40, 40, 300+200_000, false, false, "normal use")
	step(615, 40, 40, 300+200_000, false, false, "normal use needs no check")
	step(700, 60, 40, 300+200_400, false, false, "lookups")
	step(715, 60, 40, 300+200_400, false, false, "small answers to lookups are normal")

	d = demand{}
	step(0, 0, 0, 0, false, false, "first look")
	step(1, 1, 1, 0, false, false, "asked")
	next := func(sec int) bool {
		check, _ := d.due(start.Add(time.Duration(sec)*time.Second), defaultHealthRules, 2, usage{1, 1, 0})
		return check
	}
	if next(8) {
		t.Fatal("a new route must start from zero")
	}
}

func TestFirstOpen(t *testing.T) {
	sites := map[string][]string{"a.ir": nil, "b.ir": nil}
	for name, tc := range map[string]struct {
		open map[string]bool
		want string
	}{
		"both down": {nil, ""},
		"one opens": {map[string]bool{"b.ir": true}, "b.ir"},
	} {
		got := firstOpen(context.Background(), sites, func(_ context.Context, host string, _ []string) error {
			if tc.open[host] {
				return nil
			}
			return errors.New("closed")
		})
		if got != tc.want {
			t.Fatalf("%s: got %q", name, got)
		}
	}
	start := time.Now()
	got := firstOpen(context.Background(), sites, func(ctx context.Context, host string, _ []string) error {
		if host == "a.ir" {
			return nil
		}
		<-ctx.Done()
		return ctx.Err()
	})
	if got != "a.ir" || time.Since(start) > time.Second {
		t.Fatalf("waited %v for a site that hangs, got %q", time.Since(start), got)
	}
}

// startSilentServer takes connections and never answers.
func startSilentServer(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(io.Discard, c) }()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func socksRoute(id string, port int) model.ConfigNode {
	node, _, _ := parser.ParseURI(fmt.Sprintf("socks://127.0.0.1:%d#%s", port, id))
	node.ID = id
	return node
}

type healthRig struct {
	*testing.T
	eng    *Engine
	client *http.Client
	port   int
	site   atomic.Value // what openSite returns
	asked  atomic.Int32 // how often the sites were asked
}

func newHealthRig(t *testing.T) *healthRig {
	r := &healthRig{T: t, eng: newQuietEngine(t), port: allocFreePort(t)}
	t.Cleanup(r.eng.Close)
	r.site.Store("time.ir")
	r.eng.openSite = func(context.Context) string { r.asked.Add(1); return r.site.Load().(string) }
	r.eng.health = healthRules{
		silent: time.Second, weak: 2 * time.Second,
		ask: 900 * time.Millisecond, hurry: 400 * time.Millisecond, pull: 1500 * time.Millisecond,
		pullURL: "http://198.51.100.88/pull", pullBytes: 100 << 10,
		recheck: 700 * time.Millisecond, offline: 300 * time.Millisecond,
	}
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", r.port))
	r.client = &http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true, Proxy: http.ProxyURL(proxyURL)},
	}
	return r
}

func (r *healthRig) connect(node model.ConfigNode) {
	r.Helper()
	st, err := r.eng.Connect(model.ConnectRequest{
		ChainID: node.ID, Hop: node, Mode: model.ModeLocalProxy, Direct: true,
		HttpPort: r.port, AllowLan: boolPtr(false),
	})
	if err != nil {
		r.Fatal(err)
	}
	if st.Trouble != "" {
		r.Fatalf("a new route starts with trouble %q", st.Trouble)
	}
}

func (r *healthRig) get(path string) (int, error) {
	resp, err := r.client.Get("http://198.51.100.88" + path)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	n, _ := io.Copy(io.Discard, resp.Body)
	return int(n), nil
}

func (r *healthRig) waitFor(want string) {
	r.Helper()
	for end := time.Now().Add(12 * time.Second); r.eng.Status().Trouble != want; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			r.Fatalf("trouble is %q, want %q", r.eng.Status().Trouble, want)
		}
	}
}

// startSwitchableRoute is a SOCKS route to web that goes silent when told to.
func startSwitchableRoute(t *testing.T, web *httptest.Server, dead *atomic.Bool) int {
	t.Helper()
	target := web.Listener.Addr().String()
	socks, closeSocks := startTestSocks5Server(t, map[string]string{
		"198.51.100.88": target, "www.gstatic.com": target, "cp.cloudflare.com": target,
	}, nil)
	t.Cleanup(closeSocks)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if dead.Load() {
					_, _ = io.Copy(io.Discard, c)
					return
				}
				up, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(socks)))
				if err != nil {
					return
				}
				defer up.Close()
				go func() { _, _ = io.Copy(up, c); _ = up.Close() }()
				_, _ = io.Copy(c, up)
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func startHealthWeb(t *testing.T, stall *atomic.Bool) *httptest.Server {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pull":
			_, _ = io.WriteString(w, strings.Repeat("x", 20<<10))
			if stall != nil && stall.Load() {
				_ = http.NewResponseController(w).Flush()
				<-r.Context().Done()
				return
			}
			_, _ = io.WriteString(w, strings.Repeat("x", 100<<10))
		case "/tiny":
			_, _ = io.WriteString(w, "x")
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(web.Close)
	return web
}

func TestDeadRouteIsReportedAndReplaced(t *testing.T) {
	r := newHealthRig(t)
	var alive atomic.Bool
	good := startSwitchableRoute(t, startHealthWeb(t, nil), &alive)

	r.connect(socksRoute("cdn-dead", startSilentServer(t)))
	id, events := r.eng.Subscribe()
	defer r.eng.Unsubscribe(id)
	time.Sleep(1500 * time.Millisecond)
	if r.asked.Load() != 0 {
		t.Fatal("checked a route that nobody uses")
	}
	go func() { _, _ = r.get("/") }()
	r.waitFor(model.TroubleDead)
	for told := false; !told; {
		select {
		case ev := <-events:
			st, ok := ev.Payload.(model.EngineStatus)
			told = ok && st.Trouble == model.TroubleDead
		case <-time.After(3 * time.Second):
			t.Fatal("the app was not told")
		}
	}

	r.connect(socksRoute("cdn-good", good))
	if _, err := r.get("/"); err != nil {
		t.Fatalf("the new route does not work: %v", err)
	}
	time.Sleep(1500 * time.Millisecond)
	if got := r.eng.Status().Trouble; got != "" {
		t.Fatalf("the check of the old route blames the new one: %q", got)
	}

	// The next dead route is noticed too.
	r.connect(socksRoute("cdn-dead", startSilentServer(t)))
	go func() { _, _ = r.get("/") }()
	r.waitFor(model.TroubleDead)
}

func TestInternetDownIsNotBlamedOnTheRoute(t *testing.T) {
	r := newHealthRig(t)
	var dead atomic.Bool
	r.connect(socksRoute("cdn-1", startSwitchableRoute(t, startHealthWeb(t, nil), &dead)))
	if _, err := r.get("/"); err != nil {
		t.Fatal(err)
	}

	dead.Store(true)
	r.site.Store("")
	go func() { _, _ = r.get("/") }()
	r.waitFor(model.TroubleOffline)

	// The line is back and the route is not.
	r.site.Store("digikala.com")
	r.waitFor(model.TroubleDead)

	// The route recovers by itself, without any app asking.
	dead.Store(false)
	r.waitFor("")
}

func TestVeryLittleTrafficIsReported(t *testing.T) {
	r := newHealthRig(t)
	var dead, stall atomic.Bool
	r.connect(socksRoute("cdn-1", startSwitchableRoute(t, startHealthWeb(t, &stall), &dead)))
	trickle := func() {
		for range 8 {
			_, _ = r.get("/tiny")
			time.Sleep(200 * time.Millisecond)
		}
	}
	trickle()
	time.Sleep(3 * time.Second)
	if got := r.eng.Status().Trouble; got != "" || r.asked.Load() != 0 {
		t.Fatalf("small answers over a good route: trouble %q, sites asked %d times", got, r.asked.Load())
	}

	r.connect(socksRoute("cdn-2", startSwitchableRoute(t, startHealthWeb(t, &stall), &dead)))
	stall.Store(true)
	trickle()
	r.waitFor(model.TroubleWeak)
	stall.Store(false)
	r.waitFor("")
}
