package psiphonclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/childproc"
	"github.com/choriconnect/chori-core/pkg/psiphonclient/psiphontest"
	"github.com/choriconnect/chori-core/pkg/socksrelay"
	"golang.org/x/net/proxy"
)

func options(t *testing.T, mode string) Options {
	t.Helper()
	return Options{
		Exe:     psiphontest.Fake(t, mode),
		Dir:     t.TempDir(),
		Dial:    func(context.Context, string) (net.Conn, error) { return nil, errors.New("offline") },
		timeout: 20 * time.Second,
	}
}

func upstream(t *testing.T, opts Options, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(opts.Dir, name, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var conf struct{ UpstreamProxyURL string }
	if err := json.Unmarshal(raw, &conf); err != nil {
		t.Fatal(err)
	}
	return conf.UpstreamProxyURL
}

func TestKeepsTheClientThatConnects(t *testing.T) {
	for _, name := range []string{"cdn", "all"} {
		t.Run(name, func(t *testing.T) {
			c, err := Start(context.Background(), options(t, name))
			if err != nil {
				t.Fatal(err)
			}
			defer c.Stop()
			if c.name != name || c.Protocol() != "TEST-"+name || !c.Connected() {
				t.Fatalf("got %s over %s", c.name, c.Protocol())
			}
			if (c.relay != nil) != (name == "cdn") {
				t.Fatalf("relay use is wrong for %s", name)
			}
		})
	}
}

func TestRelayOnlySendsEverythingThroughTheRelay(t *testing.T) {
	opts := options(t, "all")
	c, err := Start(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	c.Stop()
	if upstream(t, opts, "cdn") == "" || upstream(t, opts, "all") != "" {
		t.Fatal("only the CDN client should use the relay")
	}

	opts = options(t, "all")
	opts.RelayOnly = true
	c, err = Start(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	if upstream(t, opts, "all") == "" {
		t.Fatal("a client bypasses the relay")
	}
	// The CDN client is gone, but the relay it shared must still run.
	conn, err := net.Dial("tcp", c.relay.Addr())
	if err != nil {
		t.Fatalf("relay closed too early: %v", err)
	}
	_ = conn.Close()
}

func TestRestartsOnTheSamePort(t *testing.T) {
	c, err := Start(context.Background(), options(t, "cdn,crash"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	for _, want := range []bool{false, true} {
		deadline := time.Now().Add(10 * time.Second)
		for c.Connected() != want {
			if time.Now().After(deadline) {
				t.Fatalf("Connected never became %v", want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", c.Port))
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
}

func TestFailuresLeaveNothingRunning(t *testing.T) {
	pids := func() (n int) {
		for pid := range uint32(1 << 18) {
			if childproc.Owns(pid) {
				n++
			}
		}
		return
	}
	opts := options(t, "broken")
	var mu sync.Mutex
	var log []string
	opts.OnLog = func(s string) { mu.Lock(); log = append(log, s); mu.Unlock() }
	if _, err := Start(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "stopped while starting") {
		t.Fatalf("broken client: %v", err)
	}
	mu.Lock()
	if !slices.Contains(log, "Psiphon: bad config") {
		t.Fatalf("log: %q", log)
	}
	mu.Unlock()

	opts = options(t, "none")
	opts.timeout = time.Second
	if _, err := Start(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "could not find a working server") {
		t.Fatalf("blocked network: %v", err)
	}

	opts = options(t, "none")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(500*time.Millisecond, cancel)
	if _, err := Start(ctx, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if n := pids(); n != 0 {
		t.Fatalf("%d processes left", n)
	}
}

func TestBundledServerList(t *testing.T) {
	entries, err := openList(bundledList)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(entries, "\n"); n < 100 {
		t.Fatalf("only %d servers", n)
	}
	if fastlyHost(entries) == "" {
		t.Fatal("no server behind Fastly, so the CDN scan has nothing to do")
	}
	changed := slices.Clone(bundledList)
	changed[len(changed)/2] ^= 1
	if _, err := openList(changed); err == nil {
		t.Fatal("accepted a changed list")
	}
}

func TestRelaySwapsOnlyFastly(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			conn, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(conn, conn); _ = conn.Close() }()
		}
	}()
	var mu sync.Mutex
	var dialed []string
	r, err := startRelay(Options{Dial: func(ctx context.Context, addr string) (net.Conn, error) {
		mu.Lock()
		dialed = append(dialed, addr)
		mu.Unlock()
		return net.Dial("tcp", echo.Addr().String())
	}}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	first := make(chan struct{})
	close(first)
	r.edges = &edgeScan{ctx: r.ctx, good: []string{"192.0.2.1"}, first: first}

	dial := func(pass, addr string) error {
		d, _ := proxy.SOCKS5("tcp", r.Addr(), &proxy.Auth{User: socksrelay.User, Password: pass}, nil)
		conn, err := d.Dial("tcp", addr)
		if err != nil {
			return err
		}
		defer conn.Close()
		if _, err := conn.Write([]byte("ping")); err != nil {
			return err
		}
		_ = conn.(interface{ CloseWrite() error }).CloseWrite()
		got, err := io.ReadAll(conn)
		if string(got) != "ping" {
			return fmt.Errorf("echo %q, %v", got, err)
		}
		return nil
	}
	for _, addr := range []string{"k.sni.global.fastly.net:443", "203.0.113.5:22", "[2001:db8::1]:80", "a248.e.akamai.net:443"} {
		if err := dial(r.Pass, addr); err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
	}
	if err := dial("wrong", "203.0.113.5:22"); err == nil {
		t.Fatal("relay accepted a wrong password")
	}
	want := []string{"192.0.2.1:443", "203.0.113.5:22", "[2001:db8::1]:80", "a248.e.akamai.net:443"}
	if !slices.Equal(dialed, want) {
		t.Fatalf("dialed %q", dialed)
	}
}
