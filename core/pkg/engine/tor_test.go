package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/xraywrap"
)

// Reject the SOCKS request after checking that Xray sent the exit hostname
// through the first hop. No public Tor circuit or Poland credentials needed.
func TestTorChainSendsExitHostname(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hop := model.ConfigNode{Username: "chori-test", Password: "tor", Protocol: "socks", Address: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port}
	exit := model.ConfigNode{Protocol: "vless", Address: "pl4.invalid", Port: 443, Network: "ws", TLS: "tls", UUID: "3e9912a1-ef35-4525-ac9e-c42e0241c1f4"}
	done := make(chan error, 1)
	probe, err := xraywrap.NewProber("")
	if err != nil {
		t.Fatal(err)
	}
	defer probe.Close()
	h, err := xraywrap.BuildOutboundDetour(hop, "hop", "", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	m, err := xraywrap.BuildOutboundDetour(exit, "proxy", "hop", "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, err := probe.MeasureTorSpeed(ctx, h, m, time.Second); done <- err }()
	ln.(*net.TCPListener).SetDeadline(time.Now().Add(4 * time.Second))
	c, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	read := func(n int) []byte {
		b := make([]byte, n)
		if _, err := io.ReadFull(c, b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	hello := read(2)
	if hello[0] != 5 {
		t.Fatal("expected SOCKS5")
	}
	if methods := read(int(hello[1])); len(methods) != 1 || methods[0] != 2 {
		t.Fatal("missing SOCKS isolation credentials")
	}
	c.Write([]byte{5, 2})
	auth := read(2)
	if auth[0] != 1 || string(read(int(auth[1]))) != hop.Username || string(read(int(read(1)[0]))) != hop.Password {
		t.Fatal("wrong isolation identity")
	}
	c.Write([]byte{1, 0})
	header := read(5)
	if header[1] != 1 || header[3] != 3 {
		t.Fatalf("expected CONNECT domain, got %v", header)
	}
	if host := string(read(int(header[4]))); host != exit.Address {
		t.Fatalf("wrong destination %q", host)
	}
	if binary.BigEndian.Uint16(read(2)) != 443 {
		t.Fatal("wrong port")
	}
	cancel()
	c.Close()
	ln.Close()
	if err := <-done; err == nil {
		t.Fatal("accepted failed exit probe")
	}
}

func TestPickTorHop(t *testing.T) {
	for _, tc := range []struct {
		name             string
		direct           int64
		speeds           []int64
		attempts, winner int
	}{
		{"equal", 100, []int64{40, 100, 150}, 2, 1},
		{"faster", 100, []int64{101, 180}, 1, 0},
		{"best at limit", 100, []int64{75, 0, 50}, 3, 0},
		{"no baseline", 0, []int64{20, 55, 50}, 3, 1},
		{"all failed", 100, []int64{0, 0}, 2, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ids []string
			seen := map[string]bool{}
			got, speed, err := pickTorHop(context.Background(), []model.ConfigNode{{}}, tc.direct, len(tc.speeds), func(h model.ConfigNode) (int64, error) {
				if h.Username == "" || seen[h.Username] {
					t.Fatal("reused isolation identity")
				}
				seen[h.Username] = true
				s := tc.speeds[len(ids)]
				ids = append(ids, h.Username)
				if s == 0 {
					return 0, errors.New("failed probe")
				}
				return s, nil
			}, func(int, model.ConfigNode, int64) {})
			if len(ids) != tc.attempts {
				t.Fatalf("got %d attempts", len(ids))
			}
			if tc.winner < 0 {
				if err == nil {
					t.Fatal("expected failure")
				}
				return
			}
			if err != nil || got.Username != ids[tc.winner] || speed != tc.speeds[tc.winner] {
				t.Fatalf("wrong winner %v %d %v", got, speed, err)
			}
		})
	}
}
func TestTorCancelDoesNotConnectPreviousBest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := 0
	_, _, err := pickTorHop(ctx, []model.ConfigNode{{}}, 100, 3, func(model.ConfigNode) (int64, error) {
		n++
		if n == 2 {
			cancel()
		}
		return 20, nil
	}, func(int, model.ConfigNode, int64) {})
	if !errors.Is(err, context.Canceled) || n != 2 {
		t.Fatalf("cancel: %v after %d attempts", err, n)
	}
}

func TestPickTorHopTriesEveryMethodFirst(t *testing.T) {
	hops := []model.ConfigNode{{Port: 1}, {Port: 2}, {Port: 3}, {Port: 4}}
	speeds := map[int]int64{1: 200, 2: 0, 3: 500, 4: 300}
	var order []int
	got, best, err := pickTorHop(context.Background(), hops, 100, 10, func(h model.ConfigNode) (int64, error) {
		order = append(order, h.Port)
		if speeds[h.Port] == 0 {
			return 0, errors.New("failed probe")
		}
		return speeds[h.Port], nil
	}, func(int, model.ConfigNode, int64) {})
	if err != nil || got.Port != 3 || best != 500 {
		t.Fatalf("picked %d at %d, %v", got.Port, best, err)
	}
	if !slices.Equal(order, []int{1, 2, 3, 4}) {
		t.Fatalf("tested %v", order)
	}
}

func TestFirstWorkingChangesCircuit(t *testing.T) {
	seen := map[string]bool{}
	start := isolate(model.ConfigNode{Port: 9})
	got, err := firstWorking(context.Background(), start, func(h model.ConfigNode) error {
		seen[h.Username] = true
		if len(seen) < 3 {
			return errors.New("dead circuit")
		}
		return nil
	})
	if err != nil || got.Port != 9 || got.Username == start.Username || len(seen) != 3 {
		t.Fatalf("got %+v after %d circuits, %v", got, len(seen), err)
	}
	if _, err := firstWorking(context.Background(), start, func(model.ConfigNode) error { return errors.New("dead") }); err == nil {
		t.Fatal("expected an error when no circuit works")
	}
}

func TestClaimTor(t *testing.T) {
	e := &Engine{}
	scan, release, err := e.claimTor(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.claimTor(context.Background(), false); err == nil {
		t.Fatal("second scan started")
	}
	claimed := make(chan func())
	go func() {
		_, releaseConnect, err := e.claimTor(context.Background(), true)
		if err != nil {
			t.Error(err)
		}
		claimed <- releaseConnect
	}()
	select {
	case <-scan.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("connecting did not cancel the scan")
	}
	select {
	case <-claimed:
		t.Fatal("connect started before the scan released Tor")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	releaseConnect := <-claimed
	releaseConnect()
	if _, release, err := e.claimTor(context.Background(), false); err != nil {
		t.Fatal(err)
	} else {
		release()
	}
}

// Opt-in, because it needs the internet, a Tor runtime in a tor folder next to
// the test binary, and an exit link in CHORI_TEST_EXIT.
func TestLiveTorScanThenConnect(t *testing.T) {
	exit := os.Getenv("CHORI_TEST_EXIT")
	if exit == "" {
		t.Skip("set CHORI_TEST_EXIT for a live Tor scan")
	}
	e := New()
	defer e.Shutdown(0)
	id, events := e.Subscribe()
	defer e.Unsubscribe(id)
	go func() {
		for ev := range events {
			if ev.Type == "tor_scan" {
				t.Logf("%s %v", time.Now().Format("15:04:05"), ev.Payload)
			}
		}
	}()
	result, err := e.ScanTor(context.Background(), model.ConnectRequest{MainConfigURI: exit, TorScanLimit: 8, TorSpeedTimeoutMs: 5000})
	for _, l := range e.RecentLogs() {
		if strings.HasPrefix(l.Message, "Tor over") {
			t.Log(l.Message)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("fastest: %s at %d KB/s", result.Method, result.Speed/1024)
	if e.Status().Connected || e.tor != nil || e.pendingTor != nil {
		t.Fatal("a scan must not connect")
	}
	port := 23917
	started := time.Now()
	st, err := e.Connect(model.ConnectRequest{ChainID: torID, MainConfigURI: exit, Mode: model.ModeLocalProxy, HttpPort: port, SocksPort: port, TorMethod: result.Method})
	for _, l := range e.RecentLogs() {
		if strings.HasPrefix(l.Message, "Tor circuit") {
			t.Log(l.Message)
		}
	}
	t.Logf("connect took %v", time.Since(started))
	if err != nil {
		t.Fatal(err)
	}
	if !st.Connected || st.TorResult == nil || st.TorResult.Method != result.Method {
		t.Fatalf("connected=%v result=%+v", st.Connected, st.TorResult)
	}
	proxy, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	resp, err := client.Get("https://www.gstatic.com/generate_204")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || len(e.TorCircuits(context.Background())) == 0 {
		t.Fatalf("status %d, circuits %v", resp.StatusCode, e.TorCircuits(context.Background()))
	}
	e.Disconnect()
	if e.tor != nil {
		t.Fatal("Tor still running after disconnect")
	}
}
