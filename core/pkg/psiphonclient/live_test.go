package psiphonclient

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestLive connects to the real Psiphon network. Point CHORI_PSIPHON_EXE at a
// client built by cmd/build-psiphon to run it.
func TestLive(t *testing.T) {
	exe := os.Getenv("CHORI_PSIPHON_EXE")
	if exe == "" {
		t.Skip("CHORI_PSIPHON_EXE is not set")
	}
	for name, relayOnly := range map[string]bool{"relay": true, "both": false} {
		t.Run(name, func(t *testing.T) {
			var trace func(string, []byte)
			if dir := os.Getenv("CHORI_PSIPHON_TRACE"); dir != "" {
				f, err := os.Create(filepath.Join(dir, name+".log"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				trace = func(client string, notice []byte) { fmt.Fprintf(f, "%s %s\n", client, notice) }
			}
			began := time.Now()
			c, err := Start(context.Background(), Options{
				Exe:       exe,
				Dir:       t.TempDir(),
				RelayOnly: relayOnly,
				Dial: func(ctx context.Context, addr string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
				},
				OnLog:   func(s string) { t.Logf("%5.1fs %s", time.Since(began).Seconds(), s) },
				timeout: 55 * time.Second,
				trace:   trace,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer c.Stop()
			proxy := &url.URL{Scheme: "socks5", Host: fmt.Sprintf("127.0.0.1:%d", c.Port)}
			web := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
			resp, err := web.Get("https://www.gstatic.com/generate_204")
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				t.Fatalf("got %s", resp.Status)
			}
			t.Logf("%5.1fs request passed", time.Since(began).Seconds())

			speed, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var total atomic.Int64
			var wg sync.WaitGroup
			for range 8 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					tr := &http.Transport{Proxy: http.ProxyURL(proxy)}
					defer tr.CloseIdleConnections()
					req, _ := http.NewRequestWithContext(speed, http.MethodGet, "https://speed.cloudflare.com/__down?bytes=20000000", nil)
					if resp, err := tr.RoundTrip(req); err == nil {
						n, _ := io.Copy(io.Discard, resp.Body)
						_ = resp.Body.Close()
						total.Add(n)
					}
				}()
			}
			wg.Wait()
			t.Logf("%d KB/s", total.Load()/1000/15)
		})
	}
}
