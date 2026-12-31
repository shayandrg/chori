package torclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/childproc"
	"golang.org/x/net/proxy"
)

const fakeTor = "CHORI_FAKE_TOR"

func init() {
	if file := os.Getenv(fakeTor); file != "" {
		config, _ := io.ReadAll(os.Stdin)
		_ = os.WriteFile(file, config, 0600)
		fmt.Println("Opened Control listener connection (ready) on 127.0.0.1:2")
		fmt.Println("Opened Socks listener connection (ready) on 127.0.0.1:1")
		fmt.Println("Bootstrapped 100% (done): Done")
		for { // a bare select would trip Go's deadlock check
			time.Sleep(time.Hour)
		}
	}
}

func TestTorEndsWithTheCore(t *testing.T) {
	t.Setenv(fakeTor, filepath.Join(t.TempDir(), "config"))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c, err := launch(context.Background(), exe, t.TempDir(), Direct, Options{})
	if err != nil {
		t.Fatal(err)
	}
	pid := uint32(c.cmd.Process.Pid)
	if c.Port != 1 || c.controlPort != 2 {
		t.Errorf("ports %d and %d", c.Port, c.controlPort)
	}
	// childproc puts what it starts in the job that ends with chori-core.
	if !childproc.Owns(pid) || !Owns(pid) {
		t.Error("Tor would outlive chori-core")
	}
	c.Stop()
	if Owns(pid) {
		t.Error("still running after Stop")
	}
}

func TestRuntime(t *testing.T) {
	path := os.Getenv("CHORI_TEST_TOR")
	if path == "" {
		t.Skip("set CHORI_TEST_TOR for live bootstrap")
	}
	path, _ = filepath.Abs(path)
	c, err := launch(context.Background(), path, t.TempDir(), Direct, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(c.Port)), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if !Owns(uint32(c.cmd.Process.Pid)) {
		t.Fatal("missing capture exclusion")
	}
}

func TestTorDialsThroughTheRelay(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config")
	t.Setenv(fakeTor, config)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dialed := make(chan string, 1)
	c, err := launch(context.Background(), exe, t.TempDir(), Direct, Options{Dial: func(_ context.Context, addr string) (net.Conn, error) {
		dialed <- addr
		return nil, errors.New("offline")
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	raw, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	var addr, user, pass string
	if _, err := fmt.Sscanf(string(raw), "Socks5Proxy %s\nSocks5ProxyUsername %s\nSocks5ProxyPassword %s\n", &addr, &user, &pass); err != nil {
		t.Fatalf("%v in %q", err, raw)
	}
	d, _ := proxy.SOCKS5("tcp", addr, &proxy.Auth{User: user, Password: pass}, nil)
	_, _ = d.Dial("tcp", "192.0.2.1:9001")
	select {
	case got := <-dialed:
		if got != "192.0.2.1:9001" {
			t.Fatalf("dialed %s", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the relay did not dial")
	}
	c.Stop()
	if conn, err := net.Dial("tcp", addr); err == nil {
		_ = conn.Close()
		t.Fatal("the relay outlived Tor")
	}
}
