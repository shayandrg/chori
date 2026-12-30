package xraywrap

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
)

func TestExitNodeEarlyData(t *testing.T) {
	node := func(network, tls, path string) model.ConfigNode {
		return model.ConfigNode{Network: network, TLS: tls, Path: path}
	}
	for name, c := range map[string]struct {
		node model.ConfigNode
		on   bool
		want string
	}{
		"own exit":      {node("ws", "tls", "/api"), true, "/api?ed=2560"},
		"custom link":   {node("ws", "tls", "/api"), false, "/api"},
		"empty path":    {node("ws", "tls", ""), true, "/?ed=2560"},
		"other query":   {node("ws", "tls", "/api?a=1"), true, "/api?a=1&ed=2560"},
		"set by link":   {node("ws", "tls", "/api?ed=2048"), true, "/api?ed=2048"},
		"without TLS":   {node("ws", "none", "/api"), true, "/api"},
		"not WebSocket": {node("grpc", "tls", "/api"), true, "/api"},
	} {
		if got := ExitNode(model.ConnectRequest{EarlyData: c.on}, c.node).Path; got != c.want {
			t.Errorf("%s: path %q, want %q", name, got, c.want)
		}
		req := model.ConnectRequest{EarlyData: c.on, Direct: true, Hop: c.node}
		if got := ExitNode(req, node("ws", "tls", "/other")).Path; got != c.want {
			t.Errorf("%s, direct: path %q, want %q", name, got, c.want)
		}
	}
}

// A public bridge may not know early data, so only the exit gets it.
func TestEarlyDataSparesTheHop(t *testing.T) {
	node := func(host string) model.ConfigNode {
		return model.ConfigNode{
			Protocol: "vless", UUID: "11111111-1111-4111-8111-111111111111",
			Address: host, Port: 443, Network: "ws", TLS: "tls", Path: "/api",
		}
	}
	req := model.ConnectRequest{EarlyData: true, Hop: node("198.51.100.10"), Mode: model.ModeLocalProxy}
	raw, err := BuildRuntimeConfigJSON(req, node("main.example"), "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Outbounds []struct {
			Tag            string
			StreamSettings struct{ WsSettings struct{ Path string } }
		}
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{}
	for _, ob := range cfg.Outbounds {
		paths[ob.Tag] = ob.StreamSettings.WsSettings.Path
	}
	if paths["proxy"] != "/api?ed=2560" || paths["hop"] != "/api" {
		t.Fatalf("%v", paths)
	}
}

// TestEarlyDataSavesARoundTrip runs a real client and server 100 ms apart.
func TestEarlyDataSavesARoundTrip(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		w.(http.Flusher).Flush()
		// Closing right behind the answer can reset the local connection and
		// lose it, which has nothing to do with early data.
		time.Sleep(300 * time.Millisecond)
	}))
	defer page.Close()
	const oneWay = 50 * time.Millisecond
	plain, early := earlyDataDelays(t, page.URL, startTestTLSWSExit(t, oneWay), 3)
	t.Logf("a new connection answers in %v, with early data in %v", plain, early)
	if saved := plain - early; saved < oneWay {
		t.Errorf("early data saved %v of a round trip of %v", saved, 2*oneWay)
	}
}

// TestEarlyDataLive asks the real exit server whether it takes early data.
// CHORI_EXIT_URI is the exit server's link.
func TestEarlyDataLive(t *testing.T) {
	uri := os.Getenv("CHORI_EXIT_URI")
	if uri == "" {
		t.Skip("CHORI_EXIT_URI is not set")
	}
	node, reason, ok := parser.ParseURI(uri)
	if !ok {
		t.Fatal(reason)
	}
	plain, early := earlyDataDelays(t, "http://cp.cloudflare.com/generate_204", node, 8)
	t.Logf("a new connection answers in %v, with early data in %v", plain, early)
}

