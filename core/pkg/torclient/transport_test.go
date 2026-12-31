package torclient

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testWebTunnel = "webtunnel [2001:db8::1]:443 0123456789012345678901234567890123456789 url=https://example.com/abc ver=0.0.1"

func TestBridgeLineValidation(t *testing.T) {
	if got := usableBridges(WebTunnel, []string{"  " + testWebTunnel + "\r"}); len(got) != 1 || got[0] != testWebTunnel {
		t.Fatalf("valid line rejected: %q", got)
	}
	for _, bad := range []string{"", "obfs4 127.0.0.1:9001 abc", testWebTunnel + "\nControlPort 9051", "webtunnel 127.0.0.1:80 abc url=http://example.com"} {
		if validBridge(WebTunnel, bad) {
			t.Fatalf("invalid bridge accepted: %q", bad)
		}
	}
}

func TestParseMoat(t *testing.T) {
	reply := `{"settings":[{"bridges":{"type":"webtunnel","bridge_strings":["` + testWebTunnel + `","obfs4 192.0.2.1:443 abc"]}}]}`
	got, err := parseMoat(strings.NewReader(reply))
	if err != nil || len(got) != 1 || got[0] != testWebTunnel {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := parseMoat(strings.NewReader(`{"settings":[]}`)); err == nil {
		t.Fatal("empty reply accepted")
	}
}

func TestWebTunnelUsesRecentCache(t *testing.T) {
	data := t.TempDir()
	path := bridgeCachePath(data)
	if err := os.WriteFile(path, []byte(testWebTunnel+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// The folder has no transport helper, so any fetch would fail.
	for _, age := range []time.Duration{0, 2 * bridgeCacheAge} {
		when := time.Now().Add(-age)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		got, err := webTunnelBridges(context.Background(), t.TempDir(), data, "")
		if err != nil || len(got) != 1 {
			t.Fatalf("age %v: %q, %v", age, got, err)
		}
	}
	os.Remove(path)
	if _, err := webTunnelBridges(context.Background(), t.TempDir(), data, ""); err == nil {
		t.Fatal("expected an error with no cache and no service")
	}
}

func TestSeedDirectory(t *testing.T) {
	base := t.TempDir()
	write := func(method, name, body string, age time.Duration) {
		path := filepath.Join(folder(base, method), name)
		os.MkdirAll(filepath.Dir(path), 0700)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		when := time.Now().Add(-age)
		os.Chtimes(path, when, when)
	}
	read := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(folder(base, Snowflake), name))
		return string(b)
	}
	write(Snowflake, "state", "own guards", 0)
	write(Snowflake, consensusFile, "stale", 48*time.Hour)
	write(Obfs4, consensusFile, "older", 5*time.Hour)
	write(Direct, consensusFile, "fresh", 0)
	write(Direct, "cached-microdescs.new", "journal", 0)
	write(Direct, "state", "other guards", 0)
	seedDirectory(base, Snowflake)
	if read(consensusFile) != "fresh" || read("cached-microdescs.new") != "journal" {
		t.Fatal("newest relay list not copied")
	}
	if read("state") != "own guards" {
		t.Fatal("guard state shared between methods")
	}
	write(Snowflake, consensusFile, "mine", 0)
	seedDirectory(base, Snowflake)
	if read(consensusFile) != "mine" {
		t.Fatal("replaced a list that is as new")
	}
}

func TestTransportBundle(t *testing.T) {
	path := os.Getenv("CHORI_TEST_TOR")
	if path == "" {
		t.Skip("requires Tor runtime")
	}
	dir := filepath.Dir(path)
	for _, m := range []string{Obfs4, WebTunnel, Snowflake} {
		t.Run(m, func(t *testing.T) {
			d := t.TempDir()
			if m == WebTunnel {
				if err := os.WriteFile(bridgeCachePath(d), []byte(testWebTunnel), 0600); err != nil {
					t.Fatal(err)
				}
			}
			lines, err := bridgeLines(context.Background(), dir, lyrebirdPath(dir), d, m, "")
			if err != nil {
				t.Fatal(err)
			}
			pt, err := startTransport(context.Background(), dir, d, m, "")
			if err != nil {
				t.Fatal(err)
			}
			defer pt.stop()
			cmd := torCommand(path, "--verify-config", "-f", "-", "--DataDirectory", d)
			cmd.Stdin = strings.NewReader(bridgeConfig(m, pt.endpoint, lines))
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
			if !Owns(uint32(pt.cmd.Process.Pid)) {
				t.Fatal("helper missing from capture exclusions")
			}
		})
	}
}

func TestLiveTransports(t *testing.T) {
	path := os.Getenv("CHORI_TEST_TOR")
	if path == "" || os.Getenv("CHORI_LIVE_BRIDGES") == "" {
		t.Skip("opt-in network test")
	}
	for _, m := range Methods {
		t.Run(m, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			d := folder(base, m)
			if err := os.MkdirAll(d, 0700); err != nil {
				t.Fatal(err)
			}
			if src := os.Getenv("CHORI_TEST_SEED"); src != "" && m != Direct {
				if err := os.CopyFS(folder(base, Direct), os.DirFS(src)); err != nil {
					t.Fatal(err)
				}
				seedDirectory(base, m)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			// Without a relay on Windows, as in the app.
			var opts Options
			var dials, sockets atomic.Int32
			if runtime.GOOS == "linux" {
				opts.Dial = func(ctx context.Context, addr string) (net.Conn, error) {
					dials.Add(1)
					var d net.Dialer
					return d.DialContext(ctx, "tcp", addr)
				}
				opts.Listen = func(context.Context) (net.PacketConn, error) {
					sockets.Add(1)
					return net.ListenPacket("udp", ":0")
				}
			}
			c, err := launch(ctx, path, d, m, opts)
			t.Logf("%d connections and %d UDP sockets through the relay", dials.Load(), sockets.Load())
			if err != nil {
				t.Fatal(err)
			}
			c.Stop()
			if opts.Dial != nil && dials.Load() == 0 || m == Snowflake && opts.Listen != nil && sockets.Load() == 0 {
				t.Fatal("Tor went around the relay")
			}
		})
	}
}
