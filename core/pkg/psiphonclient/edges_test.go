package psiphonclient

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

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
