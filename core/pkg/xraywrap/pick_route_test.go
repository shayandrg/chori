package xraywrap

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
)

func TestPickRouteFindsTheFirstThatWorks(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer web.Close()
	tlsPort, pin, _, _ := startTestTLSProxy(t)
	plain, closePlain := startTestHTTPConnectProxy(t, "", 0)
	defer closePlain()
	_, plainPort, _ := net.SplitHostPort(plain)

	refused, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer refused.Close()
	go func() {
		for {
			c, err := refused.Accept()
			if err != nil {
				return
			}
			_, _ = io.CopyN(io.Discard, c, 1)
			_ = c.Close()
		}
	}()
	deadPort := refused.Addr().(*net.TCPAddr).Port

	dead := func(id string) model.ProxyChainItem {
		return model.ProxyChainItem{Hop: model.ConfigNode{ID: id, Protocol: "http", Address: "127.0.0.1", Port: deadPort}}
	}
	deadFragment := opensslNode(deadPort, pin, OpenSSLFragmentSpecs[0])
	deadFragment.ID = "frag-dead"
	fragment := model.ProxyChainItem{Hop: opensslNode(tlsPort, pin, OpenSSLFragmentSpecs[1])}
	bridge := model.ProxyChainItem{Hop: model.ConfigNode{ID: "bridge", Protocol: "http", Address: "127.0.0.1", Port: portNumber(t, plainPort)}}
	cdn := bridge
	cdn.Hop.ID = "cdn-good"
	mainURI := "http://" + plain + "#main"

	for name, tc := range map[string]struct {
		items  []model.ProxyChainItem
		want   string
		failed []string
	}{
		"fragment":     {[]model.ProxyChainItem{dead("cdn-dead"), {Hop: deadFragment}, dead("bridge-dead"), fragment}, fragment.Hop.ID, nil},
		"cdn":          {[]model.ProxyChainItem{dead("bridge-dead"), cdn}, "cdn-good", nil},
		"bridge":       {[]model.ProxyChainItem{dead("cdn-dead"), bridge}, "bridge", nil},
		"nothing left": {[]model.ProxyChainItem{dead("cdn-dead"), dead("bridge-dead")}, "", []string{"bridge-dead", "cdn-dead"}},
		"no routes":    {nil, "", []string{}},
	} {
		got, err := PickRoute(context.Background(), model.RoutePickRequest{Items: tc.items, MainConfigURI: mainURI, TestURL: web.URL}, FetchHints{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.ID != tc.want {
			t.Fatalf("%s: picked %q, want %q", name, got.ID, tc.want)
		}
		slices.Sort(got.Failed)
		if tc.failed != nil && !slices.Equal(got.Failed, tc.failed) {
			t.Fatalf("%s: failed %v, want %v", name, got.Failed, tc.failed)
		}
		if slices.Contains(got.Failed, tc.want) {
			t.Fatalf("%s: %q both works and failed", name, tc.want)
		}
	}

	if _, err := PickRoute(context.Background(), model.RoutePickRequest{MainConfigURI: "nonsense"}, FetchHints{}); err == nil {
		t.Fatal("accepted a broken main config")
	}
}

func portNumber(t *testing.T, port string) int {
	t.Helper()
	n, err := net.LookupPort("tcp", port)
	if err != nil {
		t.Fatal(err)
	}
	return n
}
