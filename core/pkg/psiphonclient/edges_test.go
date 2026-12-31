package psiphonclient

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestScansAgainAfterAnOutage(t *testing.T) {
	web := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Served-By", "cache-test")
	}))
	defer web.Close()
	var online atomic.Bool
	var scans atomic.Int32
	logs := make(chan string, 4)
	s := &edgeScan{
		ctx:  t.Context(),
		host: "front.example",
		dial: func(ctx context.Context, _ string) (net.Conn, error) {
			if !online.Load() {
				return nil, errors.New("offline")
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", web.Listener.Addr().String())
		},
		candidates: func() []string { scans.Add(1); return []string{"192.0.2.1"} },
		onLog:      func(l string) { logs <- l },
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	rested := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.began, s.ended = s.began.Add(-time.Minute), s.ended.Add(-time.Minute)
	}

	s.start()
	for range 3 {
		if edge := s.pick(ctx); edge != "" {
			t.Fatalf("picked %q without a network", edge)
		}
	}
	if n := scans.Load(); n != 1 {
		t.Fatalf("%d scans without a pause", n)
	}
	rested()
	if s.pick(ctx) != "" || scans.Load() != 2 {
		t.Fatal("did not scan again")
	}
	online.Store(true)
	rested()
	if edge := s.pick(ctx); edge != "192.0.2.1" {
		t.Fatalf("picked %q after the network came back", edge)
	}
	for _, want := range []string{"0 working", "1 working"} {
		if l := <-logs; !strings.Contains(l, want) {
			t.Fatalf("logged %q, want %s", l, want)
		}
	}
}

func TestScanKeepsEdgesThatForwardPsiphon(t *testing.T) {
	const host = "front.example"
	answers := map[string]int{
		"192.0.2.1": http.StatusForbidden,
		"192.0.2.2": http.StatusMisdirectedRequest,
		"192.0.2.3": http.StatusServiceUnavailable, // forwarded
		"192.0.2.4": http.StatusInternalServerError,
		"192.0.2.5": http.StatusNotFound, // forwarded
		"192.0.2.6": 0,                   // no Fastly header
	}
	servers := map[string]string{}
	for ip, code := range answers {
		web := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != host || r.TLS.ServerName == host {
				t.Errorf("host %q, server name %q", r.Host, r.TLS.ServerName)
			}
			if code == 0 {
				return
			}
			w.Header().Set("X-Served-By", "cache-test")
			w.WriteHeader(code)
		}))
		defer web.Close()
		servers[ip+":443"] = web.Listener.Addr().String()
	}
	logs := make(chan string, 4)
	rounds := 0
	s := &edgeScan{
		ctx:  t.Context(),
		host: host,
		dial: func(ctx context.Context, addr string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", servers[addr])
		},
		candidates: func() (ips []string) {
			rounds++
			for ip := range answers {
				ips = append(ips, ip)
			}
			return
		},
		onLog: func(l string) { logs <- l },
	}
	s.start()
	if l := <-logs; !strings.Contains(l, "2 working") {
		t.Fatal(l)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got := []string{s.pick(ctx), s.pick(ctx)}
	slices.Sort(got)
	if !slices.Equal(got, []string{"192.0.2.3", "192.0.2.5"}) {
		t.Fatalf("picked %q", got)
	}

	s.drop("192.0.2.3")
	if rounds != 1 {
		t.Fatal("scanned again while an edge was left")
	}
	s.drop("192.0.2.5")
	if s.pick(ctx) == "" || rounds != 2 {
		t.Fatal("did not scan again after losing every edge")
	}
}
