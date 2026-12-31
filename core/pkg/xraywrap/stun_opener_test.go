package xraywrap

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
	"github.com/xtls/xray-core/core"
)

func hysteriaNode(port int, pin, opener string) model.ConfigNode {
	return model.ConfigNode{
		Protocol: "hysteria", Network: "hysteria", TLS: "tls", SNI: "example.com",
		Address: "127.0.0.1", Port: port, Password: "p@ss",
		CertSHA256: pin, Opener: opener, Insecure: true,
	}
}

func TestSTUNOpenerIsSharedAndLoads(t *testing.T) {
	node := hysteriaNode(443, strings.Repeat("ab", 32), model.OpenerSTUN)

	uri, err := BuildShareURI(node)
	if err != nil {
		t.Fatal(err)
	}
	again, reason, ok := parser.ParseURI(uri)
	if !ok || again.Opener != node.Opener || again.CertSHA256 != node.CertSHA256 || again.Password != node.Password {
		t.Fatalf("%s %s became %+v", reason, uri, again)
	}

	raw, _, _, err := BuildExportXrayJSON(node, nil, true, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.LoadConfig("json", strings.NewReader(raw)); err != nil {
		t.Fatalf("Xray rejects the shared config: %v", err)
	}
	if !strings.Contains(raw, "2112a442") {
		t.Fatal("the shared config starts without STUN")
	}

	for proxy, want := range map[string]bool{"": true, "hop": false} {
		ob, err := BuildOutboundMap(node, "proxy", proxy, "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(ob)
		if strings.Contains(string(b), "2112a442") != want {
			t.Errorf("behind %q: STUN is %v, want %v", proxy, !want, want)
		}
	}
}

// TestSTUNOpenerPassesFilter puts a filter in front of a Hysteria 2 server that
// drops every flow that does not start with STUN.
func TestSTUNOpenerPassesFilter(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer page.Close()
	server, pin := startHysteriaServer(t)
	prober, err := NewProber(page.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer prober.Close()

	port := startSTUNFilter(t, server)
	for _, opener := range []string{"", model.OpenerSTUN} {
		ob, err := BuildOutboundDetour(hysteriaNode(port, pin, opener), "hop", "", "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		timeout := 10 * time.Second
		if opener == "" {
			timeout = 2 * time.Second
		}
		_, err = prober.MeasureRealDelay(t.Context(), ob, timeout)
		if works := err == nil; works != (opener == model.OpenerSTUN) {
			t.Errorf("opener %q: works is %v (%v)", opener, works, err)
		}
	}
}

// startHysteriaServer returns the address of a server and the hash of its
// self-signed certificate.
func startHysteriaServer(t *testing.T) (*net.UDPAddr, string) {
	t.Helper()
	cert, key, pin := testCertificate(t, "other.example")
	free, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	addr := free.LocalAddr().(*net.UDPAddr)
	free.Close()

	type m = map[string]interface{}
	raw, err := json.Marshal(m{
		"log": m{"loglevel": "none"},
		"inbounds": []m{{
			"listen": "127.0.0.1", "port": addr.Port, "protocol": "hysteria",
			"settings": m{"version": 2, "clients": []m{{"auth": "p@ss"}}},
			"streamSettings": m{
				"network": "hysteria", "security": "tls",
				"hysteriaSettings": m{"version": 2, "auth": "p@ss"},
				"tlsSettings": m{"alpn": []string{"h3"}, "certificates": []m{{
					"certificate": cert, "key": key,
				}}},
			},
		}},
		"outbounds": []m{{"protocol": "freedom"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig("json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := core.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { inst.Close() })
	return addr, pin
}

// testCertificate returns a self-signed certificate and its key as Xray wants
// them, and the certificate's hash.
func testCertificate(t *testing.T, name string) (certLines, keyLines []string, pin string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{name}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	lines := func(kind string, der []byte) []string {
		return strings.Split(strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))), "\n")
	}
	sum := sha256.Sum256(cert)
	return lines("CERTIFICATE", cert), lines("PRIVATE KEY", keyDER), hex.EncodeToString(sum[:])
}

// startSTUNFilter relays UDP to server and returns its port.
func startSTUNFilter(t *testing.T, server *net.UDPAddr) int {
	t.Helper()
	front, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { front.Close() })
	go func() {
		var mu sync.Mutex
		flows := map[string]*net.UDPConn{} // nil for a flow that is dropped
		defer func() {
			mu.Lock()
			defer mu.Unlock()
			for _, back := range flows {
				if back != nil {
					back.Close()
				}
			}
		}()
		buf := make([]byte, 2048)
		for {
			n, client, err := front.ReadFromUDP(buf)
			if err != nil {
				return
			}
			mu.Lock()
			back, known := flows[client.String()]
			if !known {
				if n == 20 && bytes.Equal(buf[:8], []byte{0, 1, 0, 0, 0x21, 0x12, 0xa4, 0x42}) {
					back, _ = net.DialUDP("udp4", nil, server)
				}
				flows[client.String()] = back
				if back != nil {
					go func() {
						buf := make([]byte, 2048)
						for {
							n, err := back.Read(buf)
							if err != nil {
								return
							}
							front.WriteToUDP(buf[:n], client)
						}
					}()
				}
			}
			mu.Unlock()
			if back != nil {
				back.Write(buf[:n])
			}
		}
	}()
	return front.LocalAddr().(*net.UDPAddr).Port
}

func TestHysteriaAutomaticSTUNSameDestination(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer page.Close()
	server, pin := startHysteriaServer(t)
	node := hysteriaNode(startSTUNFilter(t, server), pin, "")
	download := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunk := make([]byte, 32768)
		for i := 0; i < 256; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer download.Close()
	p, err := NewProberWithURLs(page.URL, download.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var stats hyStats
	delay, ob, err := stats.probe(t.Context(), p, &node, "", 3*time.Second)
	if err != nil || delay <= 0 || node.Opener != model.OpenerSTUN || stats.successes.Load() != 1 {
		t.Fatalf("fallback failed: %v %s", err, stats.summary())
	}
	again, _, ok := parser.ParseURI(node.RawURI)
	if !ok || again.Opener != node.Opener || again.ID != node.ID || again.CertSHA256 != pin {
		t.Fatal("retry did not preserve the working settings")
	}
	speed, err := p.MeasureOutboundSpeed(t.Context(), ob, 5*time.Second)
	if err != nil || speed <= 0 {
		t.Fatalf("download via fallback failed: %v", err)
	}
	t.Logf("local delay %d ms, download %d B/s", delay, speed)
	node.CertSHA256 = ""
	if _, _, err = stats.probe(t.Context(), p, &node, "", 3*time.Second); err != nil {
		t.Fatalf("a link that accepts any certificate failed: %v", err)
	}
	node.Insecure = false
	_, _, err = stats.probe(t.Context(), p, &node, "", 3*time.Second)
	if err == nil || stats.retries.Load() != 1 || stats.cert.Load() != 1 {
		t.Fatalf("untrusted certificate was not reported: %v %s", err, stats.summary())
	}
}

func TestHysteriaMasksAndClients(t *testing.T) {
	node := parseNode(t, "hy2://pw@192.0.2.1:443?sni=a.example&insecure=1&obfs=salamander&obfs-password=x#A")
	node.Opener = model.OpenerSTUN
	uri, err := BuildShareURI(node)
	if err != nil {
		t.Fatal(err)
	}
	if again := parseNode(t, uri); !again.Insecure || again.Extra != node.Extra || again.Opener != node.Opener {
		t.Errorf("%s became %+v", uri, again)
	}

	build := func(n model.ConfigNode) (address string, masks []string) {
		ob, err := BuildOutboundMap(n, "proxy", "", "", 0, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, mask := range streamOf(t, ob)["finalmask"].(map[string]interface{})["udp"].([]interface{}) {
			masks = append(masks, mask.(map[string]interface{})["type"].(string))
		}
		return ob["settings"].(map[string]interface{})["address"].(string), masks
	}
	address, masks := build(node)
	if strings.Join(masks, " ") != "noise salamander" {
		t.Errorf("masks are %v, so STUN is missing or obscured", masks)
	}
	strict, other := node, node
	strict.Insecure = false
	other.Extra = "salamander|y"
	for name, n := range map[string]model.ConfigNode{"certificate check": strict, "obfs password": other} {
		if a, _ := build(n); a == address {
			t.Errorf("links with another %s share one connection", name)
		}
	}
}