// earlyDataDelays returns the median time to an answer over a new connection,
// without early data and with it.
func earlyDataDelays(t *testing.T, page string, node model.ConfigNode, rounds int) (plain, early time.Duration) {
	t.Helper()
	var took [2][]time.Duration
	for range rounds {
		for i, on := range []bool{false, true} {
			ob, err := BuildOutboundMap(ExitNode(model.ConnectRequest{EarlyData: on}, node), "proxy", "", "", 0, "")
			if err != nil {
				t.Fatal(err)
			}
			client := proxyClient(t, ob)
			began := time.Now()
			resp, err := client.Get(page)
			if err != nil {
				t.Fatalf("early data %v: %v", on, err)
			}
			resp.Body.Close()
			took[i] = append(took[i], time.Since(began))
			if resp.StatusCode != http.StatusNoContent {
				t.Fatalf("early data %v: %s", on, resp.Status)
			}
		}
	}
	for i := range took {
		slices.Sort(took[i])
	}
	return took[0][rounds/2], took[1][rounds/2]
}

// proxyClient goes through a new Xray whose only way out is ob.
func proxyClient(t *testing.T, ob map[string]interface{}) *http.Client {
	t.Helper()
	port := freeTCPPort(t)
	type m = map[string]interface{}
	startTestConfig(t, m{
		"log":       m{"loglevel": "none"},
		"policy":    m{"levels": m{"0": m{"handshake": 8, "connIdle": 90, "uplinkOnly": 2, "downlinkOnly": 2}}},
		"inbounds":  []m{{"listen": "127.0.0.1", "port": port, "protocol": "mixed"}},
		"outbounds": []m{ob},
	})
	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", port)})}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 30 * time.Second}
}

func startTestConfig(t *testing.T, cfg map[string]interface{}) {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	startTestCore(t, string(raw))
}

// startTestTLSWSExit starts a VLESS server that is oneWay away.
func startTestTLSWSExit(t *testing.T, oneWay time.Duration) model.ConfigNode {
	t.Helper()
	const id = "11111111-1111-4111-8111-111111111111"
	cert, key, pin := testCertificate(t, "exit.example")
	port := freeTCPPort(t)
	type m = map[string]interface{}
	startTestConfig(t, m{
		"log": m{"loglevel": "none"},
		"inbounds": []m{{
			"listen": "127.0.0.1", "port": port, "protocol": "vless",
			"settings": m{"clients": []m{{"id": id}}, "decryption": "none"},
			"streamSettings": m{
				"network": "ws", "wsSettings": m{"path": "/api"}, "security": "tls",
				"tlsSettings": m{"certificates": []m{{"certificate": cert, "key": key}}},
			},
		}},
		"outbounds": []m{{"protocol": "freedom"}},
	})
	return model.ConfigNode{
		Protocol: "vless", UUID: id, Address: "127.0.0.1", Port: startFarAway(t, port, oneWay),
		Network: "ws", Path: "/api", TLS: "tls", SNI: "exit.example", Fingerprint: "chrome", CertSHA256: pin,
	}
}

// startFarAway relays to a local port with a delay and returns its own port.
func startFarAway(t *testing.T, port int, oneWay time.Duration) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	type chunk struct {
		data []byte
		due  time.Time
	}
	carry := func(to, from net.Conn) {
		line := make(chan chunk, 64)
		go func() {
			defer close(line)
			for {
				buf := make([]byte, 32<<10)
				n, err := from.Read(buf)
				if n > 0 {
					line <- chunk{buf[:n], time.Now().Add(oneWay)}
				}
				if err != nil {
					return
				}
			}
		}()
		for c := range line {
			time.Sleep(time.Until(c.due))
			if _, err := to.Write(c.data); err != nil {
				from.Close() // nobody listens any more
				break
			}
		}
		_ = to.(*net.TCPConn).CloseWrite()
		for range line {
		}
	}
	go func() {
		for {
			near, err := ln.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
			if err != nil {
				near.Close()
				continue
			}
			go func() {
				defer near.Close()
				defer far.Close()
				var both sync.WaitGroup
				both.Go(func() { carry(far, near) })
				both.Go(func() { carry(near, far) })
				both.Wait()
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}
