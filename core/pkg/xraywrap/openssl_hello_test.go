package xraywrap

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/xtls/xray-core/proxy"

	"github.com/choriconnect/chori-core/pkg/model"
)

const testSNI = "game.exmpl.test"

// recordingListener keeps the first bytes that every client sends.
type recordingListener struct {
	net.Listener
	mu    sync.Mutex
	first [][]byte
}

type recordingConn struct {
	net.Conn
	l    *recordingListener
	once sync.Once
}

func (l *recordingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &recordingConn{Conn: c, l: l}, nil
}

// Read returns the whole split hello at once, so it is recorded in one piece.
func (c *recordingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.once.Do(func() {
		c.l.mu.Lock()
		c.l.first = append(c.l.first, append([]byte(nil), p[:n]...))
		c.l.mu.Unlock()
	})
	return n, err
}

// startTestTLSProxy is an HTTP CONNECT proxy behind TLS. It returns the SHA-256
// of its self-signed certificate.
func startTestTLSProxy(t *testing.T) (port int, pin string, hellos func() [][]byte, seenSNI func() []string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		DNSNames:     []string{testSNI},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	plain, closePlain := startTestHTTPConnectProxy(t, "", 0)
	t.Cleanup(closePlain)

	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rec := &recordingListener{Listener: inner}
	var mu sync.Mutex
	var names []string
	ln := tls.NewListener(rec, &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			mu.Lock()
			names = append(names, h.ServerName)
			mu.Unlock()
			return nil, nil
		},
	})
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				up, err := net.Dial("tcp", plain)
				if err != nil {
					return
				}
				defer up.Close()
				go func() { _, _ = io.Copy(up, c); _ = up.Close() }()
				_, _ = io.Copy(c, up)
			}()
		}
	}()

	sum := sha256.Sum256(der)
	return inner.Addr().(*net.TCPAddr).Port, hex.EncodeToString(sum[:]),
		func() [][]byte { rec.mu.Lock(); defer rec.mu.Unlock(); return append([][]byte(nil), rec.first...) },
		func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), names...) }
}

func opensslNode(port int, pin string, spec FragmentSpec) model.ConfigNode {
	frag := spec.Fragment
	return model.ConfigNode{
		ID: spec.ID, Protocol: "http", Address: "127.0.0.1", Port: port,
		TLS: "tls", SNI: testSNI, CertSHA256: pin, Fingerprint: "chrome", Fragment: &frag,
	}
}

func TestOpenSSLFragmentCarriesTraffic(t *testing.T) {
	body := bytes.Repeat([]byte("0123456789abcdef"), 40*1024)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/generate_204" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	}))
	defer web.Close()
	port, pin, hellos, names := startTestTLSProxy(t)

	prober, err := NewProberWithURLs(web.URL+"/generate_204", web.URL+"/speed")
	if err != nil {
		t.Fatal(err)
	}
	defer prober.Close()

	for i, spec := range OpenSSLFragmentSpecs {
		node := opensslNode(port, pin, spec)
		hop, main, wrap, err := buildFragmentProbeOutboundsWithMark(fragmentCandidate{spec: spec, node: node}, 0)
		if err != nil {
			t.Fatalf("%s: %v", spec.ID, err)
		}
		if d, err := prober.MeasureChainDelayWithHopWrapper(context.Background(), hop, main, wrap, 5*time.Second); err != nil || d <= 0 {
			t.Fatalf("%s: delay %d, %v", spec.ID, d, err)
		}
		if bps, err := prober.MeasureChainSpeedWithHopWrapper(context.Background(), hop, main, wrap, 5*time.Second); err != nil || bps <= 0 {
			t.Fatalf("%s: speed %d, %v", spec.ID, bps, err)
		}

		got := hellos()
		if len(got) <= i {
			t.Fatalf("%s: the server saw no connection", spec.ID)
		}
		records, hello, _ := reassembleTLSRecords(t, got[len(got)-1])
		if len(records) != 2 {
			t.Fatalf("%s: hello came in %d records, want 2", spec.ID, len(records))
		}
		for _, r := range records {
			if spec.Fragment.TLSMode == "sni_split" && bytes.Contains(r, []byte(testSNI)) {
				t.Fatalf("%s: the name is whole in one record", spec.ID)
			}
		}
		// 32 random bytes and the session ID come before the cipher list.
		ciphers := hello[4+2+32+1+int(hello[38]):]
		if want := []byte{0, 36, 0x13, 0x02, 0x13, 0x03, 0x13, 0x01, 0xc0, 0x2c}; !bytes.HasPrefix(ciphers, want) {
			t.Fatalf("%s: cipher list starts with % x", spec.ID, ciphers[:10])
		}
		if len(hello) != 512 {
			t.Fatalf("%s: hello has %d bytes, OpenSSL pads it to 512", spec.ID, len(hello))
		}
	}
	for _, name := range names() {
		if name != testSNI {
			t.Fatalf("server name %q, want %q", name, testSNI)
		}
	}
}

