package xraywrap

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/features/outbound"
	"golang.org/x/net/http2"
)

type retester interface {
	Stop()
	IsRunning() bool
	Progress() model.ScanProgress
}

func waitForScan(t *testing.T, s retester) {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); s.IsRunning(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			s.Stop()
			t.Fatal("the scan did not end")
		}
	}
}

func proxyItem(t *testing.T, id, addr, layer string) model.ProxyChainItem {
	t.Helper()
	node := parseNode(t, "http://"+addr+"#"+id)
	node.ID = id
	if layer != "" {
		node.Fragment = &model.FragmentConfig{Layer: layer, Packets: "tlshello", Length: "10-20", Interval: "1-3"}
	}
	return model.ProxyChainItem{Index: 1, Label: id, Hop: node, SpeedBytesPerSec: 1, TestedAt: 1}
}

// A re-test updates what works, drops what failed and, when it is stopped,
// leaves what was not tested.
func TestRetestKeepsTheOldList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/speed" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		chunk := make([]byte, 32*1024)
		for range 12 {
			_, _ = w.Write(chunk)
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
	}))
	defer srv.Close()
	good, closeGood := startTestHTTPConnectProxy(t, "", 0)
	defer closeGood()

	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	var reached atomic.Int32
	go func() {
		for {
			c, err := silent.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			reached.Add(1)
		}
	}()

	type list = func() []model.ProxyChainItem
	ping, speed := srv.URL+"/generate_204", srv.URL+"/speed"
	for name, start := range map[string]func([]model.ProxyChainItem, ScanCallbacks) (retester, list, error){
		"bridges": func(items []model.ProxyChainItem, cb ScanCallbacks) (retester, list, error) {
			s := NewScanner()
			return s, s.Chains, s.Start(context.Background(), model.ScanRequest{Items: items, MainConfigURI: "http://" + good + "#Exit", TestURL: ping, SpeedTestURL: speed, SpeedTimeoutMs: 2000}, cb)
		},
		"cdn": func(items []model.ProxyChainItem, cb ScanCallbacks) (retester, list, error) {
			s := NewCdnScanner()
			return s, s.Items, s.Start(context.Background(), model.CdnScanRequest{Items: items, TestURL: ping, SpeedTestURL: speed, SpeedTimeoutMs: 2000}, cb)
		},
		"fragment": func(items []model.ProxyChainItem, cb ScanCallbacks) (retester, list, error) {
			s := NewFragmentScanner()
			return s, s.Items, s.Start(context.Background(), model.FragmentScanRequest{Items: items, TestURL: ping, SpeedTestURL: speed, SpeedTimeoutMs: 2000}, cb)
		},
	} {
		layer := ""
		if name == "fragment" {
			layer = "tcp"
		}
		t.Run(name+" to the end", func(t *testing.T) {
			var mu sync.Mutex
			var last []model.ProxyChainItem
			s, items, err := start([]model.ProxyChainItem{
				proxyItem(t, "dead", "127.0.0.1:1", layer), proxyItem(t, "good", good, layer),
			}, ScanCallbacks{OnChains: func(items []model.ProxyChainItem) {
				mu.Lock()
				last = items
				mu.Unlock()
			}})
			if err != nil {
				t.Fatal(err)
			}
			if len(items()) == 0 {
				t.Error("the old list is gone at the start")
			}
			waitForScan(t, s)
			got := items()
			if len(got) != 1 || got[0].Hop.ID != "good" || got[0].TestedAt <= 1 || got[0].SpeedBytesPerSec <= 1 {
				t.Errorf("list = %+v, progress = %+v", got, s.Progress())
			}
			mu.Lock()
			defer mu.Unlock()
			if len(last) != 1 || last[0].TestedAt <= 1 {
				t.Errorf("the last snapshot is %+v", last)
			}
		})
		t.Run(name+" stopped", func(t *testing.T) {
			before := reached.Load()
			s, items, err := start([]model.ProxyChainItem{
				proxyItem(t, "a", silent.Addr().String(), layer), proxyItem(t, "b", silent.Addr().String(), layer),
			}, ScanCallbacks{})
			if err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(20 * time.Second); reached.Load() == before && time.Now().Before(deadline); {
				time.Sleep(5 * time.Millisecond)
			}
			s.Stop()
			waitForScan(t, s)
			if got := items(); len(got) != 2 || got[0].TestedAt != 1 || got[1].TestedAt != 1 {
				t.Errorf("list = %+v", got)
			}
		})
	}
}

func TestEveryIsQuietAfterStop(t *testing.T) {
	entered := make(chan struct{}, 1)
	var running atomic.Bool
	stop := every(time.Millisecond, func() {
		running.Store(true)
		select {
		case entered <- struct{}{}:
		default:
		}
		time.Sleep(20 * time.Millisecond)
		running.Store(false)
	})
	<-entered
	stop()
	if running.Load() {
		t.Error("stop did not wait for the running call")
	}
}

func isolatedClient(t *testing.T, uri string) *isolatedHTTPClient {
	t.Helper()
	node := parseNode(t, uri)
	inst := buildTestInstanceWithMain(t, uri)
	ohm := inst.GetFeature(outbound.ManagerType()).(outbound.Manager)
	iso := WrapIsolatedTunnelOutbound(inst, ohm.GetHandler("proxy")).(*isolatedTunnelOutbound)
	// The test has no hop to dial through.
	mss := *iso.streamSettings
	mss.SocketSettings = nil
	dest := xnet.TCPDestination(xnet.ParseAddress(node.Address), xnet.Port(node.Port))
	c, err := newIsolatedHTTPClient(context.Background(), context.Background(), dest, &mss, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestXHTTPClientPingsIdleConnections(t *testing.T) {
	c := isolatedClient(t, "vless://11111111-1111-1111-1111-111111111111@127.0.0.1:443?security=tls&sni=a.example&type=xhttp#A")
	rt := c.httpClient.Transport.(*http2.Transport)
	if rt.ReadIdleTimeout != xnet.ChromeH2KeepAlivePeriod || rt.IdleConnTimeout != xnet.ConnIdleTimeout {
		t.Errorf("ping after %v, closed after %v", rt.ReadIdleTimeout, rt.IdleConnTimeout)
	}
}

func TestXHTTPUploadWaitsForTheReply(t *testing.T) {
	results := make(chan error, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
			results <- r.Context().Err()
		case <-time.After(300 * time.Millisecond):
			results <- nil
		}
	}))
	defer srv.Close()
	defer srv.CloseClientConnections()

	c := isolatedClient(t, fmt.Sprintf("vless://11111111-1111-1111-1111-111111111111@%s?security=none&type=xhttp&mode=packet-up#A", srv.Listener.Addr()))
	conn, err := c.openConn(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-results:
		if err != nil {
			t.Errorf("the client hung up before the reply: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no upload arrived")
	}
}