func TestOpenSSLFragmentChecksCertificate(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer web.Close()
	port, pin, _, _ := startTestTLSProxy(t)
	wrongPin := hex.EncodeToString(make([]byte, sha256.Size))

	for name, badPin := range map[string]string{"wrong pin": wrongPin, "self-signed": ""} {
		prober, err := NewProberWithURLs(web.URL, web.URL)
		if err != nil {
			t.Fatal(err)
		}
		spec := OpenSSLFragmentSpecs[0]
		hop, main, wrap, err := buildFragmentProbeOutboundsWithMark(fragmentCandidate{spec: spec, node: opensslNode(port, badPin, spec)}, 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if d, err := prober.MeasureChainDelayWithHopWrapper(context.Background(), hop, main, wrap, 3*time.Second); err == nil {
			t.Fatalf("%s: connected in %d ms to a server with certificate %s", name, d, pin)
		}
		prober.Close()
	}
}

func TestOpenSSLFragmentLeavesTLSToTheHop(t *testing.T) {
	frag := OpenSSLFragmentSpecs[0].Fragment
	node := model.ConfigNode{
		Protocol: "vless", Address: "198.51.100.7", Port: 2087, UUID: "11111111-1111-4111-8111-111111111111",
		Network: "ws", Path: "/api", TLS: "tls", SNI: testSNI, Fragment: &frag,
	}
	stream := func(dialer string) map[string]interface{} {
		t.Helper()
		ob, err := BuildOutboundMap(node, "proxy", dialer, "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		return ob["streamSettings"].(map[string]interface{})
	}

	behindHop := stream("hop")
	if behindHop["security"] != nil {
		t.Fatalf("security %v, the hop already does TLS", behindHop["security"])
	}
	if host := behindHop["wsSettings"].(map[string]interface{})["host"]; host != testSNI {
		t.Fatalf("host %v, want %q", host, testSNI)
	}
	// Without a hop nothing else would encrypt it.
	if sec := stream("")["security"]; sec != "tls" {
		t.Fatalf("security %v without a hop, want tls", sec)
	}

	wrapped, err := WrapFragmentHop(&tlsSplitHandler{}, node)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := wrapped.(*opensslHandler); !ok {
		t.Fatalf("hop is %T, want the OpenSSL handshake", wrapped)
	}
	if _, ok := wrapped.(proxy.GetOutbound); ok {
		t.Fatal("the hop must not implement proxy.GetOutbound, or the prober skips Dispatch")
	}
}

func TestOpenSSLFragmentSpecsComeFirst(t *testing.T) {
	ws := model.ConfigNode{Network: "ws", TLS: "tls"}
	specs := buildFragmentSpecs("", ws)
	if len(specs) != len(OpenSSLFragmentSpecs)+len(DefaultTCPFragmentSpecs)+len(DefaultTLSFragmentSpecs) || specs[0].ID != OpenSSLFragmentSpecs[0].ID {
		t.Fatalf("got %d specs starting with %s", len(specs), specs[0].ID)
	}
	for name, node := range map[string]model.ConfigNode{
		"no TLS":  {Network: "ws"},
		"reality": {Network: "tcp", TLS: "reality"},
		"grpc":    {Network: "grpc", TLS: "tls"},
		"vision":  {Network: "tcp", TLS: "tls", Flow: "xtls-rprx-vision"},
	} {
		if got := buildFragmentSpecs("tls", node); len(got) != len(DefaultTLSFragmentSpecs) {
			t.Fatalf("%s: got %d TLS specs, want %d", name, len(got), len(DefaultTLSFragmentSpecs))
		}
	}
	if got := buildFragmentSpecs("tcp", ws); len(got) != len(DefaultTCPFragmentSpecs) {
		t.Fatalf("got %d TCP specs", len(got))
	}
}

// A blocked address must not hold up one that works.
func TestFragmentAddressCheckDoesNotWaitForDeadOnes(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer web.Close()
	port, pin, _, _ := startTestTLSProxy(t)

	// The same port on other loopback addresses takes connections and says nothing.
	addrs := []string{"127.0.0.2", "127.0.0.3", "127.0.0.4", "127.0.0.5"}
	for _, addr := range addrs {
		ln, err := net.Listen("tcp", net.JoinHostPort(addr, strconv.Itoa(port)))
		if err != nil {
			t.Skipf("no second loopback address: %v", err)
		}
		defer ln.Close()
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				defer c.Close()
			}
		}()
	}
	prober, err := NewProberWithURLs(web.URL, web.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer prober.Close()

	node := opensslNode(port, pin, OpenSSLFragmentSpecs[0])
	node.Fragment = nil
	start := time.Now()
	addr, ip := resolveBestFragmentEndpoint(context.Background(), node, append(addrs, "127.0.0.1"), prober, 4*time.Second)
	if addr != "127.0.0.1" || ip != "127.0.0.1" {
		t.Fatalf("chose %s (%s)", addr, ip)
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Fatalf("took %v, a dead address costs 4 s and four are tested at once", took)
	}
}
